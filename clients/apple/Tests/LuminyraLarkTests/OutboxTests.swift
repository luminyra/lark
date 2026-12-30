import Foundation
import Testing
import LuminyraLark

@Test func outboxRetriesTheSameKeyForTheSameOwner() async throws {
    let queue = try LarkOutbox(owner: "a") { input in
        if input.clientMsgId == "two" { throw URLError(.timedOut) }
        return .init()
    }
    for key in ["one", "two", "three"] {
        try await queue.enqueue(.init(conversationId: "1", clientMsgId: key))
    }
    await #expect(throws: URLError.self) { try await queue.flush() }
    let saved = try JSONDecoder().decode(LarkOutbox.Snapshot.self, from: JSONEncoder().encode(await queue.snapshot))
    #expect(saved.pending.map(\.clientMsgId) == ["two", "three"])
    #expect(throws: Lark.ClientError.self) { try LarkOutbox(owner: "b", saved: saved) { _ in .init() } }
    let restored = try LarkOutbox(owner: "a", saved: saved) { .init(duplicate: $0.clientMsgId == "two") }
    let sent = try await restored.flush()
    #expect(sent.map(\.duplicate) == [true, false])
    await restored.close()
    await #expect(throws: CancellationError.self) { try await restored.flush() }
}
