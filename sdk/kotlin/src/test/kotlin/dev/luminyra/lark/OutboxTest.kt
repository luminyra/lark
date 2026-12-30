package dev.luminyra.lark

import kotlin.test.*
import kotlinx.coroutines.*
import kotlinx.serialization.json.Json

class OutboxTest {
    @Test fun retriesInOrderWithSameOwner() = runBlocking {
        val box = LarkOutbox("a") {
            if (it.clientMsgId == "two") error("offline")
            SendMessageResponse()
        }
        listOf("one", "two", "three").forEach {
            box.enqueue(SendMessageRequest(conversationId = "1", clientMsgId = it))
        }
        assertFailsWith<IllegalStateException> { box.flush() }
        val saved = Json.decodeFromString<LarkOutbox.Snapshot>(Json.encodeToString(box.snapshot()))
        assertEquals(listOf("two", "three"), saved.pending.map { it.clientMsgId })
        assertFailsWith<IllegalArgumentException> { LarkOutbox("b", saved) { error("unexpected") } }
        val restored = LarkOutbox("a", saved) { SendMessageResponse(duplicate = it.clientMsgId == "two") }
        assertEquals(listOf(true, false), restored.flush().map { it.duplicate })
        assertTrue(restored.snapshot().pending.isEmpty())
    }

    @Test fun closeCancelsPendingSend() = runBlocking {
        val box = LarkOutbox("a") { awaitCancellation() }
        box.enqueue(SendMessageRequest(conversationId = "1", clientMsgId = "id"))
        val attempt = async(start = CoroutineStart.UNDISPATCHED) { box.flush() }
        assertFailsWith<IllegalStateException> { box.flush() }
        box.close()
        assertFailsWith<CancellationException> { attempt.await() }
        assertTrue(box.snapshot().pending.isEmpty())
    }
}
