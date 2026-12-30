import Foundation

/// One user's ordered push and recovery pipeline. The app owns the connection and durable storage.
public actor LarkRealtime {
    public struct Checkpoint: Codable, Sendable {
        public var cursor: String?
        public var lastSeq: [String: Int64]
        public init(cursor: String? = nil, lastSeq: [String: Int64] = [:]) {
            self.cursor = cursor
            self.lastSeq = lastSeq
        }
    }

    public enum Event: Sendable {
        case message(Lark.Message)
        case change(Lark.Change)
        case stream(Lark.Stream)
        case streamRemoved(conversationId: String, streamId: String)
        case read(Lark.ReadReceipt)
        case typing(Lark.TypingNotice)
    }

    public private(set) var checkpoint: Checkpoint
    private let client: LarkClient
    private var streams: [String: [String: Lark.Stream]] = [:]
    private var subscriptions: [UUID: (String?, AsyncStream<Event>.Continuation)] = [:]
    private var busy = false
    private var waiting: [CheckedContinuation<Void, Never>] = []

    public init(client: LarkClient, checkpoint: Checkpoint = .init()) {
        self.client = client
        self.checkpoint = checkpoint
    }

    deinit { for (_, listener) in subscriptions.values { listener.finish() } }

    public func subscribe(conversationId: String? = nil) -> AsyncStream<Event> {
        let id = UUID()
        let (events, listener) = AsyncStream<Event>.makeStream()
        listener.onTermination = { [weak self] _ in Task { await self?.unsubscribe(id) } }
        subscriptions[id] = (conversationId, listener)
        return events
    }

    private func unsubscribe(_ id: UUID) { subscriptions[id] = nil }

    private func emit(_ event: Event, to id: String?) {
        for (filter, listener) in subscriptions.values where filter == nil || filter == id {
            listener.yield(event)
        }
    }

    // Actor reentrancy alone does not serialize pushes across HTTP awaits.
    private func enter() async {
        if busy { await withCheckedContinuation { waiting.append($0) } }
        else { busy = true }
    }

    private func leave() {
        if waiting.isEmpty { busy = false }
        else { waiting.removeFirst().resume() }
    }

    /// For each successful Pier welcome (including reconnects). An empty cursor starts from now.
    public func recover(conversationIds: [String] = []) async throws {
        await enter()
        defer { leave() }
        try await sync()
        let ids = Set(conversationIds).union(streams.keys).union(subscriptions.values.compactMap { $0.0 })
        for id in ids.sorted() { try await restoreStreams(id) }
    }

    @discardableResult
    public func receive(command: UInt32, payload: Data) async throws -> Bool {
        guard let push = try Lark.Push.decode(command: command, payload: payload) else { return false }
        await enter()
        defer { leave() }
        try Task.checkCancellation()
        switch push {
        case .messagePush(let frame):
            guard let message = frame.message, let id = message.conversationId,
                  let seq = message.seq.flatMap(Int64.init), seq > 0 else { throw Lark.ClientError.invalidResponse }
            if last(id) < seq - 1 { try await pull(id, through: seq - 1) }
            try deliver(message, to: id)
        case .conversationNotice(let notice):
            guard let seq = Int64(notice.maxSeq) else { throw Lark.ClientError.invalidResponse }
            try await pull(notice.conversationId, through: seq)
        case .readReceipt(let receipt): emit(.read(receipt), to: receipt.conversationId)
        case .typingNotice(let notice): emit(.typing(notice), to: notice.conversationId)
        case .changeNotice: try await sync()
        case .streamDelta(let delta): try await append(delta)
        case .streamNotice(let notice):
            guard let stream = notice.stream, let id = stream.conversationId else {
                throw Lark.ClientError.invalidResponse
            }
            try update(stream, in: id)
        }
        return true
    }

    private func last(_ id: String) -> Int64 { max(0, checkpoint.lastSeq[id] ?? 0) }

    private func deliver(_ message: Lark.Message, to id: String) throws {
        guard message.conversationId == id, let seq = message.seq.flatMap(Int64.init), seq > 0 else {
            throw Lark.ClientError.invalidResponse
        }
        guard last(id) < seq else { return }
        checkpoint.lastSeq[id] = seq
        emit(.message(message), to: id)
    }

    private func pull(_ id: String, through target: Int64) async throws {
        while last(id) < target {
            try Task.checkCancellation()
            let previous = last(id)
            let page = try await client.pullMessages(.init(conversationId: id, fromSeq: String(previous + 1),
                                                            limit: 200, direction: .forward))
            for message in page.messages ?? [] { try deliver(message, to: id) }
            // Sequences may be invisible after clearing history or joining a conversation.
            if page.hasMore != true { break }
            guard last(id) > previous else { throw Lark.ClientError.invalidResponse }
        }
    }

    private func sync() async throws {
        var visited = Set<String>()
        while true {
            try Task.checkCancellation()
            let page = try await client.sync(.init(cursor: checkpoint.cursor, limit: 200))
            guard let cursor = page.cursor, !cursor.isEmpty else { throw Lark.ClientError.invalidResponse }
            if page.hasMore == true, cursor == checkpoint.cursor || !visited.insert(cursor).inserted {
                throw Lark.ClientError.invalidResponse
            }
            for item in page.conversations ?? [] {
                guard let id = item.conversationId else { throw Lark.ClientError.invalidResponse }
                try await pull(id, through: item.maxSeq.flatMap(Int64.init) ?? 0)
            }
            for change in page.changes ?? [] { emit(.change(change), to: change.conversationId) }
            checkpoint.cursor = cursor
            if page.hasMore != true { return }
        }
    }

    private func restoreStreams(_ id: String) async throws {
        var token: String?
        var visited = Set<String>()
        var stale = Set(streams[id, default: [:]].keys)
        repeat {
            try Task.checkCancellation()
            let page = try await client.listStreams(.init(conversationId: id, pageToken: token))
            for stream in page.streams ?? [] {
                try update(stream, in: id)
                if let key = stream.streamId { stale.remove(key) }
            }
            token = page.nextPageToken
            if let token, !visited.insert(token).inserted { throw Lark.ClientError.invalidResponse }
        } while token?.isEmpty == false
        for key in stale {
            streams[id]?[key] = nil
            emit(.streamRemoved(conversationId: id, streamId: key), to: id)
        }
        if streams[id]?.isEmpty == true { streams[id] = nil }
    }

    private func update(_ stream: Lark.Stream, in id: String) throws {
        guard let key = stream.streamId, stream.conversationId == id,
              let state = stream.state, state != .unspecified else { throw Lark.ClientError.invalidResponse }
        if state == .active {
            if let old = streams[id]?[key], (old.nextIndex ?? 0) >= (stream.nextIndex ?? 0) { return }
            streams[id, default: [:]][key] = stream
        } else {
            streams[id]?[key] = nil
            if streams[id]?.isEmpty == true { streams[id] = nil }
        }
        emit(.stream(stream), to: id)
    }

    private func append(_ delta: Lark.StreamDelta) async throws {
        let id = delta.conversationId, key = delta.streamId
        guard (0..<Int32.max).contains(delta.index) else { throw Lark.ClientError.invalidResponse }
        if streams[id]?[key] == nil || delta.index > (streams[id]?[key]?.nextIndex ?? 0) {
            let snapshot = try await client.getStream(.init(conversationId: id, streamId: key))
            guard snapshot.streamId == key else { throw Lark.ClientError.invalidResponse }
            try update(snapshot, in: id)
        }
        guard var stream = streams[id]?[key], delta.index >= (stream.nextIndex ?? 0) else { return }
        guard delta.index == (stream.nextIndex ?? 0) else { throw Lark.ClientError.invalidResponse }
        stream.text = delta.replace ? delta.text : (stream.text ?? "") + delta.text
        stream.nextIndex = delta.index + 1
        if let time = delta.expireTime { stream.expireTime = time }
        try update(stream, in: id)
    }
}
