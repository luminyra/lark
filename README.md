<img align="right" src="https://images.luminyra.dev/luminyra/github/lark/logo.webp" alt="A small brass lark perched on a teal speech bubble." width="96" height="96">

# lark

lark is the message service of an instant messaging platform. It keeps the conversations and messages of your apps' users. Each message gets its number in its conversation, and lark delivers it at once to every connected device of the members, through [pier](https://github.com/luminyra/pier). Devices that are offline or in the background get a push notification. Clients on Android, iOS, macOS, Windows and the web send over their pier connection or over gRPC and HTTP/JSON, and catch up after time offline with one incremental sync.

- **Direct conversations and groups.** A direct conversation is unique to a pair of users. A group has a name, a picture and an owner, and owners and admins add, remove, promote and mute. Every user ID is a [ward](https://github.com/luminyra/ward) user, and each ward app has conversations of its own.
- **Numbered messages.** Each conversation numbers its messages 1, 2, 3, … with no gaps clients need to care about, so a device knows what it misses from the highest number it has. Message IDs are snowflakes, unique across conversations.
- **Sent once.** A client names each message with its own ID. A send retried after a lost answer returns the first message and does not post it again.
- **Text, pictures, files, voice, video and your own kinds.** Attachments are uploaded straight to an S3-compatible bucket with presigned URLs. A message refers to the attachment by key and never carries the bytes.
- **Recall and edit.** Senders take back a message within `messages.recall_window` and correct a text within `messages.edit_window`. Group moderators recall anything. Both are numbered events, so every device sees them in order.
- **Read positions and receipts.** Each member has a read position. Unread counts follow from it, and the other side of a direct conversation sees it move.
- **Incremental sync.** A device keeps an opaque cursor. One call returns what changed for its user since then: joins, removals, mutes, reads on other devices, and the conversations with new messages up to their newest number.
- **Delivered after commit.** Frames and notifications are written in the transaction of the change that needs them and sent once it commits, in commit order for each conversation. A message that rolled back is never seen.
- **Push notifications.** lark sends APNs, FCM and WNS notifications to the tokens your users' devices register with ward. It skips devices that have the app open and members who muted the conversation. Notifications of one conversation replace each other, and the badge is the total unread count.
- **Word filter.** lark checks texts against word lists. Matches are masked or the message is refused, and the lists reload when their files change.
- **Limits.** lark limits each user's send rate across replicas, and also the size of messages, groups and attachments. Only members send.
- **Replicas.** lark is stateless apart from PostgreSQL and NATS. Run as many replicas as you like.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/lark/cover.webp" alt="A brass lark sings on a wire strung between two teal speech bubbles at dawn." width="640"></p>

## Contents

- [Status](#status) · [Quick start](#quick-start) · [How it works](#how-it-works) · [Conversations](#conversations) · [Messages](#messages) · [Unread counts](#unread-counts) · [Syncing](#syncing)
- [Delivery](#delivery) · [Push notifications](#push-notifications) · [Hearing from ward](#hearing-from-ward) · [API](#api) · [Errors](#errors) · [Configuration](#configuration) · [Operating lark](#operating-lark) · [Limitations](#limitations) · [Development](#development)

## Status

First release, not yet tagged. The configuration, the API and the error codes may still change before 1.0.

```sh
go install github.com/luminyra/lark/cmd/lark@latest
```

## Quick start

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/lark/demo.webp"><img src="https://images.luminyra.dev/luminyra/github/lark/demo.webp" alt="A message sent over pier is numbered by lark, delivered to the other devices and pushed to the offline one." width="760"></a></p>

lark needs PostgreSQL, the NATS cluster that pier uses with JetStream on, and a ward to sign users in. `make dev` runs lark, PostgreSQL and NATS with Compose. The first time, it writes `deploy/lark.local.yaml` from [deploy/lark.yaml](deploy/lark.yaml). Fill in the ward app first:

```sh
make dev                        # Writes deploy/lark.local.yaml and stops
$EDITOR deploy/lark.local.yaml  # The app's ID and a secret key from ward
make dev                        # lark on :8080 (HTTP), :9090 (gRPC) and :9100 (metrics, probes)
```

Then point pier's service 1 at lark:

```yaml
# pier.yaml
services:
  - {id: 1, name: chat, subject: chat, timeout: 5s}
```

With an access token from ward, a user talks to lark over HTTP:

```sh
token=…  # ward's access token for ada
curl -s -H "Authorization: Bearer $token" -d '{"peerId":"bob"}' localhost:8080/v1/conversations:direct
# {"conversationId":"7340…","type":"CONVERSATION_TYPE_DIRECT",…}
curl -s -H "Authorization: Bearer $token" \
  -d '{"clientMsgId":"0b6f…","kind":"MESSAGE_KIND_TEXT","text":"hi"}' \
  localhost:8080/v1/conversations/7340…/messages
# {"message":{"messageId":"7340…","conversationId":"7340…","seq":"1","senderId":"ada",…}}
```

The same message over pier is command `0x00010001` with a `SendMessageRequest` payload. bob's connected devices get it as a `MessagePush` frame.

## How it works

```
 clients ── pier ── NATS im.rpc.chat ──┐            ┌── NATS im.push.<node> ── pier ── clients
 clients ── HTTP/gRPC ─────────────────┤            │
                                       ▼            │
                                     lark ── PostgreSQL ── outbox relays ──┘
                                       │                         └── beam ── APNs / FCM / WNS
 ward ── webhooks ── pier ─────────────┘   ward ── push tokens ──┘
```

1. A request comes in over pier, as a [dove](https://github.com/luminyra/dove) request on `im.rpc.chat` in queue group `lark`, or over HTTP or gRPC with a ward access token checked against ward's JWKS with [seal](https://github.com/luminyra/seal).
2. lark writes the change in one PostgreSQL transaction: the message with its number, the conversation's counters, the changes to the members' logs, and the frames and notifications to send, in two outbox tables.
3. After the commit, each replica's relays pick up the staged events in commit order. The delivery relay hands frames to a [moor](https://github.com/luminyra/moor) router, which publishes them to the pier nodes that hold the members' connections. The push relay sends notifications with [beam](https://github.com/luminyra/beam).
4. Devices that missed a frame, or were offline, sync and pull the messages they lack.

## Conversations

| | Direct | Group |
| --- | --- | --- |
| Created by | `CreateDirectConversation`, or the first `SendMessage` with `peer_id` | `CreateGroup`, with a name, members and an optional picture |
| Members | Exactly the two users. Each may hide it, and a new message shows it again | The owner, admins and members, up to `groups.max_members` |
| Who changes it | Nobody | The owner and admins rename it, change the picture and add or remove members. Members add others if `groups.members_can_add` is set. Only the owner promotes, transfers ownership and disbands |

Every change to a group, such as a join, a removal, a rename or a new owner, is posted to it as a numbered system message, so the members' devices see it in order with the messages. A member reads nothing from before they joined. Each member mutes, hides or leaves a conversation for themselves, and an owner who leaves hands the group to the longest-standing admin, or else the longest-standing member.

## Messages

`SendMessage` takes a `client_msg_id`, which is unique per sender and conversation, a kind and its content:

| Kind | Content |
| --- | --- |
| `TEXT` | Text, up to `messages.max_text_bytes`. The word filter checks it |
| `IMAGE`, `FILE`, `AUDIO`, `VIDEO` | An attachment: its key from `CreateUpload`, its type, size, name, dimensions or duration, and a thumbnail key |
| `CUSTOM` | Your own type name and bytes, up to `messages.max_custom_bytes` |

Attachments are uploaded in three steps. `CreateUpload` checks the size and type against `uploads.<kind>`, then returns a key under the conversation and a presigned `PUT` URL. The client uploads the file and sends a message that names the key. A message may only name keys of its own conversation. `GetDownloadURL` presigns a download for members.

`SYSTEM`, `RECALL` and `EDIT` are lark's own kinds, and clients never send them. A recall erases the message's content and posts a `RECALL` event that names it. An edit replaces a text and posts an `EDIT` event. Both events are numbered like messages, so a device that pulls a range sees what happened to it.

## Unread counts

A member's unread count is the number of messages that count, posted after their read position:

- Text, attachment and custom messages count. System messages, recall and edit events do not, and a recalled message still counts until it is read.
- Sending a message reads the conversation up to it for the sender, so their own messages are never unread.
- `MarkRead` moves the read position forward to a number, or to the newest message, and never back. A read on one device reaches the user's other devices as a `READ` change and, in a direct conversation, reaches the other side as a `ReadReceipt`. In groups up to `delivery.full_push_limit` members, the other members get it too, if `groups.read_receipts` is set.

lark counts in O(1): each conversation keeps the running number of counting messages, `msg_count`. Each member keeps that number as it was at their read position, and the count is the difference.

## Syncing

A device syncs when it connects, when it gets a `ChangeNotice` or `ConversationNotice`, and when it sees a gap in the message numbers:

1. A new device calls `Sync` with an empty cursor, which returns a cursor of the present, then lists its conversations with `ListConversations`.
2. From then on, `Sync(cursor)` returns:
   - The changes to its user since the cursor, from the user's change log: joined, left, removed, role changed, muted, read and hidden, each with the conversation.
   - The conversations with activity since the cursor, each with its newest number, `max_seq`, and the user's read position.
   - A new cursor, and `has_more` when it should call again.
3. For each conversation whose `max_seq` passes what the device has, it pulls the missing range with `PullMessages`.

The cursor holds the position in the change log and a database timestamp. Activity is read from a little before that time, `sync.margin`, so a transaction that committed late with an earlier timestamp is still seen. A device may see a conversation twice, but never misses one. Cursors older than `sync.retention` fail with `LARK_CURSOR_EXPIRED`, and the device then lists its conversations again.

## Delivery

Frames are delivered at most once and arrive within `delivery.interval` of the commit, in commit order per conversation. Each event is keyed by its conversation, so one conversation's frames never overtake each other. A device that misses a frame finds the gap by number and pulls.

| Frame | Command | Sent to |
| --- | --- | --- |
| `MessagePush` | `0x00018001` | Every member's connections, the full message, except the sending connection |
| `ConversationNotice` | `0x00018002` | Instead of `MessagePush` in groups larger than `delivery.full_push_limit`: the conversation and its new `max_seq`, for the device to pull |
| `ReadReceipt` | `0x00018003` | The other member of a direct conversation, and group members as [above](#unread-counts) |
| `TypingNotice` | `0x00018004` | The other members, in conversations up to `full_push_limit`. Not stored |
| `ChangeNotice` | `0x00018005` | The user's own devices, when their change log grows: sync |

Sending a 1,000-member group's every message in full would cost 1,000 frames each, most of them to devices that never open the group. Large groups therefore get a small notice per message and devices pull what they show, while small groups, where every member reads along, get the message at once.

The members are read when the event is relayed, not when it is staged, so a frame never reaches someone who has left. lark skips a member who joined after the message.

## Push notifications

Each recipient's sessions get a notification unless they have a connection with the app in the foreground. A connected device in the background gets both the frame and the notification. Muted members get none, and neither does the sender.

- **Tokens** come from ward's push targets, read with the app's secret key and cached for `ward.targets_ttl`. A `session.ended` webhook drops the user's cached tokens on every replica.
- **Content** is the sender's name and the text, or a word from `push.texts` for attachments, with the group's name as the title in groups. Set `push.hide_previews` to send `push.texts.hidden` instead.
- **Collapsing.** Notifications of one conversation share a collapse key and a thread, so each replaces the last on the device, and the badge is the user's unread count over the conversations they did not mute.
- **Failures.** A token that its service reports as unregistered is dropped and reported to ward, which deletes it. A retryable failure is sent again after a growing delay, up to `push.max_attempts` times.

Each app configures its own APNs, APNs sandbox, FCM and WNS credentials. A token of a provider the app does not configure gets nothing.

## Hearing from ward

ward has one webhook URL per app, which points at pier. Set pier's `webhook.forward_url` to lark's `http.webhook_path`, `/hooks/ward`, and put the app's secret in `apps[].webhook_secrets`. lark verifies every webhook with [hail](https://github.com/luminyra/hail):

| Webhook | lark |
| --- | --- |
| `user.created`, `user.updated` | Keeps the user's display name, for notifications |
| `user.deleted` | Removes the user from their conversations. With `users.on_delete: anonymize` it also clears their ID from their messages |
| `session.ended` | Drops the user's cached push tokens on every replica |

## API

The protobuf definitions are in [api/proto/lark/chat/v1](api/proto/lark/chat/v1), and the generated Go code is in `api/gen/go`. Over pier, the high 16 bits of a command are lark's service, 1, and the payload is the request message:

| Command | Method | Request → response |
| --- | --- | --- |
| `0x00010001` | SendMessage | `SendMessageRequest` → `SendMessageResponse` |
| `0x00010002` | MarkRead | `MarkReadRequest` → `MarkReadResponse` |
| `0x00010003` | Typing | `TypingRequest` → `TypingResponse` |
| `0x00010004` | Sync | `SyncRequest` → `SyncResponse` |
| `0x00010005` | PullMessages | `PullMessagesRequest` → `PullMessagesResponse` |
| `0x00010006` | RecallMessage | `RecallMessageRequest` → `RecallMessageResponse` |
| `0x00010007` | EditMessage | `EditMessageRequest` → `EditMessageResponse` |

lark trusts the `Pier-*` headers that pier sets, so only pier and lark may publish on `im.rpc.>`. Enforce that with NATS accounts or permissions. lark answers only apps in `apps`.

The whole service, `lark.chat.v1.ChatService`, is also served over gRPC on `grpc.addr` and as HTTP/JSON on `http.addr`, with `Authorization: Bearer <access token>`:

| HTTP | Method |
| --- | --- |
| `POST /v1/conversations/{id}/messages`, `POST /v1/messages` | SendMessage, to a conversation or to `peer_id` |
| `GET /v1/conversations/{id}/messages?from=&limit=&backward=` | PullMessages |
| `POST /v1/conversations/{id}:markRead`, `:typing` | MarkRead, Typing |
| `POST /v1/sync` | Sync |
| `POST /v1/conversations/{id}/messages/{seq}:recall`, `:edit` | RecallMessage, EditMessage |
| `POST /v1/conversations:direct`, `POST /v1/conversations:group` | CreateDirectConversation, CreateGroup |
| `GET /v1/conversations`, `GET /v1/conversations/{id}` | ListConversations, GetConversation |
| `POST /v1/conversations/{id}:update`, `:disband`, `:hide`, `:setMuted`, `:leave`, `:transferOwnership` | Group and membership changes |
| `GET`, `POST /v1/conversations/{id}/members` | ListMembers, AddMembers |
| `POST /v1/conversations/{id}/members/{user}:remove`, `:setRole` | RemoveMember, SetMemberRole |
| `POST /v1/conversations/{id}/uploads`, `GET /v1/conversations/{id}/downloads?key=` | CreateUpload, GetDownloadURL |

Regenerate the Go code with `make generate`, which runs [buf](https://buf.build).

## Errors

Over pier, an error's code reaches the client as the response's `code` and its message as `message`. Over HTTP, errors are `application/problem+json` of type `https://lark.luminyra.dev/problems/<code in kebab case>`, with the code in `details[].reason`. Over gRPC they carry the code in an `ErrorInfo` of domain `lark.luminyra.dev`.

| Code | HTTP | Meaning |
| --- | --- | --- |
| `LARK_INVALID_ARGUMENT` | 400 | The request is invalid |
| `LARK_TOO_LARGE` | 400 | The message is too large |
| `LARK_CONTENT_REJECTED` | 400 | The word filter refused the text (`filter.mode: reject`) |
| `LARK_INVALID_CURSOR` | 400 | The sync cursor is not lark's |
| `LARK_UPLOAD_REFUSED` | 400 | The file's size or type is not allowed |
| `LARK_BAD_PAYLOAD` | (pier only) | The payload is not the command's message |
| `LARK_UNKNOWN_COMMAND` | (pier only) | lark has no such command |
| `LARK_NOT_MEMBER` | 403 | The caller is not a member |
| `LARK_FORBIDDEN` | 403 | The caller's role does not allow it, or the message is someone else's |
| `LARK_UNKNOWN_APP` | 403 | The token is for an app lark does not serve |
| `LARK_CONVERSATION_NOT_FOUND`, `LARK_MESSAGE_NOT_FOUND` | 404 | No such conversation or message |
| `LARK_NOT_A_GROUP` | 400 | Only groups can do that |
| `LARK_NOT_RECALLABLE`, `LARK_NOT_EDITABLE` | 400 | The message cannot be recalled or edited |
| `LARK_RECALL_EXPIRED`, `LARK_EDIT_EXPIRED` | 400 | The window has passed |
| `LARK_GROUP_FULL` | 400 | The group is at `groups.max_members` |
| `LARK_CURSOR_EXPIRED` | 400 | The cursor is older than `sync.retention`: list conversations again |
| `LARK_UPLOADS_UNAVAILABLE` | 400 | No `storage` is configured |
| `LARK_RATE_LIMITED` | 429 | Over `limits.send_rate` |

## Configuration

lark reads a YAML file named by `-config` or `LARK_CONFIG`, then `LARK_` environment variables. Each variable can also be read from the file that `<NAME>_FILE` names. With `LARK_CONSUL_KEY` set, the file comes from that Consul key instead, at `LARK_CONSUL_ADDR` with `LARK_CONSUL_TOKEN`. `lark -h` lists every variable. The configuration applies at start, except the word lists. [deploy/lark.yaml](deploy/lark.yaml) is a complete example.

| Setting | Default | Meaning |
| --- | --- | --- |
| `apps[]` | | `id`, `secret_key` (reads push tokens), `webhook_secrets`, and `push.{apns, apns_sandbox, fcm, wns}` |
| `auth.issuer`, `auth.jwks_url` | required | ward's issuer and key set |
| `ward.url` | required | ward's base URL, for push tokens |
| `ward.targets_ttl` | `5m` | How long push tokens are cached |
| `database.url`, `database.password` | required | PostgreSQL. lark migrates its schema at start |
| `nats.url` | `nats://127.0.0.1:4222` | pier's NATS, with JetStream |
| `nats.rpc_prefix`, `nats.subject`, `nats.queue` | `im.rpc`, `chat`, `lark` | Where pier's requests arrive |
| `nats.push_prefix`, `nats.routes_bucket` | `im.push`, `moor_routes` | As in pier |
| `http.addr`, `grpc.addr`, `internal.addr` | `:8080`, `:9090`, `:9100` | HTTP/JSON and webhooks, gRPC, and metrics and probes |
| `delivery.full_push_limit` | `200` | Largest group that gets messages in full |
| `delivery.interval`, `push.interval` | `50ms`, `250ms` | How often the relays look for committed events |
| `push.hide_previews`, `push.texts` | off | Notification wording |
| `push.ttl`, `push.max_attempts` | `24h`, `5` | How long services keep a notification, and how often lark tries |
| `groups.max_members` | `1000` | Group size |
| `groups.members_can_add`, `groups.read_receipts` | on, off | |
| `messages.max_text_bytes`, `messages.max_custom_bytes` | `16384`, `32768` | Message size |
| `messages.recall_window`, `messages.edit_window` | `2m`, `24h` | Zero is forever |
| `filter.mode`, `filter.words`, `filter.reload` | `off`, none, `1m` | `mask` or `reject`, and globs of [comb](https://github.com/luminyra/comb) word list files |
| `limits.send_rate`, `limits.send_window` | `20`, `10s` | Sends, edits and recalls per user, across replicas |
| `uploads.<kind>.max_size`, `.content_types` | per kind | 20 MiB for images and audio, 100 MiB for files, 200 MiB for videos |
| `storage` | none | A [silo](https://github.com/luminyra/silo) bucket. Without one, uploads are off |
| `sync.margin`, `sync.retention` | `1m`, `720h` | See [Syncing](#syncing) |
| `users.on_delete` | `remove` | Or `anonymize` |
| `ids.node` | `-1` | The snowflake node, 0 to 1023. `-1` leases a free one from the database |

## Operating lark

**Replicas.** Run several replicas behind any load balancer. They share the work in these ways:

- They answer pier's requests as one NATS queue group.
- A conversation's numbers come from its row, locked for the transaction, so concurrent sends to one conversation commit in number order on any replica. Each user's change log is numbered under a PostgreSQL advisory lock.
- Each replica leases its own snowflake node from `id_nodes`.
- The send rate is counted in a JetStream stream.
- Every replica runs both outbox relays, and they share the events by conversation without sending one twice.

**Database.** lark creates and migrates its tables at start. A send takes two connections, so size `database.max_open_conns` for twice the concurrent sends.

| Table | Holds |
| --- | --- |
| `conversations` | Each conversation with `max_seq`, `msg_count`, `member_count` and its last activity |
| `members` | Role, read position (`read_seq`, `read_count`), `join_seq`, muted and hidden |
| `messages` | Keyed by conversation and `seq`, with the snowflake `id`, `client_msg_id` (unique per sender) and the content as JSON |
| `user_changes` | Each user's numbered change log, kept for `sync.retention` |
| `users` | Display names from ward's webhooks |
| `ordo_seq`, `id_nodes` | The sequencers' high-water marks and the snowflake node leases |
| `lark_delivery*`, `lark_push*` | The two outboxes, kept for `delivery.retention` and `push.retention` once relayed |

**Probes.** `/livez` and `/readyz` on `internal.addr`. Readiness needs PostgreSQL and NATS.

**Metrics** (Prometheus on `/metrics`, or OTLP), along with the HTTP, gRPC, dove and database metrics of the libraries:

| Metric | Labels | Meaning |
| --- | --- | --- |
| `lark_messages_sent_total` | `kind`, `transport` | Messages sent, not counting retried sends |
| `lark_delivery_fanout` | `frame` | Users one delivery addressed |
| `lark_delivery_frames_total` | `frame`, `result` | Deliveries handed to the router |
| `lark_push_results_total` | `provider`, `status` | `sent`, `unregistered`, `retryable` or `failed` |
| `lark_push_skipped_total` | `reason` | `online`, `muted` or `no_targets` |
| `lark_sync_duration_seconds` | `transport`, `result` | Syncs |

**Shutdown.** On `SIGTERM` lark stops taking requests, answers those it has, lets the relays finish their batch and gives back its snowflake node lease.

## Limitations

- Frames reach devices within `delivery.interval` of the commit, not at once: the relays poll the outbox.
- moor's routes do not name an app. If several apps share a ward user pool, a user's frames reach their connections in every app of the pool.
- A push token that a device registers with ward is used after at most `ward.targets_ttl`: ward sends no webhook for new tokens.
- There is no message search, no history beyond PostgreSQL, and no end-to-end encryption.

## Development

lark needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself.

```sh
make check        # Formatting, module, vet and go fix checks; race tests with at least 90% coverage
make integration  # Integration and end-to-end tests against a disposable PostgreSQL
make run          # Run lark with deploy/lark.local.yaml, or CONFIG=<file>
make build        # bin/lark
make image        # The lark:dev image, built from the workspace root
make help         # Every target
```

The end-to-end tests run lark in process against PostgreSQL and an embedded NATS server with JetStream. They answer requests as pier forwards them and receive the frames that pier's nodes would get. They cover groups, recall and edit, sync, uploads, push notifications with fake APNs, FCM and WNS services, refusals, and ward's webhooks.

## License

[MIT](LICENSE)
