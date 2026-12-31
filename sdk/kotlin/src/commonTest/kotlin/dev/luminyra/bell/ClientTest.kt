package dev.luminyra.bell

import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.first
import kotlin.test.*
import kotlinx.coroutines.runBlocking

class ClientTest {
    private val base = "https://api.test/gateway"

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            Reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429, "Retry-After" to "10")
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun inboxAndNamedBody() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = BellClient(base, { "user" }, mock { requests += it; Reply() })
        client.listInbox(ListInboxRequest(pageSize = 2, pageToken = "a+b", unreadOnly = true))
        assertEquals("a+b", requests.first().url.parameters["pageToken"])
        assertEquals("true", requests.first().url.parameters["unreadOnly"])
        client.updatePreferences(UpdatePreferencesRequest(Preferences(locale = "zh")))
        assertEquals("""{"locale":"zh"}""", requests.last().body)
    }

    @Test fun pagingAndMarkReadRefreshFromServer() = runBlocking {
        val calls = mutableListOf<Sent>()
        val box = BellInbox(BellClient(base, { "user" }, mock {
            calls += it
            when (calls.size) {
                1 -> Reply("""{"items":[{"id":"a"}],"unreadCount":"2","nextPageToken":"c"}""")
                2 -> Reply("""{"items":[{"id":"a"},{"id":"b"}],"unreadCount":"2"}""")
                3 -> Reply("""{"unreadCount":"1"}""")
                else -> Reply("""{"items":[{"id":"b"}],"unreadCount":"1"}""")
            }
        }), unreadOnly = true)
        assertTrue(box.refresh().hasMore)
        assertEquals(listOf("a","b"), box.loadMore().items.map { it.id })
        assertEquals("c", calls.last().url.parameters["pageToken"])
        assertFalse(box.loadMore().hasMore)
        box.markRead(listOf("a","a"))
        assertEquals("""{"ids":["a"]}""", calls[2].body)
        assertEquals("b", box.state.value.items.single().id)
        assertEquals(1L, box.state.value.unread)
    }

    @Test fun pushBurstWakesWatcherAndDeviceRotates() = runBlocking {
        var calls = 0
        val box = BellInbox(BellClient(base, { "user" }, mock {
            Reply("""{"unreadCount":"${++calls}"}""")
        }))
        repeat(3) { box.onPush() }
        val watch = launch { box.watch() }
        kotlinx.coroutines.withTimeout(3000) { box.state.first { it.unread == 2L } }
        watch.cancel()
        watch.join()
        assertEquals(2, calls)
        val tokens = mutableListOf<String>()
        val device = BellDevice { tokens += it }
        device.register("abc")
        device.register("abc")
        device.register("xyz")
        device.unregister()
        assertEquals(listOf("abc","xyz",""), tokens)
        assertFailsWith<IllegalArgumentException> { device.register("bad token") }
        Unit
    }
}
