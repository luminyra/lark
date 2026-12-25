# lark/event

What [lark](https://github.com/luminyra/lark) tells other backends of: the types and bodies of the events it publishes to NATS JetStream when its `events.enabled` is on.

```sh
go get github.com/luminyra/lark/event
```

The module depends on the standard library and [`dove/envelope`](https://github.com/luminyra/dove), which itself needs no other module, so any service can decode lark's events without lark's gRPC contract.

| Type | Data |
|---|---|
| `message.created` | `MessageData`: the conversation, `seq`, `messageId`, `senderId`, `kind`, `clientMsgId`, `createTime`, `mentions`, `mentionAll`, `replyToSeq`, `streamId` of a message that finished a stream and, unless lark leaves it out, `content` |
| `message.edited`, `message.recalled` | `MessageChangeData`: the conversation, the edit's or recall's own `seq` and `messageId`, `actorId`, `targetSeq`, `time`, and an edit's new text in `content` and new `mentions` and `mentionAll` |
| `message.reaction_added`, `message.reaction_removed` | `ReactionData`: the conversation, the reaction event's own `seq` and `messageId`, `actorId`, `targetSeq`, `count`, how many members have the emoji on the message now, `time` and, unless lark leaves it out, `emoji` |
| `members.added`, `members.removed`, `members.role_changed` | `MembersData`: the conversation, `seq`, `messageId`, `actorId`, `userIds`, `reason` (`left` or `removed`), `role` |
| `conversation.created`, `conversation.updated`, `conversation.disbanded` | `ConversationData`: the conversation, `actorId`, `name`, `avatarKey`, `memberIds` of a new one, `attributes` of a new group whose backend made it with some, and `seq` and `messageId` where a System message tells it |
| `conversation.attributes_changed` | `ConversationData`: the conversation, `attributes`, every attribute after the app's backend changed them, `seq` and `messageId` |
| `report.created`, `report.settled` | `ReportData`: the conversation, `reportId`, `kind`, `reporterId`, `userIds`, who sent the messages, `messageCount`, `time` and, once settled, `outcome` (`dismissed` or `upheld`), `recalledCount` and `silencedIds`. Never what the messages, the note or the operator's reason say |

Each data embeds `Conversation`: `appId`, `conversationId` and `conversationType`, `direct` or `group`. Snowflakes and seqs are `int64` in Go and decimal strings in JSON.

**Mentions and replies.** `mentions` lists the IDs of the users, or agents, that a message addresses, without repeats; lark does not check that they are members. `mentionAll` addresses every member of a group, and `replyToSeq` is the seq of the earlier message the message answers. All three are left out when empty and sent even when lark leaves `content` out, so route on them instead of parsing `@name` out of the text: `MessageData.Mentioned(id)` reports whether a message addresses an ID, directly or with everyone. An edit's `mentions` and `mentionAll` replace those the message had, so an edit without them leaves it mentioning no one. lark v0.7.0 and later send them; bodies of earlier versions decode with them empty.

`Message[D]` is the body: `type`, `timestamp` and `data`. Its `ID` is not in the body: it is the dove message ID, the `Dove-Id` header, the same however often lark publishes the event, so drop one you have handled. lark may add types; acknowledge and ignore those you do not know.

**Handling.** `Handlers` holds a function per family of types, and `Handlers.Handle(ctx, id, body)` gives the event to the right one; a nil function drops its events. A body that is not an event fails with an error matching `ErrMalformed`, which a dove consumer should mark `dove.Permanent`. `Decode[D](id, body)` and `TypeOf(body)` decode by hand.

**NATS.** lark publishes each event on `Subject(prefix, app, type)`, `<prefix>.<app>.<type>`, with `DefaultSubjectPrefix` `lark.events`, such as `lark.events.<app>.message.created`. `Subjects(prefix, app)` is the filter of every event of an app, `lark.events.<app>.>`, or of every app when `app` is empty. The headers `HeaderType` (`Lark-Event-Type`), `HeaderApp` (`Lark-App-Id`) and `HeaderConversation` (`Lark-Conversation-Id`) carry the type, the app and the conversation. lark's README, under "Telling other backends", shows a dove consumer that deduplicates.

**Patterns.** `Type.Matches(pattern)` and `Type.MatchesAny(patterns)` take a type, a prefix ending in `*` such as `message.*`, or `*`; no pattern takes every type. `Types` lists the types lark sends.
