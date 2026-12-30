package dev.luminyra.lark

import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

sealed interface LarkEvent {
    /** Pulled messages and socket messages share the same deduplicated MessagePush path. */
    class Push(val value: LarkPush) : LarkEvent
    class Listed(val conversation: Conversation) : LarkEvent
    class Changed(val change: Change) : LarkEvent
    class Activity(val conversation: ConversationActivity) : LarkEvent
    class StreamUpdated(val stream: Stream) : LarkEvent
}

class LarkCheckpoint(val cursor: String? = null, val sequences: Map<String, Long> = emptyMap())

/**
 * One user's ordered delivery state. The optional sink may persist events before advancing
 * a high-water mark. Never call back into this object synchronously from that sink.
 */
class LarkRealtime(
    private val client: LarkClient,
    initial: LarkCheckpoint = LarkCheckpoint(),
    capacity: Int = 256,
    private val sink: suspend (LarkEvent) -> Unit = {},
) {
    init {
        require(capacity > 0 && initial.sequences.values.all { it >= 0 })
    }

    private val lock = Mutex()
    private var cursor = initial.cursor?.takeIf { it.isNotEmpty() }
    private val last = initial.sequences.toMutableMap()
    private val active = mutableMapOf<Pair<String, String>, Stream>()
    private val watched = mutableSetOf<String>()
    private val updates = MutableSharedFlow<LarkEvent>()
    val events = updates.asSharedFlow()
    private val queue = Channel<Pair<Int, ByteArray>>(capacity)
    private val overflow = AtomicBoolean()
    private val running = AtomicBoolean()

    suspend fun checkpoint() = lock.withLock { LarkCheckpoint(cursor, last.toMap()) }

    /** Non-blocking Pier callback. Queue overflow schedules a durable-state resync. */
    fun offer(command: Int, payload: ByteArray): Boolean {
        if (command !in 0x18001..0x18007) return false
        if (queue.trySend(command to payload.copyOf()).isSuccess) return true
        overflow.set(true)
        return false
    }

    /** Run once per session in a caller-owned coroutine. Errors propagate for explicit recovery. */
    suspend fun run() {
        check(running.compareAndSet(false, true)) { "Already consuming pushes" }
        try {
            for ((command, payload) in queue) {
                accept(command, payload)
                if (overflow.getAndSet(false)) catchUp()
            }
        } finally {
            running.set(false)
        }
    }

    suspend fun accept(command: Int, payload: ByteArray) {
        decodePush(command, payload)?.let { accept(it) }
    }

    suspend fun accept(push: LarkPush) = lock.withLock {
        when (push) {
            is MessagePush -> {
                val id = requireNotNull(push.message.conversationId)
                val seq = requireNotNull(push.message.seq).toLong()
                if (seq - 1 > last.getOrDefault(id, 0)) pull(id, seq - 1)
                deliver(id, push)
            }
            is ConversationNotice -> {
                emit(LarkEvent.Push(push))
                pull(push.conversationId, push.maxSeq.toLong())
            }
            is ChangeNotice -> {
                emit(LarkEvent.Push(push))
                sync()
            }
            is StreamDelta -> append(push)
            is StreamNotice -> {
                emit(LarkEvent.Push(push))
                update(push.stream)
            }
            else -> emit(LarkEvent.Push(push))
        }
    }

    /** Call on every authenticated connection, including reconnects. */
    suspend fun catchUp() = lock.withLock {
        sync()
        for (id in watched) listStreams(id)
        for ((cid, sid) in active.keys.toList()) {
            if (cid !in watched) recover(cid, sid)
        }
    }

    /** Opt into listing in-flight streams when entering a conversation and on reconnect. */
    suspend fun watchStreams(conversationId: String, enabled: Boolean = true) = lock.withLock {
        if (enabled) {
            watched.add(conversationId)
            listStreams(conversationId)
        } else {
            watched.remove(conversationId)
            active.keys.removeAll { it.first == conversationId }
        }
    }

    private suspend fun emit(event: LarkEvent) {
        sink(event)
        updates.emit(event)
    }

    private suspend fun sync() {
        do {
            val page = try {
                client.sync(SyncRequest(cursor))
            } catch (e: HttpError) {
                if (cursor == null || e.code != "LARK_CURSOR_EXPIRED") throw e
                cursor = null
                client.sync()
            }
            val next = requireNotNull(page.cursor).also { require(it.isNotBlank()) }
            if (cursor == null) {
                pages { token ->
                    val list = client.listConversations(ListConversationsRequest(pageToken = token))
                    for (conversation in list.conversations.orEmpty()) {
                        emit(LarkEvent.Listed(conversation))
                        pull(requireNotNull(conversation.conversationId), conversation.maxSeq?.toLong() ?: 0)
                    }
                    list.nextPageToken
                }
            }
            for (change in page.changes.orEmpty()) {
                emit(LarkEvent.Changed(change))
                val id = change.conversationId ?: continue
                when (change.type) {
                    ChangeType.CHANGE_TYPE_LEFT, ChangeType.CHANGE_TYPE_REMOVED, ChangeType.CHANGE_TYPE_DISBANDED -> {
                        active.keys.removeAll { it.first == id }
                        watched.remove(id)
                    }
                    ChangeType.CHANGE_TYPE_CLEARED -> last[id] = maxOf(last[id] ?: 0, change.clearedThrough?.toLong() ?: 0)
                    else -> Unit
                }
            }
            for (item in page.conversations.orEmpty()) {
                emit(LarkEvent.Activity(item))
                pull(requireNotNull(item.conversationId), item.maxSeq?.toLong() ?: 0)
            }
            check(page.hasMore != true || next != cursor) { "Sync cursor did not advance" }
            cursor = next
        } while (page.hasMore == true)
    }

    private suspend fun pages(fetch: suspend (String?) -> String?) {
        var token: String? = null
        do {
            val next = fetch(token)?.takeIf { it.isNotBlank() }
            check(next == null || next != token) { "Page token did not advance" }
            token = next
        } while (token != null)
    }

    private suspend fun pull(id: String, target: Long) {
        if (target <= (last[id] ?: 0)) return
        do {
            val previous = last[id] ?: 0
            if (previous == Long.MAX_VALUE) return
            val page = client.pullMessages(PullMessagesRequest(
                id, (previous + 1).toString(), 200, Direction.DIRECTION_FORWARD,
            ))
            for (message in page.messages.orEmpty()) deliver(id, MessagePush(message, null))
            check(page.hasMore != true || (last[id] ?: 0) > previous) { "Message page did not advance" }
        } while (page.hasMore == true)
    }

    private suspend fun deliver(id: String, push: MessagePush) {
        val message = push.message
        require(message.conversationId == id)
        val seq = requireNotNull(message.seq).toLong()
        require(seq > 0)
        if (seq <= (last[id] ?: 0)) return
        emit(LarkEvent.Push(push))
        last[id] = seq
        message.streamId?.let { active.remove(id to it) }
    }

    private suspend fun listStreams(id: String) {
        val missing = active.keys.filter { it.first == id }.toMutableSet()
        pages { token ->
            val page = client.listStreams(ListStreamsRequest(id, token))
            for (stream in page.streams.orEmpty()) {
                missing.remove(id to requireNotNull(stream.streamId))
                update(stream)
            }
            page.nextPageToken
        }
        for ((cid, sid) in missing) recover(cid, sid)
    }

    private suspend fun recover(id: String, sid: String) {
        try {
            update(client.getStream(GetStreamRequest(id, sid)))
        } catch (e: HttpError) {
            if (e.status != 404) throw e
            active.remove(id to sid)
        }
    }

    private suspend fun append(delta: StreamDelta) {
        val key = delta.conversationId to delta.streamId
        val before = active[key]
        if (before == null || delta.index > (before.nextIndex ?: 0)) recover(key.first, key.second)
        val stream = active[key] ?: return
        if (delta.index != (stream.nextIndex ?: 0)) return
        val text = if (delta.replace) delta.text else stream.text.orEmpty() + delta.text
        emit(LarkEvent.Push(delta))
        update(stream.copy(text = text, nextIndex = delta.index + 1, expireTime = delta.expireTime))
    }

    private suspend fun update(stream: Stream) {
        val key = requireNotNull(stream.conversationId) to requireNotNull(stream.streamId)
        val isActive = stream.state == StreamState.STREAM_STATE_ACTIVE
        if (isActive && (active[key]?.nextIndex ?: 0) > (stream.nextIndex ?: 0)) return
        emit(LarkEvent.StreamUpdated(stream))
        if (isActive) active[key] = stream else active.remove(key)
    }
}
