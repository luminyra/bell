import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraBell

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try BellClient(baseURL: base, accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "PUT")
        #expect(request.url?.absoluteString == base.absoluteString + "v1/preferences")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer user")
        let sent = try #require(request.httpBody)
        let object = try JSONSerialization.jsonObject(with: sent) as? NSDictionary
        let expected = try JSONSerialization.jsonObject(with: Data(#"{"locale":"zh"}"#.utf8)) as? NSDictionary
        #expect(object == expected)
        return (Data(#"{}"#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.updatePreferences(.init(preferences: .init(locale: "zh")))
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Bell.ClientError.self) {
        _ = try BellClient(baseURL: URL(string: "http://example.test/")!, accessToken: { nil })
    }
    for token in ["", "sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try BellClient(baseURL: base, accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Bell.ClientError.self) {
            _ = try await client.updatePreferences(.init(preferences: .init(locale: "zh")))
        }
    }
}

@Test func errorDetails() async throws {
    let client = try BellClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.updatePreferences(.init(preferences: .init(locale: "zh")))
        Issue.record("Expected HTTP error")
    } catch let error as Bell.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

@Test func inboxPagesBadgeAndPushRefresh() async throws {
    let client = try BellClient(baseURL: base, accessToken: { "user" }, transport: { request in
        let payload: String
        if request.url?.query?.contains("pageToken=more") == true {
            payload = #"{"items":[{"id":"a"},{"id":"b"}],"unreadCount":"2"}"#
        } else if request.url?.path.hasSuffix(":unreadCount") == true {
            payload = "{}"
        } else {
            payload = #"{"items":[{"id":"a"}],"nextPageToken":"more","unreadCount":"2"}"#
        }
        return (Data(payload.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    let inbox = try BellInbox(client: client)
    var iterator = await inbox.updates().makeAsyncIterator()
    try await inbox.refresh()
    #expect(await iterator.next()?.unreadCount == 2)
    try await inbox.nextPage()
    let page = await inbox.snapshot
    #expect(page.items.compactMap(\.id) == ["a", "b"])
    #expect(!page.hasMore)
    try await inbox.refreshBadge()
    #expect(await inbox.snapshot.unreadCount == 0)
    try await inbox.receivedPush()
    #expect(await inbox.snapshot.items.count == 1)
    await #expect(throws: Bell.ClientError.self) { try await inbox.markRead(ids: []) }
}

@Test func deviceRegistrationAndClearing() async throws {
    let device = BellPushDevice(environment: .sandbox) { provider, token, env in
        #expect(provider == "apns")
        #expect(env == "sandbox")
        #expect(token == "00ffab" || token.isEmpty)
    }
    try await device.register(Data([0, 255, 171]))
    try await device.unregister()
    await #expect(throws: Bell.ClientError.self) { try await device.register(Data()) }
}
