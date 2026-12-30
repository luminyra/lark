import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraLark

private let gateway = URL(string: "https://gateway.test/api/")!
private let frame = Data([10, 7, 16, 1, 24, 3, 58, 1, 65, 16, 1])
private func reply(_ json: String) -> (Data, HTTPURLResponse) {
    (Data(json.utf8), HTTPURLResponse(url: gateway, statusCode: 200, httpVersion: nil, headerFields: nil)!)
}

@Test func wireVectors() throws {
    let samples: [Data] = [
        frame, Data([8, 1, 16, 130, 1]), Data([8, 1, 24, 4, 34, 2, 8, 1]),
        Data([8, 1, 24, 1]), Data([8, 1, 16, 6]),
        Data([8, 1, 16, 2, 32, 4, 42, 1, 65, 48, 1]), Data([10, 6, 8, 2, 16, 1, 56, 1])
    ]
    for (i, sample) in samples.enumerated() {
        let push = try #require(try Lark.Push.decode(command: 98305 + UInt32(i), payload: sample))
        switch push {
        case .messagePush(let p): #expect(i == 0 && p.message?.text == "A" && p.conversationType == .direct)
        case .conversationNotice(let p): #expect(i == 1 && p.maxSeq == "130")
        case .readReceipt(let p): #expect(i == 2 && p.readTime == "1970-01-01T00:00:01Z")
        case .typingNotice(let p): #expect(i == 3 && p.typing)
        case .changeNotice(let p): #expect(i == 4 && p.type == .read)
        case .streamDelta(let p): #expect(i == 5 && p.text == "A" && p.index == 4 && p.replace)
        case .streamNotice(let p): #expect(i == 6 && p.stream?.state == .active)
        }
    }
    #expect(try Lark.Push.decode(command: 1, payload: Data([255])) == nil)
    for bytes in [Data([0]), Data([8, 128]), Data([10, 2]), Data([10, 1, 0]), Data([18, 1, 255]),
                  Data([8] + Array(repeating: 255, count: 10))] {
        #expect(throws: Lark.ClientError.self) { try Lark.Push.decode(command: 98308, payload: bytes) }
    }
}

@Test(.timeLimit(.minutes(1))) func gapPullAndDeduplication() async throws {
    let client = try LarkClient(baseURL: gateway, accessToken: { "user" }, transport: { request in
        #expect(request.url?.lastPathComponent == "messages")
        let query = try #require(request.url?.query)
        #expect(query.contains("DIRECTION_FORWARD"))
        if query.contains("fromSeq=1") {
            return reply(#"{"messages":[{"conversationId":"1","seq":"1"}],"hasMore":true}"#)
        }
        #expect(query.contains("fromSeq=2"))
        return reply(#"{"messages":[{"conversationId":"1","seq":"2"}]}"#)
    })
    let live = LarkRealtime(client: client)
    let events = await live.subscribe(conversationId: "1")
    try await live.receive(command: 98308, payload: Data([8, 2, 24, 1]))
    try await live.receive(command: 98305, payload: frame)
    try await live.receive(command: 98305, payload: frame)
    try await live.receive(command: 98306, payload: Data([8, 1, 16, 3]))
    try await live.receive(command: 98308, payload: Data([8, 1, 24, 1]))
    var iterator = events.makeAsyncIterator()
    for seq in ["1", "2", "3"] {
        guard case .message(let message) = await iterator.next() else { Issue.record("Expected message"); return }
        #expect(message.seq == seq)
    }
    guard case .typing = await iterator.next() else { Issue.record("Expected typing"); return }
    #expect(await live.checkpoint.lastSeq == ["1": 3])
}

@Test(.timeLimit(.minutes(1))) func recoverCursorsAndStreamGaps() async throws {
    let client = try LarkClient(baseURL: gateway, accessToken: { "user" }, transport: { request in
        switch request.url?.lastPathComponent {
        case "sync":
            let body = try JSONDecoder().decode(Lark.SyncRequest.self, from: request.httpBody!)
            if body.cursor == "first" {
                return reply(#"{"cursor":"second","conversations":[{"conversationId":"1","maxSeq":"3"}],"hasMore":true}"#)
            }
            #expect(body.cursor == "second")
            return reply(#"{"cursor":"third","changes":[{"conversationId":"1","seq":"7"}]}"#)
        case "messages":
            #expect(request.url?.query?.contains("fromSeq=3") == true)
            return reply(#"{"messages":[{"conversationId":"1","seq":"3"}]}"#)
        case "streams":
            return reply(#"{"streams":[{"streamId":"2","conversationId":"1","state":"STREAM_STATE_ACTIVE","text":"a","nextIndex":1}]}"#)
        default:
            #expect(request.url?.lastPathComponent == "2")
            return reply(#"{"streamId":"2","conversationId":"1","state":"STREAM_STATE_ACTIVE","text":"abc","nextIndex":3}"#)
        }
    })
    let live = LarkRealtime(client: client, checkpoint: .init(cursor: "first", lastSeq: ["1": 2]))
    let events = await live.subscribe(conversationId: "1")
    try await live.recover()
    #expect(await live.checkpoint.cursor == "third")
    let delta = Data([8, 1, 16, 2, 32, 3, 42, 1, 100])
    try await live.receive(command: 98310, payload: delta)
    try await live.receive(command: 98310, payload: delta)
    try await live.receive(command: 98310, payload: Data([8, 1, 16, 2, 32, 4, 42, 1, 65, 48, 1]))
    var iterator = events.makeAsyncIterator()
    guard case .message = await iterator.next(), case .change = await iterator.next() else {
        Issue.record("Expected recovery"); return
    }
    for text in ["a", "abc", "abcd", "A"] {
        guard case .stream(let snapshot) = await iterator.next() else { Issue.record("Expected stream"); return }
        #expect(snapshot.text == text)
    }
}

@Test func stalledPaginationDoesNotAdvanceCursor() async throws {
    let client = try LarkClient(baseURL: gateway, accessToken: { "user" }, transport: { request in
        if request.url?.lastPathComponent == "sync" {
            return reply(#"{"cursor":"after","conversations":[{"conversationId":"1","maxSeq":"3"}]}"#)
        }
        return reply(#"{"messages":[],"hasMore":true}"#)
    })
    let live = LarkRealtime(client: client, checkpoint: .init(cursor: "before"))
    await #expect(throws: Lark.ClientError.self) { try await live.receive(command: 98309, payload: Data()) }
    #expect(await live.checkpoint.cursor == "before")
}

@Test func newerPushValuesKeepTheirNumber() throws {
    let push = try #require(try Lark.Push.decode(command: 98309, payload: Data([8, 1, 16, 99])))
    guard case .changeNotice(let notice) = push else { Issue.record("Expected a change notice"); return }
    #expect(notice.type == .unknown("99"))
}
