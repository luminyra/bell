import Foundation

extension Bell {
    public struct Snapshot: Sendable {
        public let items: [InboxItem]
        public let unreadCount: Int64
        public let hasMore: Bool
    }

    public enum InboxError: Error { case busy }
}

/// One account and one filter per inbox. Push messages are hints, never a source of user data.
public actor BellInbox {
    private let client: BellClient
    private let pageSize: Int32
    private let unreadOnly: Bool
    private var items: [Bell.InboxItem] = []
    private var unreadCount: Int64 = 0
    private var cursor: String?
    private var seen = Set<String>()
    private var busy = false
    private var pendingPush = false
    private var observers: [UUID: AsyncStream<Bell.Snapshot>.Continuation] = [:]

    public init(client: BellClient, pageSize: Int32 = 20, unreadOnly: Bool = false) throws {
        guard (1...100).contains(pageSize) else { throw Bell.ClientError.invalidInput }
        self.client = client
        self.pageSize = pageSize
        self.unreadOnly = unreadOnly
    }

    public var snapshot: Bell.Snapshot {
        .init(items: items, unreadCount: unreadCount, hasMore: cursor != nil)
    }

    public func updates() -> AsyncStream<Bell.Snapshot> {
        let id = UUID()
        let (stream, observer) = AsyncStream<Bell.Snapshot>.makeStream(bufferingPolicy: .bufferingNewest(1))
        observers[id] = observer
        observer.onTermination = { [weak self] _ in Task { await self?.remove(id) } }
        observer.yield(snapshot)
        return stream
    }

    private func remove(_ id: UUID) { observers[id] = nil }

    public func refresh() async throws {
        try await update { try await self.load(cursor: nil) }
    }

    public func nextPage() async throws {
        guard let cursor else { return }
        try await update { try await self.load(cursor: cursor) }
    }

    public func refreshBadge() async throws {
        try await update {
            let result = try await self.client.getUnreadCount()
            self.unreadCount = try self.count(result.unreadCount)
        }
    }

    public func markRead(ids: [String]) async throws {
        guard (1...500).contains(ids.count), ids.allSatisfy({ !$0.isEmpty }) else { throw Bell.ClientError.invalidInput }
        try await update {
            let result = try await self.client.markRead(.init(ids: ids))
            self.unreadCount = try self.count(result.unreadCount)
            self.notify()
            try await self.load(cursor: nil)
        }
    }

    public func markAllRead(before: String? = nil) async throws {
        try await update {
            let result = try await self.client.markAllRead(.init(before: before))
            self.unreadCount = try self.count(result.unreadCount)
            self.notify()
            try await self.load(cursor: nil)
        }
    }

    /// Coalesce concurrent notifications into one additional authoritative refresh.
    public func receivedPush() async throws {
        if busy { pendingPush = true; return }
        try await refresh()
    }

    public func poll(every interval: Duration = .seconds(60)) async throws {
        guard interval > .zero else { throw Bell.ClientError.invalidInput }
        while true {
            try Task.checkCancellation()
            try await receivedPush()
            try await Task.sleep(for: interval)
        }
    }

    private func update(_ operation: () async throws -> Void) async throws {
        guard !busy else { throw Bell.InboxError.busy }
        busy = true
        defer { busy = false }
        try Task.checkCancellation()
        try await operation()
        notify()
        while pendingPush {
            pendingPush = false
            try Task.checkCancellation()
            try await load(cursor: nil)
            notify()
        }
    }

    private func notify() {
        for observer in observers.values { observer.yield(snapshot) }
    }

    private func count(_ raw: String?) throws -> Int64 {
        guard let value = Int64(raw ?? "0"), value >= 0 else { throw Bell.ClientError.invalidResponse }
        return value
    }

    private func load(cursor token: String?) async throws {
        let page = try await client.listInbox(.init(pageSize: pageSize, pageToken: token, unreadOnly: unreadOnly))
        try Task.checkCancellation()
        let badge = try count(page.unreadCount)
        var tokens = token == nil ? Set<String>() : seen
        let next = page.nextPageToken ?? ""
        guard next.isEmpty || tokens.insert(next).inserted else { throw Bell.ClientError.invalidResponse }
        var combined = token == nil ? [] : items
        var ids = Set(combined.compactMap(\.id))
        for item in page.items ?? [] {
            guard let id = item.id, !id.isEmpty else { throw Bell.ClientError.invalidResponse }
            if ids.insert(id).inserted { combined.append(item) }
        }
        items = combined
        seen = tokens
        cursor = next.isEmpty ? nil : next
        unreadCount = badge
    }
}

public struct BellPushDevice: Sendable {
    public enum Environment: String, Sendable { case sandbox, production }
    public typealias SetToken = @Sendable (_ provider: String, _ token: String, _ environment: String) async throws -> Void
    private let setToken: SetToken
    private let environment: Environment

    public init(environment: Environment, setToken: @escaping SetToken) {
        self.environment = environment
        self.setToken = setToken
    }

    public func register(_ deviceToken: Data) async throws {
        guard (1...1024).contains(deviceToken.count) else { throw Bell.ClientError.invalidInput }
        let hex = deviceToken.map { String(format: "%02x", $0) }.joined()
        try await setToken("apns", hex, environment.rawValue)
    }

    public func unregister() async throws {
        try await setToken("apns", "", environment.rawValue)
    }
}
