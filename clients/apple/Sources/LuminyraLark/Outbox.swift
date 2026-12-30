import Foundation

/// An explicit FIFO for one authenticated app, account and device.
public actor LarkOutbox {
    public struct Snapshot: Codable, Sendable {
        public let owner: String
        public let pending: [Lark.SendMessageRequest]
    }

    private let owner: String
    private let send: @Sendable (Lark.SendMessageRequest) async throws -> Lark.SendMessageResponse
    private var pending: ArraySlice<Lark.SendMessageRequest>
    private var sending: Task<[Lark.SendMessageResponse], Error>?
    private var closed = false

    public init(owner: String, saved: Snapshot? = nil,
                send: @escaping @Sendable (Lark.SendMessageRequest) async throws -> Lark.SendMessageResponse) throws {
        guard !owner.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              saved == nil || saved?.owner == owner else { throw Lark.ClientError.invalidInput }
        let messages = saved?.pending ?? []
        var keys = Set<String>()
        for message in messages {
            try validateKey(message.clientMsgId)
            guard keys.insert(message.clientMsgId).inserted else { throw Lark.ClientError.invalidInput }
        }
        self.owner = owner
        self.send = send
        pending = messages[...]
    }

    public var snapshot: Snapshot { Snapshot(owner: owner, pending: Array(pending)) }

    public func enqueue(_ input: Lark.SendMessageRequest) throws {
        try validateKey(input.clientMsgId)
        guard !closed, !pending.contains(where: { $0.clientMsgId == input.clientMsgId }) else {
            throw Lark.ClientError.invalidInput
        }
        pending.append(input)
    }

    public func discard(clientMsgId: String) throws {
        guard sending == nil else { throw Lark.ClientError.invalidInput }
        pending.removeAll { $0.clientMsgId == clientMsgId }
    }

    @discardableResult
    public func flush() async throws -> [Lark.SendMessageResponse] {
        guard !closed else { throw CancellationError() }
        if let sending { return try await sending.value }
        let task = Task {
            defer { sending = nil }
            var sent: [Lark.SendMessageResponse] = []
            while let message = pending.first {
                try Task.checkCancellation()
                sent.append(try await send(message))
                try Task.checkCancellation()
                pending.removeFirst()
            }
            return sent
        }
        sending = task
        return try await task.value
    }

    public func close() {
        closed = true
        sending?.cancel()
        pending = []
    }
}
