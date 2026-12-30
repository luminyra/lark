import type { Lark, LarkClient } from './lark.js'
import { checkClientMsgId } from './validate.js'

export interface LarkOutboxSnapshot {
  owner: string
  pending: Lark.SendMessageRequest[]
}

/** Bind each queue and its authenticated client to one app/account/device. */
export class LarkOutbox {
  readonly #pending = new Map<string, Lark.SendMessageRequest>()
  readonly #stop = new AbortController()
  #sending?: Promise<Lark.SendMessageResponse[]>

  constructor(private readonly client: Pick<LarkClient, 'sendMessage'>,
              private readonly owner: string, saved?: LarkOutboxSnapshot) {
    if (!owner.trim() || (saved && saved.owner !== owner)) throw new Error('Invalid outbox owner')
    for (const message of saved?.pending ?? []) this.enqueue(message)
  }

  enqueue(message: Lark.SendMessageRequest) {
    this.#stop.signal.throwIfAborted()
    checkClientMsgId(message.clientMsgId)
    if (this.#pending.has(message.clientMsgId)) throw new Error('Duplicate pending clientMsgId')
    this.#pending.set(message.clientMsgId, structuredClone(message))
  }

  snapshot(): LarkOutboxSnapshot {
    return { owner: this.owner, pending: structuredClone([...this.#pending.values()]) }
  }

  discard(clientMsgId: string) {
    if (this.#sending) throw new Error('Wait for flush to settle before discarding')
    return this.#pending.delete(clientMsgId)
  }

  /** Only an explicit flush retries the failed head, using the original idempotency key. */
  flush(): Promise<Lark.SendMessageResponse[]> {
    return this.#sending ??= Promise.resolve().then(async () => {
      const results: Lark.SendMessageResponse[] = []
      const { signal } = this.#stop
      signal.throwIfAborted()
      for (const [id, message] of this.#pending) {
        results.push(await this.client.sendMessage(structuredClone(message), signal))
        signal.throwIfAborted()
        this.#pending.delete(id)
      }
      return results
    }).finally(() => { this.#sending = undefined })
  }

  close() {
    this.#stop.abort()
    this.#pending.clear()
  }
}
