<img align="right" src="https://images.luminyra.dev/luminyra/github/lark/logo-v5.webp" alt="A perched songbird with two coral speech bubbles." width="96" height="96">

# lark

lark is the message service of an instant messaging platform. It keeps the conversations and messages of your apps' users. Each message gets its number in its conversation, and lark delivers it at once to every connected device of the members, through [pier](https://github.com/luminyra/pier). Devices that are offline or in the background get a push notification. Clients on Android, iOS, macOS, Windows and the web send over their pier connection or over gRPC and HTTP/JSON, and catch up after time offline with one incremental sync.

- **Direct conversations and groups.** A direct conversation is unique to a pair of users. A group has a name, a picture and an owner, and owners and admins add, remove, promote and mute. Every user ID is a [ward](https://github.com/luminyra/ward) user, and each ward app has conversations of its own.
- **Numbered messages.** Each conversation numbers its messages 1, 2, 3, … without gaps, in the transaction that stores them, so a device knows exactly what it misses from the highest number it has. Message IDs are [ordo](https://github.com/luminyra/ordo) snowflakes, unique across conversations.
- **Sent once.** A client names each message with its own ID. A send retried after a lost answer returns the first message and does not post it again. Groups are created once in the same way.
- **Text, pictures, files, voice, video and your own kinds.** Attachments are uploaded straight to an S3-compatible bucket with presigned URLs. A message refers to the attachment by key and never carries the bytes.
- **Mentions and replies.** A message names the users, or agents, it addresses by ID, or everyone in a group, and may answer an earlier message by its number. Clients and backends read both as fields and never parse `@name` out of the text. A mentioned member gets a push notification even with the conversation muted.
- **Streaming messages.** A sender, such as an agent, writes a text a piece at a time. The members' connected devices watch it grow, and finishing it posts one ordinary numbered message. Numbered pieces make retried appends land once, and an idle stream expires.
- **Agents as members.** Members are ward users, ward's machines or IDs your backend gives its agents. Agents send, read and are mentioned like users, but get no push notifications.
- **Conversation attributes.** The app's backend keeps small key/value metadata on a conversation, such as which agent answers in it. Clients read it and filter their list by it, and changes reach devices in order with the messages.
- **Recall and edit.** Senders take back a message within the app's `recallWindowSeconds` and correct a text within its `editWindowSeconds`. Group moderators recall anything. Both are numbered events, so every device sees them in order.
- **Reactions.** In an app with reactions on, members add emoji to a message and take them back. Each change is a numbered event, and reading a message gives its counts and which emoji are the caller's own.
- **Message search.** With `search.enabled`, users search the messages they may read by their words, in all their conversations or in one, by sender, kind and time. Chinese, Japanese and Korean need no dictionary. The index is in PostgreSQL and commits with each message.
- **Read positions and receipts.** Each member has a read position. Unread counts follow from it, and the other side of a direct conversation sees it move. A member marks a conversation unread again for themselves alone.
- **Incremental sync.** A device keeps an opaque cursor. One call returns what changed for its user since then: joins, removals, mutes, reads on other devices, and the conversations with new messages up to their newest number.
- **Delivered after commit.** Frames and notifications are written in the transaction of the change that needs them and sent right after it commits, in commit order for each conversation. A message that rolled back is never seen.
- **Push notifications.** lark sends APNs, FCM and WNS notifications to the tokens your users' devices register with ward. It skips devices that have the app open and members who muted the conversation. Notifications of one conversation replace each other, and the badge is the total unread count.
- **Word filter.** lark checks texts against the word list of their app. Matches are masked or the message is refused, and a change of the list holds at once.
- **Reports and a console's API.** With `reports` on in an app, members report messages of others to the people who operate lark. These work through the API of a [web console](#the-console): they look through groups, silence, remove and disband, and settle reports. They cannot read messages, except those that were reported. Every change is in an audit log.
- **A console for operators.** In [Deck](https://github.com/luminyra/deck), operators sign in at ward to deal with reports, look after groups, see how much goes on and change the settings of apps, with an audit log. It never shows a message that nobody reported.
- **Limits.** lark limits each user's send rate across replicas, and also the size of messages, groups and attachments. Only members send.
- **Replicas.** lark is stateless apart from PostgreSQL and NATS. Run as many replicas as you like.
- **Events for other backends.** With `events.enabled`, lark publishes what happens in conversations to NATS JetStream, committed with the change, at least once and in order per conversation, so that a backend such as a bot or an agent platform hears of new messages without connecting to pier. The event types are in the dependency-free module [`github.com/luminyra/lark/event`](event).
- **A Go SDK.** Backends call lark through [`github.com/luminyra/lark/sdk/go`](sdk/go), as a user with their access token or as any user or agent with a signed identity, and receive its events with the same package. The contract alone is the module [`github.com/luminyra/lark/api`](api).
- **Settings while it runs.** [Which apps lark serves](#apps), their rules, keys, push services and word lists are in the database, where operators change them without a restart.
- **Apps kept apart.** Every frame is addressed by app and user, as pier keys connections, so apps that share ward's pool of users never see each other's messages.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/lark/cover-v4.webp" alt="A singing skylark sends speech bubbles along a curved line like musical notes." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin)

Use these clients for conversations, messages and incremental sync. Keep application secrets on the backend with the [Go SDK](sdk/go).

## Contents

- [Status](#status) · [Quick start](#quick-start) · [How it works](#how-it-works) · [Conversations](#conversations) · [Messages](#messages) · [Searching](#searching) · [Unread counts](#unread-counts) · [Syncing](#syncing) · [Reporting messages](#reporting-messages)
- [Delivery](#delivery) · [Push notifications](#push-notifications) · [Hearing from ward](#hearing-from-ward) · [Telling other backends](#telling-other-backends) · [API](#api) · [The console](#the-console) · [Apps](#apps) · [Errors](#errors) · [Configuration](#configuration) · [Operating lark](#operating-lark) · [Limitations](#limitations) · [Development](#development)

## Status

Released as v0.x. The configuration, the API and the error codes may still change before 1.0.

```sh
go install github.com/luminyra/lark/cmd/lark@latest
```

## Quick start

lark needs PostgreSQL, the NATS cluster that pier uses with JetStream on, and a ward to sign users in. `make dev` runs lark, PostgreSQL and NATS with Compose. The first time, it writes `deploy/lark.local.toml` from [deploy/lark.toml](deploy/lark.toml). Name the ward app of the [console](#the-console) in it first:

```sh
make dev                        # Writes deploy/lark.local.toml and stops
$EDITOR deploy/lark.local.toml  # console.app and ward's address
make dev                        # lark on :8080 (HTTP), :9090 (gRPC) and :9100 (metrics, probes)
```

Which apps lark serves is not in that file but in its database. Give yourself the role `lark.settings` in the console's app at ward, and add yours in the [console](#the-console), or with a token of it:

```sh
operator=…  # your access token of the console's app
curl -s -H "Authorization: Bearer $operator" -d '{"appId":"…"}' localhost:8080/v1/admin/apps
# To send push notifications, lark needs one of the app's secret keys at ward too.
curl -s -H "Authorization: Bearer $operator" -d '{"key":"sk_…"}' localhost:8080/v1/admin/apps/…:setWardKey
```

Then point pier's service 1 at lark:

```toml
# pier.toml
[[services]]
id = 1
name = "chat"
subject = "chat"
timeout = "5s"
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

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/lark/demo-v4.webp"><img src="https://images.luminyra.dev/luminyra/github/lark/demo-v4.webp" alt="After commit, pier delivers a frame to the open app. A registered offline device can receive a notification through beam." width="760"></a></p>

```
 clients ── pier ── NATS im.rpc.chat ──┐            ┌── NATS im.push.<node> ── pier ── clients
 clients ── HTTP/gRPC ─────────────────┤            │
                                       ▼            │
                                     lark ── PostgreSQL ── outbox relays ──┘
                                       │                         └── beam ── APNs / FCM / WNS
 ward ── events ── NATS ───────────────┘   ward ── push tokens ──┘
```

1. A request comes in over pier, as a [dove](https://github.com/luminyra/dove) request on `im.rpc.chat` in queue group `lark` with the caller in signed `Identity-*` headers, or over HTTP or gRPC with a ward access token that ward's [SDK](https://github.com/luminyra/ward/tree/main/sdk) checks against ward's keys, or the `Identity-*` headers of a gateway such as [quay](https://github.com/luminyra/quay). See [Callers](#callers).
2. lark writes the change in one PostgreSQL transaction: the message with the conversation's next number, taken from its row, the conversation's counters, the changes to the members' logs, and the events to deliver, in an outbox table. Each change is a [writ](https://github.com/luminyra/writ) command, traced, logged and validated by one shared chain of layers; the frames for devices and the events other backends hear of are raised in the command, and one [`writsql.CommitTo`](https://github.com/luminyra/writ/tree/main/writsql) layer stages them in their two outboxes in the same transaction.
3. Right after the commit, the replica wakes its delivery relay, which forwards the staged events in commit order. For a message, it looks up the members' connections once with a [moor](https://github.com/luminyra/moor) locator, delivers the frame over those routes to the pier nodes that hold them, and stages a push notification for the members it did not find in the foreground in a second outbox. The push relay sends notifications with [beam](https://github.com/luminyra/beam).
4. Devices that missed a frame, or were offline, sync and pull the messages they lack.

## Conversations

| | Direct | Group |
| --- | --- | --- |
| Created by | `CreateDirectConversation`, or the first `SendMessage` with `peer_id` | `CreateGroup`, with a name, members and an optional picture, by a user or by the app's backend; see [Creating a group once](#creating-a-group-once) |
| Members | Exactly the two users. Each may hide it, and a new message shows it again | The owner, admins and members, up to the app's `maxGroupMembers` |
| Who changes it | Nobody | The owner and admins rename it, change the picture and add or remove members. Members add others if the app's `groupAdditions` lets them. Only the owner promotes, transfers ownership and disbands |

Every change to a group, such as a join, a removal, a rename or a new owner, is posted to it as a numbered system message, so the members' devices see it in order with the messages. A member reads nothing from before they joined. Each member mutes, hides or leaves a conversation for themselves, and an owner who leaves hands the group to the longest-standing admin, or else the longest-standing member.

### How many groups a user makes

The rule `group_rates` of an [app](#apps) bounds what one user does in ten minutes, across replicas: `created` groups, 10 by default, and `added` people, 200, in making groups and with `AddMembers`. Beyond that both fail with `LARK_RATE_LIMITED`. What is refused for another reason counts for nothing, and zero is no limit. One request names at most 100,000 users. The app's backends, with an admin key, have none.

### Creating a group once

A client that loses the answer of `CreateGroup` cannot tell whether the group was made. With `client_group_id`, an ID of its own such as a UUID, up to 64 characters without spaces, it just calls again:

- The ID names one group per caller and app. The first call makes the group, and the others return it, also when they run at the same time on several replicas: they take turns on the ID, in the transaction that makes the group.
- A retry gets the group as it is now, whatever name, picture and members it asks for; it changes nothing, and the two are not compared. The request must still be valid.
- A caller who has left the group, or was removed, gets `LARK_NOT_MEMBER`. Once the group is disbanded, the ID answers `LARK_GROUP_DISBANDED`: a late retry never brings a group back.
- lark remembers the ID for as long as the group exists, and then for `groups.client_id_retention`, 30 days by default. After that, and once ward deleted the user who made the group, the same ID makes a new one.

Without the ID, each call makes a group, as before.

`AdminService.CreateGroup` makes a group for `owner_id`, in their name, with its members and its [attributes](#attributes) in the same transaction, so no crash between two calls leaves a group without its attributes, and nobody sees it without them. Users cannot give attributes, which are the backend's word on a conversation, so only the admin key can. It also adds members in an app that leaves that to its backend. Its `client_group_id`, such as the ID of the ticket or project that the group is for, works as above and is shared by all the app's backends, whichever owner they name, and apart from the users' own IDs. It returns the group to the backend whoever is in it, with `duplicate` when it was there.

### Who may talk

The [rules of each app](#apps) say so:

| Rule | Effect |
| --- | --- |
| `restrictedDirectAccess`, off by default | Whether two users may message each other directly. Off lets every pair talk unless the app's backend denies it; on lets a pair talk only once the backend allows it. Decisions are per app and per pair, whichever user is named first |
| `directReadReceipts`, on by default | Off keeps the reader's read position and their devices in step, but sends the other user no `ReadReceipt` |
| `groupAdditions`, `MEMBERS` by default | `ADMINS` lets only a group's owner and admins add members. `BACKEND` leaves it to the app's backend: a user's `CreateGroup` takes no members but the owner, and `AddMembers` answers `LARK_FORBIDDEN` |

The backend decides with [AdminService](#adminservice). `SetDirectAccess` stores a pair's decision with a revision that the backend counts up: a lower revision changes nothing and answers the decision in force with `applied` false, the same revision and decision is a replay, and the same revision with the other decision fails with `LARK_ACCESS_CONFLICT`. A denied pair keeps its conversation and its history, but sending, editing, typing, uploading and creating the conversation fail with `LARK_CONTACT_DENIED`, and their reads send no receipt. A send and a decision on the same pair take turns on a lock of the pair, so whichever commits first decides. A retry of a message sent before the denial, by its `client_msg_id`, still answers the message.

### Silence

The owner and admins of a group silence a member until a time with `SetMemberSilence`, or let them speak again with `clear`; the owner silences admins as well, and nobody silences the owner or themselves. Until then the member cannot send, edit, type or upload, and gets `LARK_MEMBER_SILENCED`; they still read, mark read, recall their own messages and leave. The time is the server's, so a silence ends by itself. The member, the owner and the admins hear of it as a `SILENCED` change; other members see no `silence_until` in `ListMembers`. Leaving ends a silence, and so does becoming the owner.

`SetGroupSilence`, by the owner, leaves speaking to the owner and admins, unless silenced themselves, and posts a `SILENCE_CHANGED` system message; members get `LARK_GROUP_SILENCED`. The group's `silence_all` tells clients.

### Clearing, pinning and summaries

These are each member's own view of a conversation; the others see no difference.

- `ClearHistory` hides the messages up to `through_seq`, which may not pass `max_seq`, so a retry never clears what arrived meanwhile. What a member cleared only grows, and clearing reads the conversation up to it without a receipt. A member reads from `max(join_seq, cleared_through + 1)`: `PullMessages`, replies, downloads, summaries, mention counts and the frames and push notifications sent after it all stop there, and an `EDIT` event of a message before it comes without its text. The owner and admins still recall what they cleared. Downloaded files and presigned URLs not yet expired are not taken back. Leaving starts over at the next join.
- `SetPinned` pins a conversation to the top of the member's list at the database's time, or unpins it; pinning again keeps the first time. `ListConversations` with `order` `PINNED_FIRST` lists the pinned first, the most recently pinned first, then the rest by update. Its page tokens start with `p1.`, and neither order takes the other's tokens. A hidden conversation stays out of the list, pinned or not, until a new message shows it again.
- `MarkUnread` marks a conversation unread, as a reminder to come back to it; see [Unread counts](#unread-counts).
- `include_summary`, on `ListConversations` or `GetConversation`, adds each conversation's `summary`: a preview of the newest message the member may read that nobody recalled, as edited, with a caption, file name or custom fallback text in place of attachments and custom data; and the number of unread messages of others that mention the member, by ID or all at once, each counted once, with the first one's `seq`. A page's summaries take two queries, however long the page.

### Attributes

A conversation has attributes: string keys and values that the app's backend keeps on it, such as `agent=helper` or `topic=billing`. Only the backend gives them, when it makes a group with `AdminService.CreateGroup`, and changes them, with [AdminService](#adminservice), so users cannot point a conversation at another agent. Every member reads them on `Conversation.attributes`, from `GetConversation`, `ListConversations` and `CreateGroup`, and `ListConversations` with `attribute_key` and `attribute_value` lists only the conversations with that attribute.

- `SetConversationAttributes` adds or replaces the keys in `set` and removes those in `remove`, and returns every attribute afterwards. Keys are 1 to `attributes.max_key_bytes` of ASCII letters, digits, `_`, `-`, `.` and `:`. Values are 1 to `attributes.max_value_bytes` of UTF-8 without control characters. A conversation has at most `attributes.max_count`. A key both set and removed is refused, and so is a change past the limits, whole.
- A call that changes something posts an `ATTRIBUTES_CHANGED` system message whose `attributes` are all of them after the change, and answers its `seq`. A device replaces its copy with them, in order with the messages, pulled or pushed. The message counts as unread for nobody, notifies nobody and shows no hidden conversation again. A call that changes nothing posts nothing and answers `seq` 0, so a retry is harmless.
- `GetConversationAttributes` reads them back, such as after a call that timed out. Other backends hear `conversation.attributes_changed`.

Attributes are for routing and display, not secrets: every member reads them.

## Messages

`SendMessage` takes a `client_msg_id`, which is unique per sender and conversation, a kind and its content:

| Kind | Content |
| --- | --- |
| `TEXT` | Text, up to `messages.max_text_bytes`. The word filter checks it |
| `IMAGE`, `FILE`, `AUDIO`, `VIDEO` | An attachment: its key from `CreateUpload`, its type, size, name, dimensions or duration, and a thumbnail key |
| `CUSTOM` | Your own type name and bytes, up to `messages.max_custom_bytes` |

Attachments are uploaded in three steps. `CreateUpload` checks the size and type against `uploads.<kind>`, then returns a key under the conversation and a presigned `PUT` URL. The client uploads the file and sends a message that names the key, which fails with `LARK_INVALID_ARGUMENT` before the file is there. A message may only name keys of its own conversation. `GetDownloadURL` presigns a download for members.

The address of an upload works until `uploads.upload_ttl` is over, but only for a pending copy under `pending uploads/` in the bucket. The first message, or group, that names the key has lark copy the file to the key itself, before its transaction, and what the uploader sends to the address after that changes nothing: the members and the operators of a report see the same file. Files that nothing names are deleted after 7 days. For this lark reaches the bucket itself, at `storage.endpoint`, with credentials that may read, write, delete and list; while it cannot, messages with attachments fail and all others are sent.

`uploads.daily_count` and `uploads.daily_bytes`, or the app's own [`limits`](#apps), bound what one user announces a day, in UTC, across replicas, whether or not they upload it or send it. Beyond that `CreateUpload` fails with `LARK_UPLOAD_LIMIT`.

The content type is a media type without parameters, such as `audio/webm` for what a browser records as `audio/webm;codecs=opus`. Types whose files can run script in a browser are refused whatever `uploads.<kind>.content_types` says: HTML, SVG and all other XML, JavaScript, `multipart/*` and `message/*`. A download opens in the browser only as the image, audio or video type that its message names, except those types. Any other file, previews and group pictures come as `application/octet-stream` to be saved, which an `<img>` still shows, and so do files that were uploaded before.

### Mentions and replies

Any message that a member sends, text, attachment or custom, may carry:

| Field | Meaning |
| --- | --- |
| `mentions` | The IDs of the users, or agents, that it addresses. They have the form of user IDs, up to 128 bytes without spaces, and lark keeps the first of repeated IDs, in order, up to `messages.max_mentions`. lark does not check that they are members or ward users, so a client can mention an agent that is not in the conversation, unless the app's `strictMentions` is on: then every ID must be a member's, or the send or edit fails with `LARK_INVALID_ARGUMENT` |
| `mention_all` | Everyone in a group. Only the owner and admins may set it, or every member with the app's `membersCanMentionAll`. A direct conversation refuses it with `LARK_NOT_A_GROUP` |
| `reply_to_seq` | The number of an earlier message of the conversation that this one answers. It must be a text, attachment or custom message that the sender can read, from after they joined, and that is not recalled. lark refuses anything else with `LARK_INVALID_ARGUMENT`, or `LARK_MESSAGE_NOT_FOUND` for a number the sender cannot see |

The text is the client's own: lark stores it as written, such as `@Ada are you in?`, and `mentions` says who is meant, so that clients render the names as they like. lark keeps no offsets into the text. Clients count characters differently, and the word filter may rewrite a text. A client that highlights a mention looks for the name in the text, or shows the mentioned users apart.

`EditMessage` replaces the text and the mentions together: its `mentions` and `mention_all` become the message's, so an edit without them leaves it mentioning no one. The `EDIT` event carries the new mentions. A reply keeps its `reply_to_seq` through edits, and still points to its message after a recall, which clients show as recalled. A recall erases the mentions with the rest of the content.

A message stores its mentions in its JSON content and its `reply_to_seq` in a column of its own. Messages and events carry both. Push notifications use the mentions. See [Push notifications](#push-notifications) and [Telling other backends](#telling-other-backends).

### Streaming

A stream is a text that its sender writes a piece at a time, such as an agent's answer as a model generates it. The members' connected devices watch it grow. It takes no `seq`, counts as unread for nobody and syncs nowhere until its sender finishes it, which posts its text as an ordinary `TEXT` message:

1. `StartStream` takes a `client_msg_id`, and the `mentions`, `mention_all` and `reply_to_seq` of the final message, and returns the stream with its `stream_id`. Starting again with the same `client_msg_id` returns the same stream and `duplicate`, with the pieces it has, so a sender that crashed resumes it. Starting is a send: the caller must be a member who may speak, in a pair that may talk, within `limits.send_rate`, and the mentions and reply are checked as `SendMessage` checks them. A sender has at most `streams.max_active` active streams in a conversation, or gets `LARK_TOO_MANY_STREAMS`.
2. `AppendStream` adds `text` as piece `index`, numbered 0, 1, 2, …. An index below the stream's `next_index` is a retry, which changes nothing and answers `duplicate`; one above it fails with `LARK_STREAM_OUT_OF_ORDER`. So a text holds each piece once, in order, however appends are retried. The whole text stays within `messages.max_text_bytes`. Appends count against `streams.append_rate` and renew the stream for `streams.idle_timeout`.
3. `FinishStream` takes `next_index`, the number of pieces the sender appended, so a stream that lacks one fails with `LARK_STREAM_OUT_OF_ORDER` instead of posting a text with a hole. It posts the message, with the `client_msg_id` and the stream's `stream_id`, checking it as `SendMessage` does, since silence, the pair's access and the members may have changed. Finishing again returns the message and `duplicate`.
4. `AbortStream` ends it without a message. A stream that nobody appends to for `streams.idle_timeout` expires: whoever touches it next, or the sweep every `streams.sweep`, ends it and tells the devices.

The word filter checks the whole text after each append. With `mask`, devices see the text masked: a piece, or, when masking rewrote what they had, the whole text with `replace`. With `reject`, the append that brings a refused word ends the stream as `REJECTED` and fails with `LARK_CONTENT_REJECTED`. The stored text is the sender's, and every read shows it as members see it.

Devices get each change as a frame, in commit order with the conversation's messages; see [Delivery](#delivery). A `StreamNotice` carries the stream, without its text, when it starts and when it ends: `FINISHED` with the message's `seq`, after the `MessagePush` of that message, or `ABORTED`, `EXPIRED` or `REJECTED`. A `StreamDelta` carries a piece, its `index`, and `expire_time`. A device that comes in mid-stream, or sees an index skip, reads the text so far with `ListStreams`, the conversation's active streams, or `GetStream`, which also reads a stream that ended, for `streams.retention`. A device shows the finished message, which names the stream in `stream_id`, in place of the stream. A stream whose sender leaves the conversation expires; a deleted user's streams are deleted with `users.on_delete: anonymize`.

`SYSTEM`, `RECALL`, `EDIT` and, with [reactions](#reactions), `REACTION` are lark's own kinds, and clients never send them. A new recall erases the message’s content and the text of every earlier edit. Downloads require a key referenced by an unrecalled message at or after the member’s join sequence or by the current group picture. Previously issued URLs remain valid until expiry. A recall also removes the attachment reference and posts a `RECALL` event that names it. An edit replaces a text and posts an `EDIT` event. Both events are numbered like messages, so a device that pulls a range sees what happened to it.

### Reactions

In an app whose [rules](#apps) have `reactions` on, `AddReaction` puts an emoji of the caller's on a message, and `RemoveReaction` takes it back. A member may have up to `maxPerUser` emoji on one message, each once, and a message up to `maxEmojis` different ones; past either, adding fails with `LARK_TOO_MANY_REACTIONS`. With reactions off, the methods fail with `LARK_REACTIONS_UNAVAILABLE`.

**What members may react to.** Text, attachment and custom messages that the member can read and that nobody recalled. Others, such as System messages, fail with `LARK_NOT_REACTABLE`. Adding needs the right to speak, as sending does; a silenced member may still take a reaction back. Both count against `limits.send_rate`.

**Which emoji.** One emoji of Unicode 17.0, skin tones, flags, keycaps and joined sequences included, by the grammar of [UTS #51](https://www.unicode.org/reports/tr51/). lark adds missing variation selectors, so `❤` and `❤️` are one reaction, stored and returned as `❤️`. Anything else fails with `LARK_INVALID_ARGUMENT`.

**What devices get.** A change posts a `REACTION` event, numbered like an edit, with the member in `sender_id`, the message in `target_seq` and, in `reaction`, the emoji, whether it was `removed`, and `count`, how many members have it on the message afterwards. Devices get it as a frame and through [Sync](#syncing) and `PullMessages`, as they get edits. A device shows it on the message, not as an entry of its own: it sets the emoji's count to `count`, and its own mark when `sender_id` is its user. Since `count` is the total and not a difference, applying an event twice does no harm. Adding an emoji that is there, or removing one that is not, succeeds without an event, so a retry is safe. An event is not unread, sends no push notification and does not bring back a hidden conversation.

**Reading.** `PullMessages` and `SearchMessages` return each message with its `reactions` as they are at that moment: the emoji, the `count` and `mine`, whether the caller is among them, in the order of each emoji's oldest reaction. The answers of `AddReaction` and `RemoveReaction` have them too. `ListReactions` pages through who reacted, the oldest first, with `emoji` for one emoji alone.

A recall deletes the message's reactions and the content of its `REACTION` events, which then come without `reaction`. So do the events of a message that the reading member joined after or cleared. Reactions stay when a member leaves the conversation, and `users.on_delete: anonymize` keeps them in the counts without the user's ID.

## Searching

With `search.enabled`, `SearchMessages` finds messages by their words among those the caller may read, in all their conversations or, with `conversation_id`, in one:

| Field | Meaning |
| --- | --- |
| `query` | Up to 200 characters. A message matches when its text, caption, file name and custom fallback text together have every word, in any order |
| `sender_id`, `kinds`, `start_time`, `end_time` | Only messages of this sender, of these kinds, sent at or after `start_time` and before `end_time` |
| `page_size`, `page_token` | Up to 50 hits, 20 by default. The newest come first; a page token stays right while messages arrive. Pass the same request with each token |

Each hit is the message as `PullMessages` returns it, with `highlights`: the field, and where in it a word starts and ends, in UTF-16 code units, as JavaScript, Dart, Java and Swift's `NSString` count them. Ranges are in order and do not overlap.

**Words.** Letters and digits outside the CJK scripts make words, compared whole: without case, accents or full-width forms, and with common English plurals reduced, so `query` finds “Queries” but `deploy` does not find “deployment”. A run of Chinese, Japanese or Korean characters matches wherever it is written that way, from one character up, so `数据库` finds “讨论数据库迁移” but not “数据的库存”. Everything else, emoji and punctuation included, separates words, and a query of nothing else is refused.

**Who finds what.** A search finds what `PullMessages` gives the same member at that moment: messages of conversations they are in now, hidden ones included, after they joined and after what they cleared, and only in the caller's app. An edited message is found by its new words, as the message it changed; a recalled one is not found, and its words leave the index with the recall. Messages of an anonymized sender are found with an empty `sender_id`, and not by the sender. System messages and events are not searched, nor are a custom message's `data` or attachments' keys and contents. Naming a conversation the caller is not in fails with `LARK_NOT_MEMBER`.

**The index.** lark splits texts with the tokenizer of [lore](https://github.com/luminyra/lore) and keeps the terms with the message, in a `tsvector` column under a GIN index. It does not use lore's own store: that copies texts to tables of its own and filters by labels, which cannot say from which message on each member may read. In `messages`, the terms change in the transaction that changes the message, and one statement matches them and checks the caller's row in `members`. Messages from before search was turned on, or written by a replica that has it off, are indexed in the background, the newest first, `search.batch_size` at a time, and are found once they are. With search off nothing is indexed and searches fail with `LARK_SEARCH_UNAVAILABLE`.

A search that takes longer than `search.timeout` is stopped and fails with `LARK_SEARCH_TOO_BROAD`; `limits.search_rate` bounds searches per user. Both transports carry the query in the request body, and lark logs none.

## Unread counts

A member's unread count is the number of messages that count, posted after their read position:

- Text, attachment and custom messages count. System messages and recall, edit and reaction events do not, and a recalled message still counts until it is read.
- Sending a message reads the conversation up to it for the sender, so their own messages are never unread.
- `MarkRead` moves the read position forward to a number, or to the newest message, and never back. A read on one device reaches the user's other devices as a `READ` change and, in a direct conversation, reaches the other side as a `ReadReceipt`. In groups up to `delivery.full_push_limit` members, the other members get it too, if the app's `groupReadReceipts` is on.

**Marked unread.** `MarkUnread` marks a conversation unread for the member who asks, whatever they have read, and `Membership.marked_unread` shows it on all their devices, which hear of it as a `MARKED_UNREAD` change:

- It does not move the read position or `unread_count`, which stays the number of messages, and sends no receipt, so nobody else knows. Lists keep their order, and hidden and muted conversations stay so. Marking again changes nothing.
- The mark ends with the member's next `MarkRead` of the conversation, also when the read position is already there, or with their next message in it, a finished stream included. Either reaches the other devices as a `READ` change, which ends the mark on a device; the peer gets a receipt only if the position moved. The messages of others, `ClearHistory` and a retried send leave the mark. Leaving the conversation drops it.
- In the badge, a marked conversation without unread messages counts as one, and one with unread messages counts those alone. A muted one adds nothing. As with muting, the badge changes with the next notification.

lark counts in O(1): each conversation keeps the running number of counting messages, `msg_count`. Each member keeps that number as it was at their read position, and the count is the difference.

## Syncing

A device syncs when it connects, when it gets a `ChangeNotice` or `ConversationNotice`, and when it sees a gap in the message numbers:

1. A new device calls `Sync` with an empty cursor, which returns a cursor of the present, then lists its conversations with `ListConversations`.
2. From then on, `Sync(cursor)` returns:
   - The changes to its user since the cursor, from the user's change log: joined, left, removed, role changed, muted, read, hidden, silenced, cleared, pinned and marked unread, each with the conversation.
   - The conversations with activity since the cursor, each with its newest number, `max_seq`, and the user's read position.
   - A new cursor, and `has_more` when it should call again.
3. For each conversation whose `max_seq` passes what the device has, it pulls the missing range with `PullMessages`. Go on while `has_more` is set: a page ends after about 60,000 bytes, which is what fits through a WebSocket of pier, and may hold fewer messages than asked for, down to one. The other lists do the same.

The cursor holds the position in the change log and a database timestamp. Activity is read from a little before that time, `sync.margin`, so a transaction that committed late with an earlier timestamp is still seen. A device may see a conversation twice, but never misses one. Cursors older than `sync.retention` fail with `LARK_CURSOR_EXPIRED`, and the device then lists its conversations again.

## Reporting messages

In an app with `reports = true`, `ReportMessages` reports messages to the operators of lark, over pier, HTTP and gRPC. It is off by default, and then fails with `LARK_REPORTS_UNAVAILABLE`.

| Field | Meaning |
| --- | --- |
| `conversation_id`, `seqs` | 1 to 20 messages of one conversation, direct or group, that the caller can read: after they joined and after what they cleared. Texts, attachments and custom messages that others sent and nobody recalled; anything else fails with `LARK_NOT_REPORTABLE` or `LARK_MESSAGE_NOT_FOUND` |
| `kind` | One of the app's `reportKinds`, such as `spam`. Clients word the kinds themselves |
| `note` | What the caller adds, up to 500 characters |

- **A copy.** The report keeps the messages as they are at that moment, in the transaction that makes it, so neither an edit, a recall nor the end of the group takes them from the operators. The copy and the note are deleted the app's `reportCopyRetentionSeconds`, 90 days by default, after the report was settled, and cannot be read from then on. The report itself stays, without them. An open report keeps its copy until it is settled. Attachments are not copied, only their keys, whose files [do not change](#messages): a file that leaves the bucket cannot be downloaded.
- **Once.** While a report is open, the same caller reporting the same messages gets it again, with `duplicate`, whatever the kind and note. `limits.report_rate` bounds the reports of each user.
- **Quiet.** The members hear nothing of a report, and neither does the reporter of what became of it. Other backends hear `report.created` and `report.settled`, without what anybody wrote; see [Telling other backends](#telling-other-backends).
- **Deleted users.** When ward deletes a user, their ID leaves every report, as its reporter, with their note, and as a sender. The copies of their messages in settled reports are deleted at once; those in open ones stay as evidence, without the ID, until the report is settled. With `users.on_delete: remove`, the messages that a deleted user left in conversations still carry their ID, and so does a new report of them.

## Delivery

Frames are delivered at most once, in commit order per conversation. The replica that commits a change wakes its delivery relay, so the frames leave right after the commit. Relays also poll every `delivery.interval`, which bounds the wait of an event that the committing replica's relay could not take, such as one whose lane another replica's relay held at the time. Each event is keyed by its conversation, so one conversation's frames never overtake each other. A device that misses a frame finds the gap by number and pulls.

| Frame | Command | Sent to |
| --- | --- | --- |
| `MessagePush` | `0x00018001` | Every member's connections, the full message, except the sending connection |
| `ConversationNotice` | `0x00018002` | Instead of `MessagePush` in groups larger than `delivery.full_push_limit`: the conversation and its new `max_seq`, for the device to pull |
| `ReadReceipt` | `0x00018003` | The other member of a direct conversation, and group members as [above](#unread-counts) |
| `TypingNotice` | `0x00018004` | The other members, in conversations up to `full_push_limit`. Not stored |
| `ChangeNotice` | `0x00018005` | The user's own devices, when their change log grows: sync |
| `StreamDelta` | `0x00018006` | A piece of a [stream](#streaming): the members' connections, the sender's other devices included, except the appending one. In conversations up to `full_push_limit` |
| `StreamNotice` | `0x00018007` | A stream started or ended, with its state: the same connections, in conversations of any size, whose devices read the text with `GetStream` when they show it |

Sending a 1,000-member group's every message in full would cost 1,000 frames each, most of them to devices that never open the group. Large groups therefore get a small notice per message and devices pull what they show, while small groups, where every member reads along, get the message at once.

The members are read when the event is relayed, not when it is staged, so a frame never reaches someone who has left. lark skips a member who joined after the message.

Frames are addressed to `<app>:<user>`, the key pier registers each connection under, so a user ID that several apps of ward's pool share reaches only the connections of the conversation's app.

## Push notifications

Each recipient's sessions get a notification unless they have a connection with the app in the foreground. Members that are machines, whose IDs start with one of `users.machine_prefixes`, get none, mentioned or not, and lark never asks ward for their tokens; see [Agents as members](#agents-as-members). The delivery relay decides it from the same lookup of routes that carried the frame, so each device gets the frame, the notification or, connected in the background, both. Muted members get none, unless the message mentions them by ID or with `mention_all`; the sender never does. An edit that adds a mention sends nothing, as edits never notify. A mentioned user who is not a member gets no notification: lark only notifies members.

- **Tokens** come from ward's push targets, read with the app's secret key and cached for `ward.targets_ttl`, a minute by default. ward's `session.ended` and `session.push_tokens_changed` events drop the user's cached tokens on every replica.
- **Content** is the sender's name and the text, with the group's name as the title in groups. An attachment is a word for its kind, followed by the name of a file, or the caption of another: `[File] report.pdf`. A message that mentions the recipient says so first. A sender whose name ward did not tell is left out, as their ID says nothing to people. The app's `hidePreviews` sends the words for a new message and nothing else.
- **Each user's settings.** `UpdateNotificationSettings` replaces the caller's own settings, which hold on all of their devices, and `GetNotificationSettings` reads them. Muting a conversation goes first, and these come on top:

  | Field | Without one | Does |
  | --- | --- | --- |
  | `level` | `ALL` | `MENTIONS` leaves direct conversations, groups whose other members are all [machines](#agents-as-members), and what mentions the user, by ID or with `mention_all`. Such a group counts as direct from its members of the moment, until a second person joins. `NONE` leaves nothing, mentions included |
  | `preview` | `FULL` | `SENDER` shows who wrote, and the group, but not what. `HIDDEN` shows only that there is a message |
  | `silent` | off | Notifications make no sound on Apple devices. On Android, the app's channel decides, and Windows plays its own |
  | `muteMachines` | off | No notifications of what [machines](#agents-as-members) send, unless it mentions the user |
  | `language` | empty | The language of lark's own words, as a BCP 47 tag. lark has Chinese, in simplified characters, English and Japanese. Empty, or another language, takes `push.texts` |
- **Collapsing.** Notifications of one conversation share a collapse key and a thread, so each replaces the last on the device, and the badge is the user's unread count over the conversations they did not mute, where one [marked unread](#unread-counts) without unread messages counts as one.
- **Failures.** A token that its service reports as unregistered is dropped and reported to ward, which deletes it. A retryable failure is staged again for that token, to be sent after a growing delay, or the delay the service asked for, up to `push.max_attempts` times. The push outbox holds it until then. Before a retry goes out, lark reads the recipient's membership and settings again: one who left or muted the conversation, or wants no such notification any more, gets nothing, and the others get it as their settings and badge are then.

Each app has its own APNs, APNs sandbox, FCM and WNS credentials, which [operators set](#push-services). A token of a provider the app does not configure gets nothing.

### Agents as members

A member is any ID of the user form, up to 128 bytes without spaces. People are ward users, whose IDs are UUIDs. An agent, a bot or another backend may be a member too, under either of two kinds of ID:

- **ward's machines.** ward gives a machine, such as an AI agent, the subject `machine_<UUID>`, so lark tells it from a user by its ID alone, without asking ward. Its access token, with the app in its audience, calls lark over gRPC and HTTP as a user's does, and over pier when pier accepts it.
- **Your backend's own IDs**, such as `agent:helper`, which ward does not know. The backend calls as them with the SDK's `As` and a gateway secret.

Both are added with `AdminService.AddMembers`, or by a member who may add, and send, stream, read, mark read and are mentioned like users, the app's `strictMentions` included. `users.machine_prefixes`, `["machine_"]` by default, names the prefixes of machines' IDs: add your backend's, such as `"agent:"`. Machines get frames on any connection they have but no push notifications, and lark asks ward for no push tokens for them. A machine ID that no prefix matches still gets no notification, since ward has no tokens for it, but costs a lookup of ward per message and counts as `no_targets`.

When ward deletes a machine, lark removes it from its conversations as it does a deleted user. A deleted user's own agents stay members until ward deletes them too, or the backend or an owner removes them; so do your backend's own IDs, of which ward tells nothing. Push notifications name a machine's messages by its display name at ward, and those of your backend's own IDs by nobody.

## Hearing from ward

ward publishes every change to an app's users and sessions to the JetStream stream `WARD_EVENTS`, on `ward.events.<app>.<type>`, when its `nats.url` is set. Point it at the NATS that lark and pier use. lark reads the events with ward's SDK through these consumers:

| Consumer | Subjects | Shared by | lark |
| --- | --- | --- | --- |
| `ward.events.group`, `lark` | `ward.events.*.user.>` | All replicas, durable | `user.created`, `user.updated`: keeps the user's display name, for notifications. `user.deleted`: removes the user from their conversations and from [reports](#reporting-messages), forgets their notification settings, and with `users.on_delete: anonymize` also clears their ID from their messages |
| `<group>-machines`, `lark-machines` | `ward.events.*.machine.>` | All replicas, durable | `machine.created`, `machine.updated` and `machine.deleted`: the same for ward's [machines](#agents-as-members) |
| `<group>-apps`, `lark-apps` | `ward.events.*.app.>` | All replicas, durable | `app.deleted`: deletes everything of the app |
| `<group>-sessions-v2`, `lark-sessions-v2` | `ward.events.*.session.>` | All replicas, durable | `session.ended`, `session.push_tokens_changed` invalidate cached targets on all replicas |
| `<group>-ended-<replica>`, `lark-ended-…` | `ward.events.>` | Each replica alone; made anew at each start, from `ward.token_ttl` back | `session.ended`, users and machines disabled or deleted, and apps deleted: refuses their [access tokens](#hearing-from-ward) until those expire |

New session durables use DeliverNew to skip retained events on first deployment. Existing durables resume acknowledged progress. User and machine events keep their history. If invalidation fails after user deletion, retries safely repeat deletion and anonymization. One replica handles each session event and broadcasts the app and user key through Core NATS. Allow publishing and subscribing on `memo.invalidate.<ward.events.subject_prefix>.lark.push_targets`. Webhooks use the same invalidation path. Token values stay local. Delivery is best effort, so `ward.targets_ttl` bounds reuse after message loss and reconnect clears local targets.

**Tokens of what ended.** An access token is good until it expires, also after ward ended its session or disabled its user. lark remembers what ward ended for `ward.token_ttl`, which has to be ward's `tokens.access_ttl`, and answers such a token with 401. By webhook, only the replica that it reaches remembers, until it restarts.

An event that fails is redelivered until it is handled, up to five minutes apart, for as long as the stream keeps it. ward creates the stream; until it exists, or when it is deleted, lark retries the consumers in the background and serves as usual. Set `ward.events.disabled` to read no events.

A ward that does not share lark's NATS can send webhooks instead. Add a webhook for the app in ward that points at lark's internal listener, `POST /hooks/ward` on `internal.addr` (`ward.webhook.path`), through whatever route your network gives ward to it, and put its secret in `ward.webhook.secrets`, or in `ward.webhook.app_secrets.<app>` for one app. lark verifies each with [hail](https://github.com/luminyra/hail) and handles every event type above. The secrets reload without a restart. Without any, the path answers 404. The public `http.addr` serves no webhook.

**When ward deletes an app**, lark asks ward whether the app is gone, and then deletes everything of it: first the app with its keys, push services, word list and settings, so that from then on nothing of it is served, and then its conversations, messages, reports and change logs. No event and no frame tells of them. The audit log has it as `app.delete` by `ward`. As with everything else, lark deletes no attachments that something named from the bucket: those of an app are under `<app>/`, for you to delete. By webhook, the event comes from a webhook of ward's own configuration alone, whose secret goes in `ward.webhook.secrets`; the app's own webhook at ward cannot hear of it. lark may also have missed the event, as when it was down for longer than ward's stream keeps it, 7 days, or hears of none: every hour, each replica asks ward which of the apps it still has, and one that is missing for 24 checks in a row, about a day, goes in the same way. The first miss is logged as a warning with the app, and a restart starts the count again. While ward does not answer, nothing counts, and when most apps are missing, or the console's own app, nothing is removed and the log has an error each time: ward may then be the wrong one, or run on old data.

**Deletions that lark missed**, as in an outage longer than ward keeps its events or because lark is newer than the deletion, `lark user delete` finds, also while lark runs:

```sh
lark user delete APP -config lark.toml                # says who would go, and what of them
lark user delete APP -yes -config lark.toml           # looks again, and deletes it for good
lark user delete APP ID... [-yes] -config lark.toml   # only these; the flags come after the IDs
```

It asks ward about every user and machine that lark has something of, with the app's [ward key](#apps), and does what the event would have done. It asks ward's HTTP side beside `auth.jwks_url`, when that ends with `/.well-known/jwks.json`, else at `auth.issuer`. The groups that somebody leaves are told so, by messages that need a node ID: where `ids.node` gives each replica its own, the command uses 1023, so give no replica that one. bell, till, coffer and mast share [the rules](https://github.com/luminyra/ward/tree/main/sdk#users-deleted-unheard): whoever ward gives no clear answer about is left alone, an ID that ward does not make is skipped, and **do not use `-yes` after ward was restored from a backup** before you compared the lines. It ends with 0 when all was listed or deleted, 1 when somebody was left unsettled, and 2 for a mistake in the arguments or the configuration.

## Telling other backends

With `events.enabled`, lark publishes an event to NATS JetStream for each of these:

| Type | When | Data |
| --- | --- | --- |
| `message.created` | A member sends text, an attachment or a custom message | `MessageData`: the conversation, `seq`, `messageId`, `senderId`, `kind`, `clientMsgId`, `createTime`, `mentions`, `mentionAll`, `replyToSeq` and, unless `events.include_content` is off, `content` |
| `message.edited`, `message.recalled` | A sender edits a text; a sender or moderator recalls a message | `MessageChangeData`: the conversation, the `seq` and `messageId` of the edit or recall itself, `actorId`, `targetSeq`, `time` and, for an edit, the new text in `content` and the new `mentions` and `mentionAll`, which replace the message's |
| `message.reaction_added`, `message.reaction_removed` | A member adds a [reaction](#reactions) or takes it back; a call that changes nothing tells nothing | `ReactionData`: the conversation, the `seq` and `messageId` of the reaction event itself, `actorId`, `targetSeq`, `count`, how many members have the emoji on the message now, `time` and, unless `events.include_content` is off, `emoji` |
| `members.added`, `members.removed`, `members.role_changed` | Users are added to a group; members leave or are removed (`reason` `left` or `removed`); members get another role, a new owner included | `MembersData`: the conversation, the `seq` and `messageId` of the System message, `actorId`, `userIds`, `reason`, `role`, `time` |
| `conversation.created`, `conversation.updated`, `conversation.disbanded` | A direct conversation or group is created; a group is renamed or gets another picture; a group is disbanded | `ConversationData`: the conversation, `actorId`, `name`, `avatarKey`, `memberIds` of a new conversation, `attributes` of a new group whose backend gave it some, `time`, and the `seq` and `messageId` of the System message where there is one |
| `conversation.attributes_changed` | The backend changes a conversation's [attributes](#attributes) | `ConversationData`: the conversation, `attributes`, all of them after the change, `time`, and the `seq` and `messageId` of the System message |
| `report.created`, `report.settled` | A member [reports messages](#reporting-messages); an operator settles the report | `ReportData`: the conversation, `reportId`, `kind`, `reporterId`, `userIds`, who sent the messages, `messageCount`, `time` and, once settled, `outcome` (`dismissed` or `upheld`), `recalledCount` and `silencedIds`. Never what the messages, the note or the operator's reason say |

What an [operator](#the-console) does comes as the same events, with an empty `actorId` and no `userId`.

Every data starts with `appId`, `conversationId` and `conversationType`, `direct` or `group`. Snowflakes and seqs travel as decimal strings, as in lark's HTTP API, so JavaScript reads them whole; the Go types read them as `int64`. Receipts, typing, mutes, hides and marks of unread are not told: they matter only to the user's own devices. A message that finished a [stream](#streaming) has `streamId`; a stream's pieces, start and end are not told, only its message. `mentions`, `mentionAll`, `replyToSeq` and `streamId` are left out when empty, and are sent even with `events.include_content` off, so a backend can route a message to the agent it mentions without reading what it says. `MessageData.Mentioned(id)` reports whether a message addresses an ID, directly or with everyone.

```json
{
  "type": "message.created",
  "timestamp": "2026-12-15T09:30:00Z",
  "data": {
    "appId": "app-1", "conversationId": "7340…", "conversationType": "group",
    "seq": "12", "messageId": "7351…", "senderId": "ada", "kind": "text", "clientMsgId": "c-1",
    "createTime": "2026-12-15T09:30:00Z",
    "content": {"text": "@Helper summarize this thread"},
    "mentions": ["agent:helper"], "replyToSeq": "9"
  }
}
```

| | |
| --- | --- |
| Subject | `<events.subject_prefix>.<app>.<type>`, such as `lark.events.<app>.message.created`. Subscribe to `lark.events.<app>.>` for one app's events, `lark.events.<app>.message.>` for its messages, or `lark.events.>` for every app |
| Stream | `events.stream`, `LARK_EVENTS`, which lark creates over `<prefix>.>` when it publishes and finds none, keeping events `events.max_age`, 7 days, and dropping a copy published again within two minutes. An existing stream is left as it is |
| Headers | `Lark-Event-Type`, the type; `Lark-App-Id`, the app; `Lark-Conversation-Id`, the conversation; `Dove-Id`, the event's ID; `Dove-Key`, `c:<conversation>`, or `r:<report>` for the events of a report, which are in order among themselves alone |
| Body | `type`, `timestamp` and `data` |

**Guarantees.** An event is staged in the `lark_events` outbox by writsql's outbox sink, in the transaction of the change it tells of, and the outbox's relay publishes it once that commits; a change that rolls back tells nothing. The replica that commits wakes its relay at once, and relays also poll every `events.interval`. Nothing is lost when NATS or lark is down: the relay publishes what waits when NATS is back. Each event arrives **at least once**: a relay that crashes between publishing and recording it publishes it again, with the same `Dove-Id`, which JetStream drops within its two-minute window. Consumers should drop repeats by that ID all the same. A conversation's events are staged while its row is locked and relayed in that order, so they reach the stream **in commit order per conversation**; `seq` numbers a conversation's messages, edits, recalls, reactions, member changes and renames without gaps, each of which has an event, so a receiver of every type that sees a seq skip knows it missed one, such as an event published before it subscribed, or older than the stream keeps. Events of different conversations have no order between them. A NATS outage holds up only events, never frames or push notifications, which have outboxes of their own.

**Consuming in Go.** `event.Handlers` gives each event to a function of its type, with dove reading the stream and `dove.Dedup` dropping repeats:

```go
import (
    "github.com/luminyra/dove"
    "github.com/luminyra/dove/nats"
    "github.com/luminyra/lark/event"
)

handlers := event.Handlers{
    AppID: appID, // drops, and logs, what is of another app
    Message: func(ctx context.Context, m event.Message[event.MessageData]) error {
        d := m.Data
        if !d.Mentioned("agent:helper") || d.Content == nil {
            return nil
        }
        return agents.Forward(ctx, d.AppID, d.ConversationID, d.Seq, d.ReplyToSeq, d.SenderID, d.Content.Text)
    },
    MessageChanged: func(ctx context.Context, m event.Message[event.MessageChangeData]) error {
        if m.Type == event.MessageRecalled {
            return agents.Withdraw(ctx, m.Data.ConversationID, m.Data.TargetSeq)
        }
        return nil
    },
}
src, err := nats.NewSubscription(nats.Config{JS: js, Stream: "LARK_EVENTS"},
    nats.Subscription{Topic: event.Subjects("", appID), Group: "agents"}) // lark.events.<app>.>
if err != nil {
    return err
}
seen, err := dove.NewMemoryDedup(100_000) // or outbox.DedupStore, in your own transaction
if err != nil {
    return err
}
consumer := dove.NewConsumer(src, func(ctx context.Context, m dove.Message) error {
    err := handlers.Handle(ctx, m.ID, m.Payload)
    if errors.Is(err, event.ErrMalformed) {
        return dove.Permanent(err) // a body that is not an event is dropped
    }
    return err // any other error is delivered again
}, dove.ConsumerConfig{Middleware: []dove.Middleware{dove.Dedup(seen, dove.DedupConfig{})}})
// Start it, or run it with srv.
```

An empty `AppID` takes the events of every app and says nothing about it: over a consumer that several apps share, always set it. With a wrong one every event is logged, acknowledged and dropped, and does not come again: compare it with the app's ID at ward.

The group's durable shares the events among the backend's replicas. With dove's default `Concurrency` of one, a replica handles them in stream order, so one conversation's events in commit order; with more, use a partitioned subscription, or put the events of a conversation back in order by `seq`. A durable effect, such as a row in your database, is effectively once when the dedup record commits with it, with `outbox.DedupStore` of [dove's outbox](https://github.com/luminyra/dove). `event.Decode` and `event.TypeOf` decode a body without `Handlers`; a consumer in another language reads the same JSON and the ID from the `Dove-Id` header.

**Permissions.** lark publishes on `<events.subject_prefix>.>` and, to create the stream, calls JetStream's API; create the stream yourself to withhold that. A consumer needs to create or bind its durable on the stream.

## API

The protobuf definitions are in [api/proto/lark/chat/v1](api/proto/lark/chat/v1), and the generated Go code, `chatv1`, is in `api/gen/go`, in the module `github.com/luminyra/lark/api`, which needs only gRPC, protobuf and trans. Every method is served over pier as well as over gRPC and HTTP/JSON, so a client that keeps a pier connection needs no other. Over pier, the high 16 bits of a command are lark's service, 1, the payload is the request message, and a failed call answers with pier's error payload and lark's code:

| Command | Method | Request → response |
| --- | --- | --- |
| `0x00010001` | SendMessage | `SendMessageRequest` → `SendMessageResponse` |
| `0x00010002` | MarkRead | `MarkReadRequest` → `MarkReadResponse` |
| `0x00010003` | Typing | `TypingRequest` → `TypingResponse` |
| `0x00010004` | Sync | `SyncRequest` → `SyncResponse` |
| `0x00010005` | PullMessages | `PullMessagesRequest` → `PullMessagesResponse` |
| `0x00010006` | RecallMessage | `RecallMessageRequest` → `RecallMessageResponse` |
| `0x00010007` | EditMessage | `EditMessageRequest` → `EditMessageResponse` |
| `0x00010008` | CreateDirectConversation | `CreateDirectConversationRequest` → `Conversation` |
| `0x00010009` | CreateGroup | `CreateGroupRequest` → `Conversation` |
| `0x0001000a` | GetConversation | `GetConversationRequest` → `Conversation` |
| `0x0001000b` | ListConversations | `ListConversationsRequest` → `ListConversationsResponse` |
| `0x0001000c` | UpdateGroup | `UpdateGroupRequest` → `Conversation` |
| `0x0001000d` | DisbandGroup | `DisbandGroupRequest` → `DisbandGroupResponse` |
| `0x0001000e` | HideConversation | `HideConversationRequest` → `HideConversationResponse` |
| `0x0001000f` | SetMuted | `SetMutedRequest` → `SetMutedResponse` |
| `0x00010010` | ListMembers | `ListMembersRequest` → `ListMembersResponse` |
| `0x00010011` | AddMembers | `AddMembersRequest` → `AddMembersResponse` |
| `0x00010012` | RemoveMember | `RemoveMemberRequest` → `RemoveMemberResponse` |
| `0x00010013` | LeaveConversation | `LeaveConversationRequest` → `LeaveConversationResponse` |
| `0x00010014` | SetMemberRole | `SetMemberRoleRequest` → `SetMemberRoleResponse` |
| `0x00010015` | TransferOwnership | `TransferOwnershipRequest` → `TransferOwnershipResponse` |
| `0x00010016` | CreateUpload | `CreateUploadRequest` → `CreateUploadResponse` |
| `0x00010017` | GetDownloadURL | `GetDownloadURLRequest` → `GetDownloadURLResponse` |
| `0x00010018` | SetMemberSilence | `SetMemberSilenceRequest` → `SetMemberSilenceResponse` |
| `0x00010019` | SetGroupSilence | `SetGroupSilenceRequest` → `Conversation` |
| `0x0001001a` | ClearHistory | `ClearHistoryRequest` → `ClearHistoryResponse` |
| `0x0001001b` | SetPinned | `SetPinnedRequest` → `SetPinnedResponse` |
| `0x0001001c` | StartStream | `StartStreamRequest` → `StartStreamResponse` |
| `0x0001001d` | AppendStream | `AppendStreamRequest` → `AppendStreamResponse` |
| `0x0001001e` | FinishStream | `FinishStreamRequest` → `FinishStreamResponse` |
| `0x0001001f` | AbortStream | `AbortStreamRequest` → `Stream` |
| `0x00010020` | ListStreams | `ListStreamsRequest` → `ListStreamsResponse` |
| `0x00010021` | GetStream | `GetStreamRequest` → `Stream` |
| `0x00010022` | SearchMessages | `SearchMessagesRequest` → `SearchMessagesResponse` |
| `0x00010023` | AddReaction | `AddReactionRequest` → `AddReactionResponse` |
| `0x00010024` | RemoveReaction | `RemoveReactionRequest` → `RemoveReactionResponse` |
| `0x00010025` | ListReactions | `ListReactionsRequest` → `ListReactionsResponse` |
| `0x00010026` | MarkUnread | `MarkUnreadRequest` → `MarkUnreadResponse` |
| `0x00010027` | UnhideConversation | `UnhideConversationRequest` → `UnhideConversationResponse` |
| `0x00010028` | ReportMessages | `ReportMessagesRequest` → `ReportMessagesResponse` |
| `0x00010029` | GetRules | `GetRulesRequest` → `Rules` |
| `0x0001002a` | GetNotificationSettings | `GetNotificationSettingsRequest` → `NotificationSettings` |
| `0x0001002b` | UpdateNotificationSettings | `UpdateNotificationSettingsRequest` → `NotificationSettings` |

`AdminService` is not among them: see [AdminService](#adminservice).

### From a Go backend

`github.com/luminyra/lark/sdk/go` is the client for backends. Its package is named `lark`:

```go
import lark "github.com/luminyra/lark/sdk/go"

client, err := lark.Dial(lark.ClientConfig{
    Address:        "lark:9090",
    IdentitySecret: secret, // one of lark's auth.gateway_secrets
    Issuer:         "https://ward.example.com",
})

// As an agent of app-1, in Identity-* headers the client signs per call:
ctx = lark.As(ctx, lark.Caller{App: "app-1", User: "agent:helper"})
msg, duplicate, err := client.SendText(ctx, lark.Text{
    ConversationID: 7340, ClientMsgID: "reply-12", Text: "Here is the summary.", ReplyToSeq: 12,
})

// Streaming an agent's answer: each piece is numbered, so retrying a
// failed Append is safe, and Finish posts the message.
st, _, err := client.StartStream(ctx, lark.StreamStart{ConversationID: 7340, ClientMsgID: "answer-12", ReplyToSeq: 12})
for piece := range answer {
    if err := st.Append(ctx, piece); err != nil { … }
}
msg, err = st.Finish(ctx)

// Or as the user whose access token the backend received:
for m, err := range client.History(lark.AsUser(ctx, token), 7340, 0, true, 50) { … }
```

- `Dial` connects over TLS unless `Insecure` is set. `Connect` takes the options of [trans/rpc](https://github.com/luminyra/trans) instead: with a discoverer, `Address` may be `disc:///lark`, and [obs/oteltrans](https://github.com/luminyra/obs) `Client` adds tracing, a default deadline, retries of idempotent methods and a breaker. `client.Chat` is the whole `ChatService`; `SendText` sends a text, `StartStream` writes one a piece at a time, and `History`, `Conversations`, `ConversationsWith`, which filters by an attribute, `Members`, `Search` and `Reactions` walk the paged lists as iterators. `React` and `Unreact` add and remove a reaction, `CreateGroup` makes a group, once for each `ClientGroupID`, `MarkUnread` marks a conversation unread, `Rules` reads the rules of the caller's app, and `ReportMessages` reports messages to lark's operators.
- `AsUser` sends a ward access token, in place of one the context already carries. `As` names an app and a user or agent, and the client signs the identity with `IdentitySecret`, the way pier and quay do, so lark must list that secret in `auth.gateway_secrets`. Whoever holds it can act as any user of lark's apps: keep it to trusted backends.
- `ClientConfig.AdminKey` sets the app's admin key, and `client.Admin` is `AdminService` called with it; `SetDirectAccess`, `CreateGroupFor`, which makes a group with its attributes for a user, and `SetAttributes` are its shortcuts. Without a key, `Admin` fails with `ErrNoAdminKey`.
- `Events`, `Dove`, `NewConsumer` and `Subjects` receive lark's [events](#telling-other-backends) from NATS with the types of `lark/event`: a service of the platform subscribes with dove/nats to `lark.Subjects("", "")` and runs `lark.NewConsumer`; the backend of one app reads [the consumer made for it](https://github.com/luminyra/dove#let-an-app-read-its-own-events-alone) and names the app in `Events.AppID`.

### Callers

lark answers only apps in `apps`, for users that a gateway or a ward access token names:

- **Over pier**, pier sets `Pier-Command`, `Pier-Method`, `Pier-Request-Id` and the other headers of [pier's API](https://github.com/luminyra/pier/tree/main/api), and puts the caller in [seal](https://github.com/luminyra/seal)'s `Identity-*` headers: user, app, session, device and platform. With `auth.gateway_secrets` set to pier's `auth.identity.secret`, lark refuses headers that the secret did not sign, with `LARK_UNAUTHENTICATED`. Without it lark takes the headers as they come, so only pier and lark may publish on `im.rpc.>`; enforce that with NATS accounts or permissions.
- **Over HTTP and gRPC**, lark takes a ward access token in `Authorization: Bearer`, checked against the keys at `<auth.issuer>/.well-known/jwks.json`, or at `auth.jwks_url`. Behind quay, which checks the token itself, lark takes the `Identity-*` headers that quay signs with one of `auth.gateway_secrets` instead, and refuses a signature that none of them made with 401. Headers without a signature fall back to the access token.

The whole service, `lark.chat.v1.ChatService`, is also served over gRPC on `grpc.addr` and as HTTP/JSON on `http.addr`, with `Authorization: Bearer <access token>`:

| HTTP | Method |
| --- | --- |
| `POST /v1/conversations/{id}/messages`, `POST /v1/messages` | SendMessage, to a conversation or to `peer_id` |
| `GET /v1/conversations/{id}/messages?from=&limit=&backward=` | PullMessages |
| `POST /v1/messages:search`, `POST /v1/conversations/{id}/messages:search` | SearchMessages, everywhere or in one conversation |
| `POST /v1/conversations/{id}:markRead`, `:markUnread`, `:typing` | MarkRead, MarkUnread, Typing |
| `POST /v1/sync` | Sync |
| `POST /v1/conversations/{id}/messages/{seq}:recall`, `:edit` | RecallMessage, EditMessage |
| `POST /v1/conversations/{id}/messages/{seq}:addReaction`, `:removeReaction`, `GET /v1/conversations/{id}/messages/{seq}/reactions?emoji=` | AddReaction, RemoveReaction, ListReactions |
| `POST /v1/conversations:direct`, `POST /v1/conversations:group` | CreateDirectConversation, CreateGroup |
| `GET /v1/conversations`, `GET /v1/conversations/{id}` | ListConversations, GetConversation |
| `POST /v1/conversations/{id}:update`, `:disband`, `:hide`, `:unhide`, `:setMuted`, `:leave`, `:transferOwnership` | Group and membership changes |
| `GET`, `POST /v1/conversations/{id}/members` | ListMembers, AddMembers |
| `POST /v1/conversations/{id}/members/{user}:remove`, `:setRole` | RemoveMember, SetMemberRole |
| `POST /v1/conversations/{id}/uploads`, `GET /v1/conversations/{id}/downloads?key=` | CreateUpload, GetDownloadURL |
| `POST /v1/conversations/{id}/members/{user}:silence`, `POST /v1/conversations/{id}:setSilence` | SetMemberSilence, SetGroupSilence |
| `POST /v1/conversations/{id}:clearHistory`, `:setPinned` | ClearHistory, SetPinned |
| `POST /v1/conversations/{id}:report` | ReportMessages |
| `POST /v1/conversations/{id}/streams`, `GET /v1/conversations/{id}/streams` | StartStream, ListStreams |
| `POST /v1/conversations/{id}/streams/{stream_id}:append`, `:finish`, `:abort`, `GET /v1/conversations/{id}/streams/{stream_id}` | AppendStream, FinishStream, AbortStream, GetStream |
| `GET /v1/rules` | GetRules, the [rules](#apps) and limits that the app's clients need |
| `GET`, `PUT /v1/notificationSettings` | GetNotificationSettings, UpdateNotificationSettings: the caller's own settings of [push notifications](#push-notifications). The body of `PUT` is the settings |

`GET /v1/conversations` takes `order=CONVERSATION_ORDER_PINNED_FIRST`, `include_summary=true` and `attribute_key=agent&attribute_value=helper`, and `GET /v1/conversations/{id}` takes `include_summary=true`.

### AdminService

`lark.chat.v1.AdminService` is for the apps' trusted backends, over gRPC alone: neither HTTP nor pier serve it.

| Method | What it does |
| --- | --- |
| `SetDirectAccess`, `GetDirectAccess` | Store and read a pair's decision; see [Who may talk](#who-may-talk) |
| `AddMembers` | Add members to a group, as `AddMembers` does but without a user, within the app's `maxGroupMembers`; the system message has no actor |
| `CreateGroup` | Make a group for a user, with its members and attributes, once for each `client_group_id`; see [Creating a group once](#creating-a-group-once) |
| `SetConversationAttributes`, `GetConversationAttributes` | Change and read a conversation's [attributes](#attributes) |

A backend calls it with one of its app's keys, `lark_…`, in `Authorization: Bearer`. An operator makes them with [`CreateAppKey`](#apps), and lark keeps only the SHA-256 of each. A key acts for its app alone. User tokens and gateway identities get `LARK_NOT_ADMIN` from `AdminService`, and admin keys get `LARK_NOT_A_USER` from `ChatService`.

Regenerate the Go code with `make generate`, which runs [buf](https://buf.build).

### Between services

Without `[identity]`, lark serves plain text and learns from tokens, signatures and keys alone who calls. With it, lark is `spiffe://<trust_domain>/lark` to the platform's other services, as ward, bell and the rest are:

```toml
[identity]
enabled = true
cert_file = "/run/certs/cert.pem"   # names spiffe://luminyra.internal/lark, and lark as its DNS name
key_file = "/run/certs/key.pem"
ca_file = "/run/certs/ca.pem"       # the platform's authorities
callers = ["quay", "shop"]          # who may call lark; empty is every service of the trust domain

[auth]
jwks_url = "https://ward:8080/.well-known/jwks.json"
```

- **Who may call.** The HTTP and gRPC listeners serve mutual TLS and take only certificates of the services in `callers`. quay presents its own with `upstream_tls`, and a Go backend with `workload`: `lark.Connect(cfg, oteltrans.Client(ins, oteltrans.ClientConfig{Name: "lark", Identity: id}))`. That the service may call says nothing about the user or app: the access token, signature or admin key is checked as before.
- **Callers without a certificate** are served with `client_certs = "optional"`, and `callers` does not apply to them: set it only while callers move over, or where something else keeps strangers out. With `tokens.issuer`, a service can prove itself by a service token of ward in `Service-Authorization` instead, such as behind a proxy that ends TLS.
- **Calls to ward.** lark reads push tokens and ward's keys with its certificate, and checks that the server is `ward`. `auth.jwks_url` must therefore name ward itself; its public address, behind a gateway, has another certificate, and lark would then refuse every access token. `ward.insecure` must be off. If ward's own `callers` is set, add `lark` to it.
- **What stays as it is.** Requests from pier come over NATS and need no certificate. The internal listener, with the probes, the metrics and ward's webhooks, serves plain text.

Renewed certificate files are picked up within `reload_interval`, 10 seconds by default; other changes of the section wait for a restart. Turn it on in lark and in what calls lark together: neither side reaches the other while only one has it, unless `client_certs` is `optional` and the callers already use TLS.

## The console

`lark.admin.v1.AdminService` is the API of a web console for the people who operate lark, over HTTP/JSON and gRPC. It is served once `console.app` names a ward app:

```toml
[console]
app = "luminyra-console"                       # the ward app that operators sign in to; lark cannot serve it
admin_roles = ["lark.admin"]                   # roles in it that may act on groups, members and reports
settings_roles = ["lark.settings"]             # roles in it that may change the settings of apps
viewer_roles = ["lark.viewer"]                 # roles in it that may look
cors_origins = ["https://console.example.com"]  # where the console is served from
```

[Deck](https://github.com/luminyra/deck#deploy) provides reports, groups, users, the overview, the audit log and the settings of [apps](#apps). Set `LARK_SERVER` in Deck to lark's HTTP service root and `LARK_FILES` to the space-separated origins serving attachments. Use Deck's ward app for `console.app`.

Operators call it with their access token of that app, which every call checks with its roles. Nothing else opens it: no token of the apps' users or of a machine, no key of an app's backend and no gateway's signed identity. It is apart from [`lark.chat.v1.AdminService`](#adminservice), which is for the apps' backends.

| HTTP, under `/v1/admin` | Method | Role |
| --- | --- | --- |
| `GET /operator`, `GET /apps` | GetOperator, ListApps | viewer |
| `GET /apps/{app}`, `.../keys`, `.../push`, `.../wordList` | GetApp, ListAppKeys, GetPush, GetWordList: the settings of an [app](#apps), without a secret | viewer |
| `POST /apps`, `PUT` and `DELETE /apps/{app}`, `POST /apps/{app}:setWardKey` | CreateApp, UpdateApp, DeleteApp, SetWardKey | settings |
| `POST /apps/{app}/keys`, `DELETE .../keys/{key}` | CreateAppKey, RevokeAppKey | settings |
| `PUT` and `DELETE /apps/{app}/push`, `PUT /apps/{app}/wordList` | SavePush, DeletePush, SaveWordList | settings |
| `GET /apps/{app}/overview` | GetOverview: groups, open reports, and messages of each of the last 30 days | viewer |
| `GET /apps/{app}/groups?namePrefix=&ownerId=&memberId=&state=` | ListGroups, the newest first | viewer |
| `GET /apps/{app}/groups/{id}`, `.../members` | GetGroup, ListGroupMembers | viewer |
| `POST /apps/{app}/groups/{id}:setSilence`, `:disband` | SetGroupSilence, DisbandGroup | admin |
| `POST /apps/{app}/groups/{id}/members/{user}:silence`, `:remove` | SetMemberSilence, RemoveGroupMember | admin |
| `GET /apps/{app}/reports?state=&kind=&reportedUserId=&reporterId=&conversationId=&order=` | ListReports, the newest first, or with `order=REPORT_ORDER_OLDEST_FIRST` those that wait longest | viewer |
| `GET /apps/{app}/reports/{id}` | GetReport | viewer |
| `POST /apps/{app}/reports/{id}:openMessages` | OpenReportMessages: the note and the copied messages | admin |
| `POST /apps/{app}/reports/{id}/messages/{seq}:recall` | RecallReportedMessage | admin |
| `POST /apps/{app}/reports/{id}:settle` | SettleReport: dismiss it, or recall its messages, silence their senders, or both | admin |
| `GET /apps/{app}/users/{user}`, `.../groups` | GetUser, ListUserGroups | viewer |
| `GET /audit?appId=&actorId=&action=&resourceType=&resourceId=&since=&until=` | ListAuditEvents | viewer |

Lists take `pageSize`, up to 100 and 50 by default, and `pageToken`.

- **What operators cannot see.** No method reads, lists or searches the messages of a conversation, and none names a direct conversation except in a report of its messages: a user's page only says how many they have. The one method that shows what messages say is `OpenReportMessages`. It shows the copies that a report holds and nothing around them, needs an admin role, and is recorded before it answers. Lists of reports say whether a report has messages, not what they or the note say.
- **Changes** need a `reason` and go the way of the members' own: the system messages, change logs, frames and events are the same, without an actor. An operator may also silence or remove a group's owner; the group of a removed owner passes on as if they had left. The last member cannot be removed: disband the group instead. A silence by an operator is one like any other, which the owner and admins who may silence the member can lift.
- **Settling** happens once, and all of it or nothing. A dismissed report did nothing; an upheld one recalled the messages that were not recalled yet, silenced members until `silenceUntil`, or both. In a direct conversation, messages can be recalled and nobody silenced.
- **The audit log** has each change, and each opening of a report, with the operator's ward user ID, their address, the name of their [MCP client](#for-an-ai) if they use one, the reason and what it was done to, in the transaction of the change; what cannot be recorded does not happen. lark puts nothing of a message or a note in it. Its rows cannot be updated ([wake](https://github.com/luminyra/wake)) and are kept for `console.audit_retention`, a year by default, IDs of users deleted meanwhile included.
- **Messages per day** are counted in the background: once a minute, one replica adds the messages sent since to `message_days`, by their IDs, so that an overview reads 30 rows and sending is not slowed. `messagesCountedUntil` says how far it is. After the console is first turned on, it counts the last 30 days once, 5,000 messages at a time, and is unset until then. Days are in UTC, and a message recalled later stays counted.
- **Counts** stop at 10,000, with `more` set, so that no page counts a whole table.

### For an AI

With `console.app` set, `/console/mcp` on `http.addr` serves the same operations as tools over MCP (Streamable HTTP), one for each method of `lark.admin.v1.AdminService`, such as `list_reports` and `settle_report`. Deck's [MCP endpoint](https://github.com/luminyra/deck#mcp-operate-deck-from-an-ai) reaches it there; an MCP client of your own can too.

- **It is the operator's own access.** It takes the same token of `console.app`, and a tool call goes through the API above in the operator's name. Roles, reasons, revisions, what operators cannot see and the audit log are the same. Whoever signs in may list the tools.
- **Nothing is asked twice.** A tool that deletes, recalls or removes is marked destructive, and takes effect at once.
- **The audit log** has such a change with `mcp` and the client's name as the `user_agent` in `lark_audit`.

## Errors

Over pier, an error's code reaches the client as the response's `code` and its message as `message`. Over HTTP, errors are `application/problem+json` of type `https://lark.luminyra.dev/problems/<code in kebab case>`, with the code in `details[].reason`. Over gRPC they carry the code in an `ErrorInfo` of domain `lark.luminyra.dev`.

| Code | HTTP | Meaning |
| --- | --- | --- |
| `LARK_UNAUTHENTICATED` | (pier only) | The request names no caller, or its `Identity-*` signature is not valid |
| `LARK_INVALID_ARGUMENT` | 400 | The request is invalid |
| `LARK_TOO_LARGE` | 400 | The message is too large |
| `LARK_CONTENT_REJECTED` | 400 | The word filter refused the text (a word list with `REJECT`) |
| `LARK_INVALID_CURSOR` | 400 | The sync cursor is not lark's |
| `LARK_UPLOAD_REFUSED` | 400 | The file's size or type is not allowed |
| `LARK_UPLOAD_LIMIT` | 429 | Over `uploads.daily_count` or `uploads.daily_bytes`, or those that the app sets |
| `LARK_BAD_PAYLOAD` | (pier only) | The payload is not the command's message |
| `LARK_UNKNOWN_COMMAND` | (pier only) | lark has no such command |
| `LARK_NOT_MEMBER` | 403 | The caller is not a member |
| `LARK_FORBIDDEN` | 403 | The caller's role does not allow it, or the message is someone else's |
| `LARK_UNKNOWN_APP` | 403 | The token is for an app lark does not serve |
| `LARK_CONVERSATION_NOT_FOUND`, `LARK_MESSAGE_NOT_FOUND` | 404 | No such conversation or message |
| `LARK_NOT_A_GROUP` | 400 | Only groups can do that |
| `LARK_NOT_RECALLABLE`, `LARK_NOT_EDITABLE` | 400 | The message cannot be recalled or edited |
| `LARK_RECALL_EXPIRED`, `LARK_EDIT_EXPIRED` | 400 | The window has passed |
| `LARK_GROUP_FULL` | 400 | The group is at the app's `maxGroupMembers` |
| `LARK_GROUP_DISBANDED` | 400 | The group made with this `client_group_id` was disbanded |
| `LARK_CURSOR_EXPIRED` | 400 | The cursor is older than `sync.retention`: list conversations again |
| `LARK_UPLOADS_UNAVAILABLE` | 400 | No `storage` is configured |
| `LARK_RATE_LIMITED` | 429 | Over `limits.send_rate`, or `limits.search_rate` for searches and `limits.report_rate` for reports, or those that the app sets, and the app's `group_rates` for making groups and adding people |
| `LARK_SEARCH_UNAVAILABLE` | 400 | `search.enabled` is off |
| `LARK_SEARCH_TOO_BROAD` | 504 | The search took longer than `search.timeout`: add words, or name a conversation |
| `LARK_REACTIONS_UNAVAILABLE` | 400 | The app has reactions off |
| `LARK_NOT_REACTABLE` | 400 | The message is not one that a member sent, or it was recalled |
| `LARK_TOO_MANY_REACTIONS` | 400 | The caller has `maxPerUser` emoji on the message, or the message `maxEmojis` different ones |
| `LARK_CONTACT_DENIED` | 403 | The app's backend has not allowed, or has denied, the pair to talk |
| `LARK_MEMBER_SILENCED`, `LARK_GROUP_SILENCED` | 403 | The caller, or everyone but the owner and admins, is silenced |
| `LARK_NOT_A_USER` | 403 | An admin key called a user's method |
| `LARK_NOT_ADMIN` | (gRPC `PERMISSION_DENIED`) | `AdminService` needs an admin key of the app |
| `LARK_ACCESS_CONFLICT` | (gRPC `ABORTED`) | Another decision of the pair has this revision |
| `LARK_STREAM_NOT_FOUND` | 404 | No such stream, or it is another sender's, or the housekeeping deleted it |
| `LARK_STREAM_ENDED` | 400 | The stream was finished, aborted, rejected or expired |
| `LARK_STREAM_OUT_OF_ORDER` | 409 | An append skips an index, or a finish's `next_index` is not the stream's: read the stream and carry on from its `next_index` |
| `LARK_TOO_MANY_STREAMS` | 429 | The sender has `streams.max_active` active streams in the conversation |
| `LARK_REPORTS_UNAVAILABLE` | 400 | The app has `reports` off |
| `LARK_NOT_REPORTABLE` | 400 | The message is the caller's own, was recalled, or is not one that a member sent |

`LARK_FORBIDDEN` also refuses who has no role in [the console](#the-console), or only one to look. Its calls alone answer these:

| Code | HTTP | Meaning |
| --- | --- | --- |
| `LARK_APP_NOT_FOUND`, `LARK_MEMBER_NOT_FOUND`, `LARK_REPORT_NOT_FOUND` | 404 | No such app, member or report |
| `LARK_REPORT_SETTLED` | 400 | The report was settled already |
| `LARK_REPORT_EXPIRED` | 400 | The copies of the report's messages were deleted |
| `LARK_LAST_MEMBER` | 400 | The last member cannot be removed |
| `LARK_APP_UNUSABLE` | 503 | The [settings of the app](#apps) cannot be read, so lark does not serve it until they are saved again |
| `LARK_SETTINGS_CHANGED` | 409 | Somebody changed the settings since they were read |
| `LARK_APP_EXISTS` | 409 | lark serves the app already |
| `LARK_APP_IN_USE` | 400 | The app was used, and can only be turned off |
| `LARK_KEY_NOT_FOUND`, `LARK_PUSH_NOT_FOUND` | 404 | The app has no such key, or no push services |
| `LARK_INTERNAL_ADDRESS` | 400 | A push service is at an address that lark does not call |
| `LARK_WARD_UNAVAILABLE` | 503 | ward did not answer, which has to confirm an app or its key |

## Apps

Which apps of ward lark serves, and how, is in the database. Operators change it in [the console](#the-console), or with its `lark.admin.v1.AdminService`, while lark runs, and a change holds for every replica within about a second.

| Of an app | Calls | What it is |
| --- | --- | --- |
| Itself | `CreateApp`, `UpdateApp`, `DeleteApp` | Its ID at ward, and whether it is on. lark asks ward for its name and icon |
| Rules | `UpdateApp` | See below |
| Keys | `CreateAppKey`, `RevokeAppKey` | Up to 20 `lark_` keys of its backends, for [`AdminService`](#adminservice). lark keeps the SHA-256 of each; the key is in the answer that makes it, and nowhere after |
| Ward key | `SetWardKey` | One of its secret keys at ward, with which lark reads push tokens and [`lark user delete`](#hearing-from-ward) asks who was deleted. With an `rk_` key, which only reads, lark cannot tell ward of tokens that no longer work. Set it before push: users whose tokens were asked for without it are asked for again after `ward.targets_ttl` |
| Push | `SavePush`, `DeletePush` | Its [push services](#push-services) |
| Word list | `SaveWordList` | Its words, a line each in [comb](https://github.com/luminyra/comb)'s format, up to 1 MiB, and what happens to a text with one: `OFF`, `MASK` or `REJECT` |

| Rule | Default | Effect |
| --- | --- | --- |
| `restrictedDirectAccess`, `directReadReceipts`, `groupAdditions` | off, on, `MEMBERS` | See [Who may talk](#who-may-talk) |
| `groupReadReceipts` | off | Read receipts in groups up to `delivery.full_push_limit` members |
| `maxGroupMembers` | 1000 | Group size, 2 to 100,000. A group that is larger already keeps its members and takes no more |
| `membersCanMentionAll` | off | Every member mentions everyone, not just the owner and admins |
| `strictMentions` | off | Mention members only |
| `limits` | as configured | What one user does, across replicas: `sendRate`, `typingRate`, `searchRate` and `reportRate`, each a `max` up to 1,000,000 per `windowSeconds`, 1 to 600; `dailyUploads` up to 1,000,000 and `dailyUploadBytes` up to 1 TiB; and `maxMentions` of a message, 1 to 500. Zero is no limit, but for `maxMentions`. Each that is left out is as in the [configuration](#configuration), which `defaultLimits` shows, also when that changes |
| `recallWindowSeconds`, `editWindowSeconds` | 2 minutes, 24 hours | How long a sender may recall and edit. Zero is forever |
| `moderatorsRecall` | on | A group's owner and admins recall anyone's message |
| `reactions` | off, 10, 50 | [Reactions](#reactions), the emoji of one member, and different emoji of all members, on one message. Turn them on once every client knows the kind `REACTION` |
| `reportsEnabled`, `reportKinds` | off, 7 kinds | [Reports](#reporting-messages), and up to 30 kinds: lower case letters, digits, `_` and `-` |
| `reportCopyRetentionSeconds` | 90 days | How long a report's copies of messages, and its note, are kept once it is settled. A shorter time also deletes older copies |
| `hidePreviews` | off | Notifications say neither who wrote nor what |

Clients read those that decide what they offer with `GetRules`, as they are now: the times to recall and edit, who recalls, mentions everyone and adds members, the size of groups and `strictMentions`, with the size of a text, how many users one message mentions, and the `max_size` of each kind of upload, which is 0 without `storage`. Nobody is told when they change, so read them again now and then. lark checks every call itself.

- **Who may change it.** An operator with one of `console.settings_roles`. Every operator may read it, without secrets. Give the role with care: who has it can make a key for an app's backend, and do with it all that `AdminService` allows.
- **Two at a time.** What was read has a `revision`, which a save gives back. When somebody saved meanwhile, it fails with `LARK_SETTINGS_CHANGED`: read it again. A revision never comes back, not even when something was deleted and set up anew.
- **Turned off,** an app's backends and users are refused with `LARK_UNKNOWN_APP`, and its notifications are dropped. What there is of it stays, and goes with its users, or with the app [when ward deletes it](#hearing-from-ward). Here, only an app that was never used can be deleted.
- **What cannot be used,** as after a change of the database by hand, holds back nothing else. An app, its push services or a word list go on as they were, and the answers say so in `problem`. A lark that starts with it has nothing from before: it refuses an app without usable rules, and the texts of one without a usable word list, with `LARK_APP_UNUSABLE` (503), and has the notifications of one without usable push services [wait](#push-services). Saving again repairs it.
- **The audit log** has each change with the names of what was changed, and no value: `app.create`, `app.update`, `app.ward_key`, `app.delete`, `key.create`, `key.revoke`, `push.save`, `push.delete` and `filter.save`.

### Push services

`SavePush` takes the settings of the services that an app uses, each optional:

| Service | Settings | Secrets |
| --- | --- | --- |
| APNs, and its sandbox for development builds | `apns.topic`, `apns.team_id`, `apns.key_id`; the same of `apns_sandbox` | `apns.key`, the content of the `.p8` file |
| FCM | `fcm.project_id`, else that of the credentials; `fcm.channel` | `fcm.credentials`, the JSON of a service account |
| WNS | `wns.tenant_id`, `wns.client_id` | `wns.client_secret` |

A save names the secrets that stay in `keepSecrets`. `apns.endpoint`, `fcm.endpoint` and `wns.token_url` lead to a server other than the service's own; when one changes, its secrets have to be entered again, so that nobody has lark send one that they cannot read to a server of theirs. lark calls only public addresses, which it checks when it connects, besides the networks in `push.allow_networks` of the configuration file, which operators cannot change.

**When they cannot be used,** with none from before to go on with, or when the app's ward key cannot be opened, the app's notifications wait and nobody else's do. `GetPush` says so in `waiting`, with why in `problem`. Repair them, and what waits goes out within about a minute:

- A notification waits until its message is `push.max_wait` old, an hour by default, and is dropped then, counted in `lark_push_skipped_total` as `expired`. Push tells people that something is new. After an hour it mostly does not, a flood of old notifications is worse than none, and the messages themselves are there when the app is opened. The hour leaves somebody the time to notice and repair.
- What goes out a minute or more after its message, for this or any other reason, tells of the message as it is then. It goes to nobody who has read it, nor when it was recalled. Of several in a conversation, only the latest goes out, and those that mention the recipient.

### Secrets

The secrets of push services and the apps' ward keys are sealed in the database with a key that is in the configuration:

```toml
[secrets]
key_file = "/run/secrets/lark-key"   # or key = "…": 32 bytes in base64, from lark keygen
```

They can be used and replaced, but not read back: an answer has the end of one, if it is long enough. Each is bound to its app, and those of push also to their revision and the settings beside them, so that nobody who can only write to the database has them used elsewhere.

- **Keep a copy** apart from the database's backups. Without the key, lark starts and says which secrets must be entered again.
- **To replace it**, make a new one with `lark keygen`, set it as `key` with another `key_id`, move the old one to `previous = { "1" = "…" }`, and restart every replica. At its start lark seals everything with the new key. A replica that still ran with the old key may have saved something meanwhile, so once all have the new one, restart one more time: when its log says `every stored secret is sealed with the current key`, the old one can go.

## Configuration

lark reads a TOML file named by `-config` or `LARK_CONFIG`, then `LARK_` environment variables. Each variable can also be read from the file that `<NAME>_FILE` names. With `LARK_CONSUL_KEY` set, the file comes from that Consul key instead, at `LARK_CONSUL_ADDR` with `LARK_CONSUL_TOKEN`. `lark -h` lists every variable, and `lark check` validates the configuration and exits. [deploy/lark.toml](deploy/lark.toml) is a complete example.

lark reloads the configuration on `SIGHUP`, and when the Consul key changes. It applies `ward.webhook.secrets` and `ward.webhook.app_secrets` at once; a change to any other setting is logged and waits for a restart. A configuration that fails to validate is logged and ignored. `lark check -config lark.toml` validates one, and `lark keygen` prints a key for `[secrets]`.

| Setting | Default | Meaning |
| --- | --- | --- |
| `secrets.key` or `.key_file`, `.key_id`, `.previous` | required | Seal the [secrets of the apps](#secrets) in the database: 32 bytes in base64, from `lark keygen` |
| `auth.issuer` | required | ward's issuer |
| `auth.jwks_url`, `auth.jwks`, `auth.leeway` | `<issuer>/.well-known/jwks.json`, [seal](https://github.com/luminyra/seal)'s, `30s` | Where ward's keys are fetched, how, and the clock skew allowed. A plain `http` `jwks_url` outside loopback needs `auth.jwks.allow_http` |
| `auth.gateway_secrets` | none | Secrets that pier and quay sign `Identity-*` headers with: base64 (standard or URL-safe, padded or not) of at least 32 bytes, the same string as their `auth.identity.secret` (quay v0.4.0 and later). See [Callers](#callers) |
| `ward.address`, `ward.insecure`, `ward.timeout` | none, off, `5s` | ward's gRPC API, for push tokens; without it no notification is sent: `host:port`, or `disc:///ward` with `discovery`. `insecure` turns TLS off, for a local ward, and cannot go with `identity`. Calls carry the trace, take `timeout` as their deadline, retry idempotent methods ward reports unavailable, and stop for a while when ward keeps failing |
| `discovery.enabled`, `.address`, `.consul`, `.name` | off, none, `http://127.0.0.1:8500`, `lark` | Registers `address`, lark's gRPC listener as other services reach it, in Consul while lark is ready, and resolves `disc:///` addresses there. See [disc](https://github.com/luminyra/disc) |
| `identity` | off | lark's identity among the platform's services ([seal/workload](https://github.com/luminyra/seal/tree/main/workload)): `enabled`, `trust_domain`, `cert_file`, `key_file`, `ca_file`, `client_certs`, `callers` and `tokens`. See [Between services](#between-services) |
| `ward.targets_ttl`, `ward.targets_capacity` | `1m`, `100000` | How long push tokens are cached, unless an event drops them, and for how many users |
| `ward.events.stream`, `.subject_prefix`, `.group`, `.disabled` | `WARD_EVENTS`, `ward.events`, `lark`, off | ward's events. See [Hearing from ward](#hearing-from-ward) |
| `ward.events.replica`, `ward.token_ttl` | `POD_NAME` or the host's name, `15m` | This replica's name in the consumer of its own, and ward's `tokens.access_ttl` |
| `ward.webhook.path`, `.secrets`, `.app_secrets` | `/hooks/ward`, none, none | ward's webhooks on `internal.addr`, for every app or one |
| `database.url`, `database.password` | required | PostgreSQL. lark migrates its schema at start |
| `nats.url` | `nats://127.0.0.1:4222` | pier's NATS, with JetStream |
| `nats.rpc_prefix`, `nats.subject`, `nats.queue` | `im.rpc`, `chat`, `lark` | Where pier's requests arrive |
| `nats.push_prefix`, `nats.routes_bucket` | `im.push`, `moor_routes` | As in pier. lark opens the routes bucket read-only through pier's SDK and never creates it: until a pier node has created it, deliveries fail and the relay retries them |
| `http.body_timeout` | `10s` | How long a request may take to send its body. One without a caller is refused before its body is read |
| `http.addr`, `grpc.addr`, `internal.addr` | `:8080`, `:9090`, `:9100` | HTTP/JSON, gRPC, and metrics, probes and ward's webhooks |
| `events.enabled` | off | Publish events to NATS JetStream. See [Telling other backends](#telling-other-backends) |
| `events.subject_prefix`, `events.stream`, `events.max_age` | `lark.events`, `LARK_EVENTS`, `168h` | The subjects, `<prefix>.<app>.<type>`, where the app ID is one token (`.` is written `%2E`), and the stream lark creates when it is missing |
| `events.include_content` | on | Put what messages say in `message.created`, the new text in `message.edited` and the emoji in `message.reaction_added` and `message.reaction_removed` |
| `events.interval`, `events.concurrency`, `events.retention` | `1s`, `2`, `1h` | How often the events relay polls, besides being woken on commit, how many conversations' lanes it publishes at once, and how long published events stay in `lark_events` |
| `delivery.full_push_limit` | `200` | Largest group that gets messages in full |
| `delivery.interval`, `push.interval` | `200ms`, `500ms` | How often the relays poll the outboxes, besides being woken on commit: the delay of events another replica's relay left, and of push retries that came due |
| `delivery.concurrency`, `push.concurrency` | `4`, `4` | Outbox lanes each relay forwards in parallel, each lane in order and on a database connection of its own |
| `push.texts` | English | Notification wording for users who set no language, or one that lark has no words of: `hidden`, `image`, `file`, `audio`, `video`, `custom`, `sent` and `mention` |
| `push.allow_networks` | none | The internal networks that a push service of an app may be in, such as that of a proxy. lark calls only public addresses otherwise |
| `push.ttl`, `push.max_attempts` | `24h`, `5` | How long services keep a notification, and how often lark tries |
| `push.max_wait` | `1h` | How long after its message a notification waits for [push settings that can be used](#push-services) |
| `groups.client_id_retention` | `720h` | How long a disbanded group's `client_group_id` is remembered. See [Creating a group once](#creating-a-group-once) |
| `messages.max_text_bytes`, `messages.max_custom_bytes` | `16384`, `32768` | Message size |
| `messages.max_mentions` | `50` | Different IDs one message mentions, in an [app](#apps) that does not set it |
| `attributes.max_count`, `.max_key_bytes`, `.max_value_bytes` | `16`, `64`, `512` | A conversation's [attributes](#attributes) |
| `streams.idle_timeout`, `streams.sweep` | `1m`, `5s` | How long a [stream](#streaming) lives without an append, and how often each replica looks for those past it |
| `streams.retention`, `streams.max_active` | `1h`, `4` | How long an ended stream stays readable, and active streams per sender per conversation |
| `streams.append_rate`, `streams.append_window` | `100`, `10s` | Appends per user, across replicas; 0 turns it off. Starting a stream counts against `limits.send_rate` |
| `search.enabled`, `search.timeout` | off, `3s` | [Searching](#searching), and how long one search may take |
| `search.interval`, `search.batch_size` | `10s`, `200` | How often each replica looks for messages not indexed yet, and how many it indexes in a transaction, up to 1,000 |
| `console.app` | none | The ward app that operators sign in to, which lark cannot serve. Without it, there is no [console API](#the-console) |
| `console.admin_roles`, `.settings_roles`, `.viewer_roles` | `lark.admin`, `lark.settings`, `lark.viewer` | Roles in that app that may act on groups, members and reports; change the settings of apps; and look. Neither of the first two includes the other |
| `console.cors_origins` | none | Origins whose pages may call the console API from a browser |
| `console.audit_retention` | `8760h` | How long the audit log is kept |
| `limits.send_rate`, `limits.send_window` | `20`, `10s` | Sends, edits, recalls and changes of reactions per user, across replicas. 0 turns it off. An [app](#apps) may set this, and each limit below but those of `uploads.<kind>`, for itself |
| `limits.typing_rate`, `limits.typing_window` | `30`, `10s` | Typing notices per user, across replicas; lark drops the rest before any lookup, and the call still succeeds. 0 turns it off |
| `limits.search_rate`, `limits.search_window` | `30`, `10s` | Searches per user, across replicas. 0 turns it off |
| `limits.report_rate`, `limits.report_window` | `10`, `1m` | Reports per user, across replicas. 0 turns it off |
| `uploads.<kind>.max_size`, `.content_types` | per kind | 20 MiB for images and audio, 100 MiB for files, 200 MiB for videos |
| `uploads.daily_count`, `uploads.daily_bytes` | `300`, `1073741824` | Uploads per user and day, in UTC, and their bytes, across replicas. 0 turns it off |
| `storage` | none | A [silo](https://github.com/luminyra/silo) bucket. Without one, uploads are off |
| `sync.margin`, `sync.retention` | `1m`, `720h` | See [Syncing](#syncing) |
| `users.on_delete` | `remove` | Or `anonymize`, which also deletes the user's streams |
| `users.machine_prefixes` | `["machine_"]` | The prefixes of the IDs of [machines](#agents-as-members), which get no push notifications |
| `ids.node` | `-1` | The snowflake node, 0 to 1023. `-1` leases a free one from the database. Leave 1023 to [`lark user delete`](#hearing-from-ward) |

### Moving apps out of the file

Up to v0.17.0 the apps and their rules were in the configuration file, which lark no longer takes. Write the new file: add `[secrets]`, and leave out `[[apps]]`, `[reactions]`, `[reports]`, `[filter]`, `push.hide_previews`, and of `[groups]` and `[messages]` what the [rules](#apps) have now. Keep a copy of the old file.

To keep the messages in a **v0.17.0** database, stop all replicas and back up the database and configuration. Point `psql` at lark's database and schema. Run the [one-time upgrade](scripts/upgrade-v0.17.0.sql) from the repository root before importing settings.

```sh
psql -X -v ON_ERROR_STOP=1 -f scripts/upgrade-v0.17.0.sql
```

The script checks the exact old migration and applies all changes in one transaction. Skip it for a new database or a database already upgraded. If you need to go back, stop lark and restore the backup and the old configuration together. Writes after the backup will be lost.

Import the apps and their rules once, into the new or upgraded database:

```sh
lark import old.toml -config lark.toml        # Says what it would move, and changes nothing
lark import old.toml -yes -config lark.toml   # Moves it, all or nothing
```

Run it with the environment that lark had: it reads the `LARK_` variables of these settings over the file, such as `LARK_FILTER_MODE`, and lists them, since they do nothing from then on. It refuses those that it cannot read, by name.

The admin keys of backends go on working; of these the list shows the ID in place of the end. What held for all apps becomes the rule of each. Run it where the word lists are: their files become one list. Names stay behind, since lark shows what ward calls an app.

## Operating lark

**Replicas.** Run several replicas behind any load balancer. They share the work in these ways:

- They answer pier's requests as one NATS queue group.
- A conversation's numbers come from its row: a send increments `max_seq` in its transaction, which locks the row until it commits. Concurrent sends to one conversation therefore take turns on every replica, commit in number order and leave no gap, since a send that rolls back gives its number back. Each user's change log is numbered the same way, from the user's row in `user_logs`.
- Each replica leases its own snowflake node from `id_nodes`.
- The send rate is counted in a JetStream stream.
- Every replica runs the outbox relays, and they share the events by conversation without sending one twice.

**Throughput.** Sends to one conversation are serialized by its row lock for as long as a send's transaction lasts, typically a few milliseconds, so a single conversation takes in the order of a few hundred messages a second, however many replicas run. Different conversations do not wait for each other. A change that reaches many users, such as adding members, locks their logs one after another in the order of their IDs.

**Search.** Indexing a message is part of its transaction. `TestSearchScale`, with 500,000 short messages in 1,000 conversations on a laptop shared with other work, measured these; they are a baseline, not a promise:

| | Median | 95th percentile |
| --- | --- | --- |
| Send, search off | 1.2 to 1.6 ms | 1.8 to 2.0 ms |
| Send, search on | 1.6 to 1.7 ms | 2.1 to 2.5 ms |
| Search 200 conversations, a rare word or none | 1.1 to 1.7 ms | 1.2 to 2.0 ms |
| Search 200 conversations, a word that a quarter of the messages have | 92 ms | 131 ms |
| Search one conversation of 50,000 messages | 0.8 to 2.4 ms | 1.4 to 2.8 ms |

The backlog of 500,000 messages took a minute to index without the rests: between batches, the background indexer rests as long as the last one took, up to `search.interval`, so it uses at most about half of one connection for each replica. A search reads every match in the caller's conversations to find the newest, so a frequent word in many long conversations is the slow case. The index `messages_terms` is written directly, without GIN's pending list, whose flushes would stall single sends.

**Database.** lark applies migrations at startup. Keep `0001_init.sql` as shipped in v0.19.0 and add later changes in new files. From v0.17.0, [upgrade the database and import the apps](#moving-apps-out-of-the-file) before startup.

**Connections.** A send takes one connection for its transaction, and each relay up to `delivery.concurrency`, `push.concurrency` or, with events on, `events.concurrency` more, so set `database.max_open_conns`, 20 by default, above them together plus the sends and reads a replica serves at once; lark refuses a pool no larger than the relays' share.

| Table | Holds |
| --- | --- |
| `apps`, `app_keys`, `app_push`, `app_filters` | [The apps](#apps), with their rules as JSON, the SHA-256 of their keys, their push settings with the secrets sealed, and their word lists |
| `settings_revision` | One row that every change of those counts up, for the replicas to see it |
| `conversations` | Each conversation with `max_seq`, `msg_count`, `member_count`, its last activity and its `attributes`, as JSON |
| `members` | Role, read position (`read_seq`, `read_count`), `join_seq`, muted, hidden, `silenced_until`, `cleared_through`, `pinned_at` and `marked_unread` |
| `client_groups` | The group made with each `client_group_id`, by app and creator, kept for `groups.client_id_retention` once it is disbanded |
| `direct_access` | Each app's decisions on pairs of users, by the pair's key, with the revision |
| `messages` | Keyed by conversation and `seq`, with the snowflake `id`, `client_msg_id` (unique per sender), `reply_to_seq`, `stream_id` and the content, mentions included, as JSON. With search on, `terms` are the words of the content |
| `reactions` | Each member's emoji on a message, keyed by conversation and `seq`; deleted when the message is recalled |
| `streams` | Each stream's text as its sender wrote it, `next_index`, state, expiry and, once finished, its message's `seq`; ended streams are deleted after `streams.retention` |
| `reports`, `report_users` | Members' reports of messages, and who sent those |
| `report_messages` | The copies of reported messages, deleted the app's `reportCopyRetentionSeconds` after the report was settled |
| `message_days`, `message_days_progress` | Messages per app and day, for the console's overview, and how far they are counted |
| `lark_audit*` | The console's audit log |
| `user_changes` | Each user's numbered change log, kept for `sync.retention` |
| `user_logs` | The newest number of each user's change log |
| `users` | Display names from ward's events |
| `notification_settings` | Each user's settings of push notifications, for those who set any |
| `id_nodes` | The snowflake node leases |
| `lark_delivery*`, `lark_push*`, `lark_events*` | The outboxes of frames, push notifications and events, kept for `delivery.retention`, `push.retention` and `events.retention` once relayed |

Member page tokens retain the join time and user ID, so paging can continue after the member leaves. Anonymizing a sender also removes their client message IDs. Attachment and avatar keys must be relative paths without empty or dot segments.

Push delivery fetches unread counts in batches of up to 1,000 users and runs up to eight recipient lookups and sends per notice. A failed target lookup is retried for that recipient only. The retry rechecks membership and mute settings. A notice that reached some recipients is never sent again as a whole: if the outbox cannot persist a retry, that retry is logged and given up. Only a notice that reached nobody is redelivered by the relay.

**Probes.** `/livez` and `/readyz` on `internal.addr`. Readiness needs PostgreSQL, and not NATS; see [Without NATS](#without-nats). The internal `GET /status` reports `identity_verification`. Missing gateway secrets produce a warning at startup and on every successful reload. Public Quay routes leave the client address unsigned, so the bearer token is used.

### Without NATS

lark starts and serves without NATS, and `/readyz` and its place in Consul do not depend on it: a failed check would also stop the requests over HTTP and gRPC, which need only PostgreSQL. While NATS is away:

| | |
| --- | --- |
| Reading, sending, syncing and everything else over HTTP and gRPC | Works |
| Requests over pier | None arrive: pier needs NATS itself |
| Frames to devices, and the push notifications that follow them | Wait in the outbox, in order, and go out within seconds of NATS coming back, however old they are |
| Typing notices | Are dropped; the call succeeds |
| lark's events | Wait in the outbox, for up to half a minute after NATS is back |
| ward's events | Wait in ward's stream for as long as it keeps them. Webhooks still work |
| Cached push tokens | A change that one replica hears of reaches the others once `ward.targets_ttl` has passed |
| Limits | Each replica counts on its own, so a user gets up to the limit from each |

lark connects when NATS comes, also for the first time, and opens its streams and subscriptions by itself. The log says `not connected to NATS yet`, `connected to NATS`, `disconnected from NATS` and `reconnected to NATS`, and the metric `messaging_client_connected{messaging_system="nats"}` is 1 or 0: alert on it, since devices hear nothing meanwhile. A wrong address or refused credentials look the same as an outage, with the reason in the log; `lark check` cannot tell.

**Metrics** (Prometheus on `/metrics`, or OTLP), along with the HTTP, gRPC, dove and database metrics of the libraries:

| Metric | Labels | Meaning |
| --- | --- | --- |
| `lark_messages_sent_total` | `kind`, `transport` | Messages sent, not counting retried sends |
| `lark_delivery_fanout` | `frame` | Users one delivery addressed; streams' frames are `delta` and `stream` |
| `lark_delivery_frames_total` | `frame`, `result` | Deliveries handed to the router |
| `lark_push_results_total` | `provider`, `status` | `sent`, `unregistered`, `retryable` or `failed` |
| `lark_push_skipped_total` | `reason` | `online`, `muted`, `machine`, `no_targets`, `expired` for a whole notification that waited longer than `push.max_wait`, or `stale` for one whose recipient left, muted or read the conversation meanwhile, or whose message was recalled or followed by another. `settings` for one whose recipient's own settings leave it out |
| `messaging_client_connected` | `messaging_system="nats"` | Whether lark is connected to NATS, 1 or 0 |
| `lark_sync_duration_seconds` | `transport`, `result` | Syncs |
| `lark_search_duration_seconds` | `transport`, `result` | Searches |
| `cache_requests_total` | `cache_name="push_targets"`, `cache_result` | Push token lookups, `hit` or `miss`; with `cache_loads_total`, `cache_evictions_total` and `cache_entries` ([otelmemo](https://github.com/luminyra/obs/tree/main/otelmemo)) |
| `resil_calls_total` | `resil_policy="send"`, `"append"` or `"search"`, `resil_outcome`, `resil_reason` | Send, stream append and search limit decisions, `success` or `rejected` with `limited` ([otelresil](https://github.com/luminyra/obs/tree/main/otelresil)) |
| `resil_store_errors_total` | `resil_policy="send"`, `"append"` or `"search"` | Failures of the limits' JetStream counters |
| `resil_retries_total` | `resil_policy` | Outbox retries, `delivery`, `push` or `events` |
| `writ_call_duration_seconds` | `writ_operation`, `writ_kind`, `error_type` | Commands, such as `chats.Send`, `chats.CreateGroup` or `chats.SetDirectAccess`, with their own spans ([otelwrit](https://github.com/luminyra/writ/tree/main/otelwrit)) |
| `go_*` | | Go runtime memory, allocations, goroutines, GC goal and limits |

**Logs.** JSON on standard output; with `telemetry.otlp_logs` and an endpoint, each record also goes to the collector, linked to its trace. Each command writes one record: at debug level when it succeeds, at info level when the caller's request is refused, with a `LARK_` error, and at error level when it fails otherwise.

**Restricting who may talk.** Before you turn `restrictedDirectAccess` on for an app that is in use, store the allowed pairs and check their revisions: an existing conversation says nothing of whether a pair may talk. The replicas follow within about a second of each other. Turning it off again lets every pair talk that the backend did not deny.

**Shutdown.** On `SIGTERM` lark stops taking requests, answers those it has, lets the relays finish their batch and gives back its snowflake node lease.

## Limitations

- Frames arrive right after the commit when the replica that committed forwards them. An event that another replica's relay forwards, such as one whose lane that relay held at the time, waits for its next poll, up to `delivery.interval`.
- With `ward.events.disabled` and no webhook, a push token that a device registers is used after at most `ward.targets_ttl`.
- One conversation's sends take turns on its row, which bounds the message rate of a single conversation; see [Operating lark](#operating-lark).
- Events tell nothing of a direct conversation whose other user ward deleted: hear ward's `user.deleted` for that.
- Mentions are IDs without positions in the text. lark checks only their form, so it does not know whether a mentioned ID is a ward user, and `users.on_delete: anonymize` clears a deleted user from the messages they sent, not from other messages that mention them. lark cannot list the messages that mention a user.
- A stream's deltas reach conversations up to `delivery.full_push_limit` members; in larger ones, devices hear that it started and ended and read its text with `GetStream`. Deltas are frames, at most once: a device that misses one sees the next index skip and reads the stream.
- Streams are text alone, and a stream's pieces are not events for other backends; its finished message is.
- Attributes are one level of strings, and `ListConversations` filters by one of them at a time, with an exact match.
- Search matches whole words, not parts of words outside the CJK scripts, has no operators, typo tolerance or ranking, and orders hits by time alone. It reads the first 64 KiB of a message's texts, up to 16,383 words or CJK characters, and the first 256 places of one word in a message. Traditional and simplified Chinese are different characters to it. It does not read inside attachments, or a custom message's `data`.
- Turning search off keeps the terms already indexed; an edit or a recall meanwhile removes them. Clear them with `UPDATE messages SET terms = NULL` to get the space back.
- A client that does not know the kind `REACTION` shows each event as a message it cannot display, so update clients before turning reactions on. Turning them off hides the reactions and keeps them, and the events posted so far stay in the conversation.
- Every change of a reaction takes a number and a row in `messages`, as an edit does, and its turn on the conversation's row. Reading counts the reactions of the page's messages row by row, so a message with thousands of reactions makes its page slower.
- Reactions are Unicode emoji alone, without custom pictures. An emoji newer than Unicode 17.0 is refused until lark's table, which `scripts/emoji.sh` writes, is updated. lark checks the form of a joined sequence, not whether fonts have a picture for it.
- A report cannot be withdrawn, and lark does not tell the reporter what became of it. An app that wants to can, on `report.settled`.
- Operators act on groups and reports alone: they cannot ban a user from an app, which is ward's to do, nor see the groups that were disbanded, but for the audit log's record of those that an operator disbanded.
- There is no history beyond PostgreSQL, and no end-to-end encryption.
- Clearing history hides it from the member's own reads; it does not delete messages, take back downloaded files or revoke presigned URLs before they expire.
- Mention counts in summaries scan the unread range of each conversation of the page through the primary key. A member who leaves tens of thousands of messages unread in many conversations makes the page slower; there is no mention index.
- `TestCapacityAroundFullPushLimit` measures groups of 199 to 500 members on one machine with an embedded NATS; it is a baseline, not a capacity promise.

## Development

lark needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself.

```sh
make check        # Formatting, module, vet, go fix and caskvet checks; race tests with at least 90% coverage
make integration  # Integration and end-to-end tests against a disposable PostgreSQL
make lint         # golangci-lint with .golangci.yml; needs golangci-lint v2, and is not part of check
make run          # Run lark with deploy/lark.local.toml, or CONFIG=<file>
make build        # bin/lark
make image        # The lark:dev image, built from the workspace root
make help         # Every target
```

The use cases live in `internal/application/chats`. Each one that writes is a writ command in a file of its own, such as `send_message.go`: an input that validates itself, a handler that runs in the transaction of its context and raises domain events with `writ.Raise`, and frames through `delivery.Events`, which raises them too, and the method of `Service` that the transports call. `commands.go` builds them all with the same layers. What operators do are commands there too, and `internal/application/console` holds what they read, whose store has no method that returns a message. `internal/adapter/feed` maps the domain events to the bodies of the [event](event) module; its golden test holds the subjects, headers and bodies byte for byte.

The end-to-end tests run lark in process against PostgreSQL and an embedded NATS server with JetStream. They answer requests as pier forwards them and receive the frames that pier's nodes would get. They cover groups, creating them once, marks of unread, recall and edit, reactions, search, streams, attributes, agents and ward's machines as members, sync, uploads, push notifications with fake APNs, FCM and WNS services, refusals, callers that pier and quay sign, ward's events and webhooks against a fake ward, mutual TLS with ward and with callers, lark's own events as a backend consumes them, reports and the console's API, and starting, serving and stopping without NATS.

## License

[MIT](LICENSE)
