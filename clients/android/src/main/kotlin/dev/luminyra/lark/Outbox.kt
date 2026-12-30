package dev.luminyra.lark

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.job
import kotlinx.serialization.Serializable

/** FIFO for a single app, account and device. No implicit retries. */
class LarkOutbox(
    private val owner: String,
    saved: Snapshot? = null,
    private val send: suspend (SendMessageRequest) -> SendMessageResponse,
) {
    @Serializable
    data class Snapshot(val owner: String, val pending: List<SendMessageRequest>) {
        override fun toString() = "Snapshot([redacted])"
    }

    private val pending = linkedMapOf<String, SendMessageRequest>()
    private var sending: Job? = null
    private var closed = false

    init {
        require(owner.isNotBlank() && (saved == null || saved.owner == owner))
        saved?.pending?.forEach(::enqueue)
    }

    private fun SendMessageRequest.snapshotCopy() = copy(mentions = mentions?.toList())

    @Synchronized
    fun snapshot() = Snapshot(owner, pending.values.map { it.snapshotCopy() })

    @Synchronized
    fun enqueue(input: SendMessageRequest) {
        check(!closed)
        require(input.clientMsgId !in pending)
        pending[input.clientMsgId] = input.snapshotCopy()
    }

    @Synchronized
    fun discard(clientMsgId: String): Boolean {
        check(sending == null)
        return pending.remove(clientMsgId) != null
    }

    /** Reject overlapping flushes so a failed attempt cannot trigger an unsolicited retry. */
    suspend fun flush(): List<SendMessageResponse> = coroutineScope {
        val job = coroutineContext.job
        val sent = mutableListOf<SendMessageResponse>()
        synchronized(this@LarkOutbox) {
            if (closed) throw CancellationException("Outbox closed")
            check(sending == null) { "Flush already running" }
            sending = job
        }
        try {
            while (true) {
                val input = synchronized(this@LarkOutbox) { pending.values.firstOrNull() } ?: break
                job.ensureActive()
                sent.add(send(input.snapshotCopy()))
                job.ensureActive()
                synchronized(this@LarkOutbox) { pending.remove(input.clientMsgId) }
            }
            sent
        } finally {
            synchronized(this@LarkOutbox) { sending = null }
        }
    }

    fun close() {
        val active = synchronized(this) {
            closed = true
            pending.clear()
            sending
        }
        active?.cancel()
    }
}
