import type { Lark, LarkClient } from './lark.js'
import { decodePush, type LarkPush, type PushFrame } from './push.js'

export interface PushSource {
  subscribe(listener: { onConnected(): void, onPush(frame: PushFrame): void }): () => void
}

export interface LarkCheckpoint {
  cursor?: string
  /** Last applied sequence per conversation, scoped to the current user. */
  sequences?: Record<string, string>
}

export interface RealtimeOptions {
  checkpoint?: LarkCheckpoint
  /** Active conversations whose partial streams need restoring on connect. */
  conversations?: string[]
  onPush?: (push: LarkPush) => void
  onChange?: (change: Lark.Change) => void
  onStream?: (stream: Lark.Stream) => void
  onCheckpoint?: (checkpoint: LarkCheckpoint) => void
  onError: (error: unknown) => void
}

type History = Pick<LarkClient, 'pullMessages' | 'sync' | 'listStreams' | 'getStream'>

function id(value?: string): string {
  if (!value || !/^[1-9]\d*$/.test(value)) throw new TypeError('Expected positive decimal identifier')
  return value
}

/** Serializes incoming frames with HTTP recovery for one signed-in user. */
export class LarkRealtime {
  readonly #client: History
  readonly #options: RealtimeOptions
  readonly #controller = new AbortController()
  readonly #streams = new Map<string, Lark.Stream>()
  readonly #ended = new Set<string>()
  readonly #sequences = new Map<string, bigint>()
  readonly #watched: Set<string>
  #cursor?: string
  #detach?: () => void
  #tail: Promise<void> = Promise.resolve()

  constructor(client: History, options: RealtimeOptions) {
    this.#client = client
    this.#options = options
    this.#cursor = options.checkpoint?.cursor
    this.#watched = new Set(options.conversations?.map(id))
    for (const [conversation, seq] of Object.entries(options.checkpoint?.sequences ?? {})) {
      this.#sequences.set(id(conversation), seq === '0' ? 0n : BigInt(id(seq)))
    }
  }

  get checkpoint(): LarkCheckpoint {
    const sequences = Object.fromEntries([...this.#sequences].map(([key, seq]) => [key, seq.toString()]))
    return { cursor: this.#cursor, sequences }
  }

  attach(source: PushSource): void {
    this.#controller.signal.throwIfAborted()
    this.#detach?.()
    const run = (job: Promise<void>) => void job.catch(error => {
      if (!this.#controller.signal.aborted) this.#options.onError(error)
    })
    this.#detach = source.subscribe({
      onConnected: () => run(this.recover()),
      onPush: frame => run(this.receive(frame)),
    })
  }

  close(): void {
    this.#controller.abort()
    this.#detach?.()
    this.#detach = undefined
    this.#streams.clear()
    this.#ended.clear()
  }

  #enqueue(job: () => Promise<void>): Promise<void> {
    const task = this.#tail.then(() => {
      this.#controller.signal.throwIfAborted()
      return job()
    })
    this.#tail = task.catch(() => {})
    return task
  }

  receive(frame: PushFrame): Promise<void> {
    return this.#enqueue(async () => {
      const event = decodePush(frame)
      if (!event) return
      switch (event.type) {
        case 'MessagePush': {
          const message = event.data.message
          const conversation = id(message?.conversationId)
          const seq = BigInt(id(message?.seq))
          const last = this.#sequences.get(conversation) ?? 0n
          if (seq > last + 1n) await this.#pull(conversation, seq - 1n)
          this.#message(conversation, message!, event.data.conversationType)
          break
        }
        case 'ConversationNotice':
          await this.#pull(id(event.data.conversationId), BigInt(id(event.data.maxSeq)))
          break
        case 'ChangeNotice': await this.#sync(); break
        case 'StreamDelta':
          if (!await this.#delta(event.data)) return
          break
        case 'StreamNotice':
          if (!event.data.stream || !this.#stream(event.data.stream)) return
          break
      }
      this.#controller.signal.throwIfAborted()
      if (event.type !== 'MessagePush') this.#options.onPush?.(event)
      if (event.type === 'MessagePush' || event.type === 'ConversationNotice') {
        this.#options.onCheckpoint?.(this.checkpoint)
      }
    })
  }

  recover(): Promise<void> {
    return this.#enqueue(async () => {
      await this.#sync()
      const conversations = new Set(this.#watched)
      for (const stream of this.#streams.values()) conversations.add(id(stream.conversationId))
      for (const conversation of conversations) await this.#restoreStreams(conversation)
    })
  }

  async #sync(): Promise<void> {
    const signal = this.#controller.signal
    const seen = new Set<string | undefined>()
    for (;;) {
      seen.add(this.#cursor)
      const page = await this.#client.sync({ cursor: this.#cursor }, signal)
      signal.throwIfAborted()
      if (page.hasMore && (!page.cursor || seen.has(page.cursor))) throw new Error('Stalled sync cursor')
      for (const item of page.conversations ?? []) {
        if (item.maxSeq && item.maxSeq !== '0') await this.#pull(id(item.conversationId), BigInt(id(item.maxSeq)))
      }
      signal.throwIfAborted()
      for (const change of page.changes ?? []) this.#options.onChange?.(change)
      this.#cursor = page.cursor ?? this.#cursor
      this.#options.onCheckpoint?.(this.checkpoint)
      if (!page.hasMore) return
    }
  }

  async #pull(conversationId: string, target: bigint): Promise<void> {
    const signal = this.#controller.signal
    let last = this.#sequences.get(conversationId) ?? 0n
    while (last < target) {
      const page = await this.#client.pullMessages({
        conversationId, fromSeq: String(last + 1n), direction: 'DIRECTION_FORWARD', limit: 200,
      }, signal)
      signal.throwIfAborted()
      for (const message of page.messages ?? []) this.#message(conversationId, message)
      const next = this.#sequences.get(conversationId) ?? 0n
      if (!page.hasMore) {
        // Cleared or inaccessible history can leave gaps below the server's high water mark.
        const max = BigInt(page.maxSeq ?? '0')
        const through = max < target ? max : target
        if (through > next) this.#sequences.set(conversationId, through)
        if (through < target && next < target) throw new Error('History not yet available')
        return
      }
      if (next <= last) throw new Error('Stalled message page')
      last = next
    }
  }

  #message(conversation: string, message: Lark.Message, conversationType?: Lark.ConversationType): void {
    this.#controller.signal.throwIfAborted()
    if (message.conversationId !== conversation) throw new Error('Unexpected conversation')
    const seq = BigInt(id(message.seq))
    if (seq <= (this.#sequences.get(conversation) ?? 0n)) return
    this.#options.onPush?.({ type: 'MessagePush', command: 98305, data: { message, conversationType } })
    this.#sequences.set(conversation, seq)
  }

  async #restoreStreams(conversationId: string): Promise<void> {
    const signal = this.#controller.signal
    const missing = new Set([...this.#streams].filter(([, s]) => s.conversationId === conversationId).map(([key]) => key))
    const seen = new Set<string>()
    let pageToken: string | undefined
    do {
      const page = await this.#client.listStreams({ conversationId, pageToken }, signal)
      signal.throwIfAborted()
      for (const stream of page.streams ?? []) {
        if (stream.conversationId !== conversationId) throw new Error('Unexpected stream conversation')
        missing.delete(id(stream.streamId))
        this.#stream(stream)
      }
      pageToken = page.nextPageToken
      if (pageToken && seen.has(pageToken)) throw new Error('Stalled stream page')
      if (pageToken) seen.add(pageToken)
    } while (pageToken)
    for (const streamId of missing) await this.#fetchStream(conversationId, streamId)
  }

  async #fetchStream(conversationId: string, streamId: string): Promise<void> {
    const signal = this.#controller.signal
    const stream = await this.#client.getStream({ conversationId, streamId }, signal)
    signal.throwIfAborted()
    if (stream.streamId !== streamId || stream.conversationId !== conversationId) throw new Error('Unexpected stream')
    this.#stream(stream)
  }

  async #delta(delta: Lark.StreamDelta): Promise<boolean> {
    const streamId = id(delta.streamId)
    const conversationId = id(delta.conversationId)
    const index = delta.index ?? 0
    if (this.#ended.has(streamId)) return false
    let previous = this.#streams.get(streamId)
    if (index > (previous?.nextIndex ?? 0)) {
      await this.#fetchStream(conversationId, streamId)
      previous = this.#streams.get(streamId)
      if (!previous || index > (previous.nextIndex ?? 0)) return false
    }
    if (index < (previous?.nextIndex ?? 0)) return false
    return this.#stream({
      ...previous, streamId, conversationId, senderId: delta.senderId, expireTime: delta.expireTime,
      text: (delta.replace ? '' : (previous?.text ?? '')) + (delta.text ?? ''),
      nextIndex: index + 1, state: 'STREAM_STATE_ACTIVE',
    })
  }

  #stream(stream: Lark.Stream): boolean {
    this.#controller.signal.throwIfAborted()
    const key = id(stream.streamId)
    if (this.#ended.has(key)) return false
    const previous = this.#streams.get(key)
    if (previous && previous.conversationId !== stream.conversationId) throw new Error('Unexpected stream conversation')
    if (stream.state === 'STREAM_STATE_ACTIVE') {
      if (previous && (stream.nextIndex ?? 0) <= (previous.nextIndex ?? 0)) return false
      this.#streams.set(key, { ...stream })
    } else {
      this.#streams.delete(key)
      this.#ended.add(key)
      if (this.#ended.size > 1024) this.#ended.delete(this.#ended.values().next().value!)
    }
    this.#options.onStream?.(stream)
    return true
  }
}
