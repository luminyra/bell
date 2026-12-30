package dev.luminyra.bell

import kotlinx.coroutines.channels.Channel as Signal
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withTimeoutOrNull

data class InboxState(
    val items: List<InboxItem> = emptyList(),
    val unread: Long = 0,
    val hasMore: Boolean = false,
)

/** One instance per signed-in session and inbox filter. */
class BellInbox(private val client: BellClient, private val unreadOnly: Boolean = false, private val pageSize: Int = 20) {
    init { require(pageSize in 1..100) }
    private val lock = Mutex()
    private val running = Mutex()
    private val push = Signal<Unit>(Signal.CONFLATED)
    private var cursor: String? = null
    private val current = MutableStateFlow(InboxState())
    val state = current.asStateFlow()

    suspend fun refresh() = lock.withLock { load(null) }

    suspend fun loadMore() = lock.withLock { cursor?.let { load(it) } ?: current.value }

    private suspend fun load(token: String?): InboxState {
        val page = client.listInbox(ListInboxRequest(pageSize, token, unreadOnly))
        val next = page.nextPageToken?.takeIf { it.isNotBlank() }
        check(next == null || next != token) { "Inbox cursor did not advance" }
        val old = if (token == null) emptyList() else current.value.items
        val items = (old + page.items.orEmpty()).associateBy { checkNotNull(it.id) }.values.toList()
        val count = (page.unreadCount ?: "0").toLong()
        cursor = next
        return InboxState(items, count, next != null).also { current.value = it }
    }

    suspend fun refreshUnread() = lock.withLock { count(client.getUnreadCount()) }

    private fun count(reply: GetUnreadCountResponse): Long {
        val unread = (reply.unreadCount ?: "0").toLong()
        current.value = current.value.copy(unread = unread)
        return unread
    }

    suspend fun markRead(ids: Collection<String>) = lock.withLock {
        val unique = ids.distinct()
        require(unique.size in 1..500 && unique.none { it.isBlank() })
        count(client.markRead(MarkReadRequest(unique)))
        load(null)
    }

    suspend fun markAllRead(before: String? = null) = lock.withLock {
        require(before == null || before.isNotBlank())
        count(client.markAllRead(MarkAllReadRequest(before)))
        load(null)
    }

    /** Push payloads are untrusted invalidation hints. Bursts require only one pending refresh. */
    fun onPush() { push.trySend(Unit) }

    suspend fun watch(intervalMs: Long = 60_000): Nothing {
        require(intervalMs > 0)
        check(running.tryLock()) { "Inbox already watching" }
        try {
            refresh()
            while (true) {
                val notified = withTimeoutOrNull(intervalMs) { push.receive() } != null
                if (notified) refresh() else refreshUnread()
            }
        } finally { running.unlock() }
    }
}

/** Bind this to Ward SetPushToken for the current session. */
class BellDevice(private val setFcmToken: suspend (String) -> Unit) {
    private val lock = Mutex()
    private var sent: String? = null

    suspend fun register(token: String) {
        require(token.length in 1..2048 && token.all { it.code in 33..126 })
        update(token)
    }

    suspend fun unregister() = update("")

    private suspend fun update(token: String) = lock.withLock {
        if (sent != token) {
            setFcmToken(token)
            sent = token
        }
    }
}
