# @luminyra/lark

Conversations, membership, messages, sync, reactions, attachments and streams.
Browser ES modules with TypeScript declarations. Push decoding uses the
minimal protobufjs reader and a field table generated from socket.proto.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`sdk/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-lark-0.1.0.tgz
```

## Usage

```ts
import { LarkClient } from '@luminyra/lark'

const lark = new LarkClient({ baseUrl: '/lark', accessToken })
const clientMsgId = crypto.randomUUID()
const message = await lark.sendMessage({
  conversationId: '0', peerId, clientMsgId, text: 'Hi',
})
```

For a first direct message use conversation ID `'0'` with a peer ID.
Use a client message ID of 1–64 UTF-8 bytes, excluding ASCII spaces and
control characters (0–32 and 127). Reuse it when retrying a send or stream start.
Fetch missed messages after a gap or reconnect.

## Realtime delivery

Use an authenticated Pier session from `@luminyra/pier`, or supply a compatible
`PushSource`. Bind each checkpoint to a single account, app and local message
store. Restore only sequences for messages already applied to that store.

```ts
import { LarkRealtime } from '@luminyra/lark'
const live = new LarkRealtime(lark, {
  checkpoint: savedCheckpoint,
  conversations: [openConversationId],
  onPush: event => {
    if (event.type === 'MessagePush') applyMessage(event.data.message)
  },
  onStream: renderStream,
  onChange: applyChange,
  onCheckpoint: saveCheckpoint,
  onError: reportError,
})
live.attach(pierSession)
pierSession.start()
// When leaving this account:
live.close()
```

Every connection triggers paged Sync and missing-message recovery. Message
gaps and large-group notices trigger forward pulls from the last sequence.
Pulled messages and live pushes share the same deduplicated MessagePush path.
Callbacks should apply updates synchronously before saving a checkpoint.
Stream deltas support replacements. Missing indices trigger GetStream,
and reconnects reload listed conversations and previously active streams.
After a transient failure, call `await live.recover()` to retry.
`close()` detaches and cancels recovery, leaving the shared socket open.

For a custom dispatcher, `decodePush(frame)` decodes MessagePush,
ConversationNotice, ReadReceipt, TypingNotice, ChangeNotice, StreamDelta
and StreamNotice. Unrelated commands return undefined. Malformed wire
data may throw. Supply only push frames from Pier.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Contracts

The `Lark` type namespace follows ProtoJSON with lowerCamelCase,
decimal strings for 64-bit integers, Base64 bytes, enum names and timestamp
strings. Path fields are required. The server enforces business rules.

Review access and HTTP bindings before changing the shared user method
list in [sdk/contract/rpc.json](../../sdk/contract/rpc.json). Run `npm run generate` after
changing this list or the service's [protobuf contracts](../../api/proto).
The [generator](tool/generate.mjs) is the same file in every service.
Change it in [luminyra/.github](https://github.com/luminyra/.github/blob/main/sdk/generate.mjs)
and copy it over. Check in the generated source. `npm test` checks for drift, compiles the
package and its typed consumer, and runs mock transport tests.

## Pending messages

Create a `LarkOutbox` per authenticated app, account and device. Use the same
stable owner string for restore. Store snapshots securely if persistence is
needed, since they contain message bodies. Clear storage and call `close()`
before changing accounts. Aborting cannot retract a write already received.

```ts
import { LarkOutbox } from '@luminyra/lark'
const queue = new LarkOutbox(client, owner, savedSnapshot)
queue.enqueue({ conversationId, clientMsgId: crypto.randomUUID(), text: 'Hello' })
await save(queue.snapshot())
try {
  await queue.flush()
} finally {
  await save(queue.snapshot())
}
```

A failed send leaves it and later messages queued. Call `flush()` again to
reuse the same IDs, or `discard(clientMsgId)` after a permanent failure.
Concurrent flushes share one promise. No background retries are scheduled.
