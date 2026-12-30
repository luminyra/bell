package dev.luminyra.bell

import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.first
import kotlin.test.*
import kotlinx.coroutines.runBlocking
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer

class ClientTest {
    private val base = "https://api.test/gateway"
    private fun mock(handler: (Request) -> Response) = OkHttpClient.Builder()
        .addInterceptor { handler(it.request()) }.build()

    private fun Request.reply(json: String = "{}", status: Int = 200) = Response.Builder()
        .request(this).protocol(Protocol.HTTP_1_1).code(status).message("test")
        .body(json.toResponseBody()).build()

    private fun Request.text() = Buffer().also { body!!.writeTo(it) }.readUtf8()

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            it.reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429)
                .newBuilder().header("Retry-After", "10").build()
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun inboxAndNamedBody() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = BellClient(base, { "user" }, mock { requests += it; it.reply() })
        client.listInbox(ListInboxRequest(pageSize = 2, pageToken = "a+b", unreadOnly = true))
        assertEquals("a+b", requests.first().url.queryParameter("pageToken"))
        assertEquals("true", requests.first().url.queryParameter("unreadOnly"))
        client.updatePreferences(UpdatePreferencesRequest(Preferences(locale = "zh")))
        assertEquals("""{"locale":"zh"}""", requests.last().text())
    }

    @Test fun pagingAndMarkReadRefreshFromServer() = runBlocking {
        val calls = mutableListOf<Request>()
        val box = BellInbox(BellClient(base, { "user" }, mock {
            calls += it
            when (calls.size) {
                1 -> it.reply("""{"items":[{"id":"a"}],"unreadCount":"2","nextPageToken":"c"}""")
                2 -> it.reply("""{"items":[{"id":"a"},{"id":"b"}],"unreadCount":"2"}""")
                3 -> it.reply("""{"unreadCount":"1"}""")
                else -> it.reply("""{"items":[{"id":"b"}],"unreadCount":"1"}""")
            }
        }), unreadOnly = true)
        assertTrue(box.refresh().hasMore)
        assertEquals(listOf("a","b"), box.loadMore().items.map { it.id })
        assertEquals("c", calls.last().url.queryParameter("pageToken"))
        assertFalse(box.loadMore().hasMore)
        box.markRead(listOf("a","a"))
        assertEquals("""{"ids":["a"]}""", calls[2].text())
        assertEquals("b", box.state.value.items.single().id)
        assertEquals(1L, box.state.value.unread)
    }

    @Test fun pushBurstWakesWatcherAndDeviceRotates() = runBlocking {
        var calls = 0
        val box = BellInbox(BellClient(base, { "user" }, mock {
            it.reply("""{"unreadCount":"${++calls}"}""")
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
