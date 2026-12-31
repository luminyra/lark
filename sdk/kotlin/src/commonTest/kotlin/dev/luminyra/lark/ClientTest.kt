package dev.luminyra.lark

import kotlin.test.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first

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

    @Test fun sendMessageOmitsConversationFromBody() = runBlocking {
        lateinit var request: Sent
        val client = LarkClient(base, { "user" }, mock { request = it; Reply() })
        client.sendMessage(SendMessageRequest("0", peerId = "u", clientMsgId = "m", text = "hi"))
        assertEquals("/gateway/v1/conversations/0/messages", request.url.encodedPath)
        assertFalse(request.body.contains("conversationId"))
        assertTrue(request.body.contains(""""clientMsgId":"m""""))
    }

    @Test fun messageIdsMatchServerByteLimitAndCharacterRules() {
        for (id in listOf("", " ", "a b", "a".repeat(65), "文".repeat(22), 127.toChar().toString())) {
            assertFailsWith<IllegalArgumentException> { SendMessageRequest("1", clientMsgId = id) }
            assertFailsWith<IllegalArgumentException> { StartStreamRequest("1", id) }
        }
        SendMessageRequest("1", clientMsgId = "a".repeat(64))
        StartStreamRequest("1", "a".repeat(64))
    }

    @Test fun allSevenBinaryPushTypes() {
        fun push(n: Int, vararg bytes: Int) = decodePush(0x18000 + n, ByteArray(bytes.size) { bytes[it].toByte() })
        val message = assertIs<MessagePush>(push(1, 10, 7, 16, 1, 24, 2, 58, 1, 65, 16, 1))
        assertEquals("A", message.message.text)
        assertEquals(ConversationType.CONVERSATION_TYPE_DIRECT, message.conversationType)
        val notice = assertIs<ConversationNotice>(push(2, 8, 1, 16, 255,255,255,255,255,255,255,255,127))
        assertEquals(Long.MAX_VALUE.toString(), notice.maxSeq)
        assertEquals("1970-01-01T00:00:01Z", assertIs<ReadReceipt>(push(3, 8, 1, 34, 2, 8, 1)).readTime)
        assertFalse(assertIs<TypingNotice>(push(4, 8, 1)).typing)
        assertEquals(ChangeType.CHANGE_TYPE_JOINED, assertIs<ChangeNotice>(push(5, 8, 1, 16, 1)).type)
        assertEquals(0, assertIs<StreamDelta>(push(6, 8, 1, 16, 2, 42, 1, 65)).index)
        assertEquals("2", assertIs<StreamNotice>(push(7, 10, 6, 8, 2, 16, 1, 56, 1)).stream.streamId)
        assertNull(push(8))
        assertFails { push(1, 10, 4, 1) }
    }

    @Test fun expiredCursorBootstrapsAndPullsAllPagesOnce() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = LarkClient(base, { "user" }, mock {
            requests += it
            when (requests.size) {
                1 -> Reply("""{"code":"LARK_CURSOR_EXPIRED"}""", 400)
                2 -> Reply("""{"cursor":"now"}""")
                3 -> Reply("""{"conversations":[{"conversationId":"1","maxSeq":"2"}],"nextPageToken":"p"}""")
                4 -> Reply("""{"messages":[{"conversationId":"1","seq":"1"}],"hasMore":true}""")
                5 -> Reply("""{"messages":[{"conversationId":"1","seq":"2"}]}""")
                6 -> Reply()
                7 -> Reply("""{"cursor":"later","conversations":[{"conversationId":"1","maxSeq":"2"}],"hasMore":true}""")
                else -> Reply("""{"cursor":"done"}""")
            }
        })
        val events = mutableListOf<LarkEvent>()
        val live = LarkRealtime(client, LarkCheckpoint("old")) { events += it }
        live.catchUp()
        live.accept(0x18001, byteArrayOf(10, 4, 16, 1, 24, 2))
        live.accept(0x18005, byteArrayOf(8, 1))
        assertEquals(8, requests.size)
        assertEquals("2", requests[4].url.parameters["fromSeq"])
        assertEquals("p", requests[5].url.parameters["pageToken"])
        assertEquals("done", live.checkpoint().cursor)
        val messages = events.filterIsInstance<LarkEvent.Push>().map { it.value }.filterIsInstance<MessagePush>()
        assertEquals(listOf("1", "2"), messages.map { it.message.seq })
    }

    @Test fun pushGapsRecoverBeforeDeliveryAndFailuresPreserveCursor() = runBlocking {
        var count = 0
        val client = LarkClient(base, { "user" }, mock {
            when (++count) {
                1 -> Reply("""{"messages":[{"conversationId":"1","seq":"1"}]}""")
                2 -> Reply("""{"cursor":"next","conversations":[{"conversationId":"1","maxSeq":"3"}]}""")
                else -> Reply("{}", 503)
            }
        })
        val values = mutableListOf<String?>()
        val live = LarkRealtime(client, LarkCheckpoint("old")) {
            if (it is LarkEvent.Push) values += (it.value as MessagePush).message.seq
        }
        live.accept(0x18001, byteArrayOf(10, 4, 16, 1, 24, 2))
        assertEquals(listOf<String?>("1", "2"), values)
        assertFailsWith<HttpError> { live.catchUp() }
        assertEquals("old", live.checkpoint().cursor)
        assertEquals(2L, live.checkpoint().sequences["1"])
    }

    @Test fun streamGapDuplicateReplaceAndTerminal() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = LarkClient(base, { "user" }, mock {
            requests += it
            Reply("""{"conversationId":"1","streamId":"2","state":"STREAM_STATE_ACTIVE","text":"AB","nextIndex":2}""")
        })
        val states = mutableListOf<Stream>()
        val live = LarkRealtime(client) { if (it is LarkEvent.StreamUpdated) states += it.stream }
        live.accept(0x18007, byteArrayOf(10, 6, 8, 2, 16, 1, 56, 1))
        val delta = StreamDelta("1", "2", "user", 2, "C", false, null)
        live.accept(delta)
        live.accept(delta)
        live.accept(StreamDelta("1", "2", "user", 3, "corrected", true, null))
        live.accept(StreamNotice(Stream("2", "1", state = StreamState.STREAM_STATE_FINISHED)))
        assertEquals(listOf("", "AB", "ABC", "corrected", null), states.map { it.text })
        assertEquals(1, requests.size)
        assertTrue(requests.single().url.encodedPath.endsWith("/1/streams/2"))
    }

    @Test fun boundedQueueAndFlowSubscription() = runBlocking {
        val client = LarkClient(base, { "user" }, mock { Reply("""{"cursor":"ok"}""") })
        val live = LarkRealtime(client, LarkCheckpoint("start"), capacity = 1)
        assertTrue(live.offer(0x18004, byteArrayOf(8, 1)))
        assertFalse(live.offer(0x18004, byteArrayOf(8, 1)))
        val first = async(start = CoroutineStart.UNDISPATCHED) { live.events.first() }
        val job = launch { live.run() }
        withTimeout(3000) {
            assertIs<TypingNotice>((first.await() as LarkEvent.Push).value)
            while (live.checkpoint().cursor != "ok") yield()
        }
        job.cancelAndJoin()
    }

    @Test fun newerPushValuesKeepTheirNumber() {
        val notice = assertIs<ChangeNotice>(decodePush(0x18005, byteArrayOf(8, 1, 16, 99)))
        assertEquals("99", notice.type?.name)
    }
}
