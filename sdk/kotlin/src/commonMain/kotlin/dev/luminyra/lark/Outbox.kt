package dev.luminyra.lark

import kotlinx.atomicfu.locks.reentrantLock
import kotlinx.atomicfu.locks.withLock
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

    private val lock = reentrantLock()
    private val pending = linkedMapOf<String, SendMessageRequest>()
    private var sending: Job? = null
    private var closed = false

    init {
        require(owner.isNotBlank() && (saved == null || saved.owner == owner))
        saved?.pending?.forEach(::enqueue)
    }

    private fun SendMessageRequest.snapshotCopy() = copy(mentions = mentions?.toList())

    fun snapshot() = lock.withLock { Snapshot(owner, pending.values.map { it.snapshotCopy() }) }

    fun enqueue(input: SendMessageRequest) = lock.withLock {
        check(!closed)
        require(input.clientMsgId !in pending)
        pending[input.clientMsgId] = input.snapshotCopy()
    }

    fun discard(clientMsgId: String): Boolean = lock.withLock {
        check(sending == null)
        pending.remove(clientMsgId) != null
    }

    /** Reject overlapping flushes so a failed attempt cannot trigger an unsolicited retry. */
    suspend fun flush(): List<SendMessageResponse> = coroutineScope {
        val job = coroutineContext.job
        val sent = mutableListOf<SendMessageResponse>()
        lock.withLock {
            if (closed) throw CancellationException("Outbox closed")
            check(sending == null) { "Flush already running" }
            sending = job
        }
        try {
            while (true) {
                val input = lock.withLock { pending.values.firstOrNull() } ?: break
                job.ensureActive()
                sent.add(send(input.snapshotCopy()))
                job.ensureActive()
                lock.withLock { pending.remove(input.clientMsgId) }
            }
            sent
        } finally {
            lock.withLock { sending = null }
        }
    }

    fun close() {
        val active = lock.withLock {
            closed = true
            pending.clear()
            sending
        }
        active?.cancel()
    }
}
