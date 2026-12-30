import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraLark

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try LarkClient(baseURL: base, accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "POST")
        #expect(request.url?.absoluteString == base.absoluteString + "v1/conversations/0/messages")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer user")
        let sent = try #require(request.httpBody)
        let object = try JSONSerialization.jsonObject(with: sent) as? NSDictionary
        let expected = try JSONSerialization.jsonObject(with: Data(#"{"clientMsgId":"same","text":"hi"}"#.utf8)) as? NSDictionary
        #expect(object == expected)
        return (Data(#"{}"#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.sendMessage(.init(conversationId: "0", clientMsgId: "same", text: "hi"))
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Lark.ClientError.self) {
        _ = try LarkClient(baseURL: URL(string: "http://example.test/")!, accessToken: { nil })
    }
    for token in ["", "sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try LarkClient(baseURL: base, accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Lark.ClientError.self) {
            _ = try await client.sendMessage(.init(conversationId: "0", clientMsgId: "same", text: "hi"))
        }
    }
}

@Test func errorDetails() async throws {
    let client = try LarkClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.sendMessage(.init(conversationId: "0", clientMsgId: "same", text: "hi"))
        Issue.record("Expected HTTP error")
    } catch let error as Lark.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

@Test func rejectsInvalidRetryKeys() async throws {
    let client = try LarkClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        Issue.record("Unexpected network call")
        throw CancellationError()
    })
    for key in ["", "  ", "a b", "a\u{7f}", String(repeating: "x", count: 65), String(repeating: "字", count: 22), "bad\nkey"] {
        await #expect(throws: Lark.ClientError.self) {
            _ = try await client.sendMessage(.init(conversationId: "c", clientMsgId: key))
        }
        await #expect(throws: Lark.ClientError.self) {
            _ = try await client.startStream(.init(conversationId: "c", clientMsgId: key))
        }
    }
}

@Test func accepts64ByteMessageID() async throws {
    let key = String(repeating: "字", count: 21) + "a"
    let client = try LarkClient(baseURL: base, accessToken: { "user" }, transport: { request in
        let sent = try #require(request.httpBody)
        let body = try JSONDecoder().decode([String: String].self, from: sent)
        #expect(body["clientMsgId"] == key)
        return (Data("{}".utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.sendMessage(.init(conversationId: "c", clientMsgId: key, text: "hi"))
    _ = try await client.startStream(.init(conversationId: "c", clientMsgId: key))
}
