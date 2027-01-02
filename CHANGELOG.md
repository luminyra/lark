# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- console: `/console/mcp` serves the console's API as MCP tools, for an AI that works as the operator who signed it in: every method of `lark.admin.v1.AdminService`, with the operator's own token, roles and audit log. The audit log names the MCP client. It is on where the console is.

### Fixed

- The connection of a request refused for its token closes at once, without waiting for the rest of the body.

### Dependencies

- Requires `dock v0.3.2-0.20270102174245-3353e4b0f7b3` and `dock/prototools v0.0.0-20270102154130-1453c1c01ab1`.

## [0.25.0, sdk/go 0.3.0, sdk/kotlin 0.4.0, sdk/swift 0.3.0, sdk/typescript 0.3.0] - 2027-01-01

Released as `v0.25.0`, `sdk/go/v0.3.0`, `sdk/kotlin/v0.4.0`, `sdk/swift/v0.3.0` and `sdk/typescript/v0.3.0`.

### Added

- **Notification settings of each user.** `GetNotificationSettings` and `UpdateNotificationSettings`, `GET` and `PUT /v1/notificationSettings` and commands `0x0001002a` and `0x0001002b` over pier, hold which messages a user is notified of, what a notification shows, whether it makes a sound, whether machines' messages count and the language of lark's words, of which it has Chinese, English and Japanese. The level `MENTIONS` counts a group whose other members are all machines, such as a user with their agents, as a direct conversation. Who never set any is notified of the same messages as before. The Go client has them as `NotificationSettings` and `UpdateNotificationSettings`, the others as `getNotificationSettings` and `updateNotificationSettings`. Migration `0003_notification_settings.sql` adds their table.
- `push.texts.sent` and `push.texts.mention`. An earlier version does not start with them in its file: take them out before going back to one.
- `lark_push_skipped_total` has the reason `settings`.

### Changed

- Notifications of attachments say the kind and then the name of a file, or the caption of another, as in `[File] report.pdf`. Before, a caption stood alone and a file's name was not shown.
- Notifications of a message that mentions the recipient begin with `push.texts.mention`.
- Notifications no longer show the ID of a sender whose name lark does not know: they go without one.

### Dependencies

- lark and sdk/go require `lark/api v0.9.0`.

## [api 0.9.0] - 2027-01-01

Released as `api/v0.9.0`.

### Added

- [`api`](https://github.com/luminyra/lark/compare/api/v0.8.0...api/v0.9.0): `NotificationSettings`, and `ChatService.GetNotificationSettings` and `UpdateNotificationSettings` with the commands `COMMAND_GET_NOTIFICATION_SETTINGS` and `COMMAND_UPDATE_NOTIFICATION_SETTINGS`. Servers before `v0.25.0` do not know them.

## [0.24.0, sdk/go 0.2.0, sdk/kotlin 0.3.0, sdk/swift 0.2.0, sdk/typescript 0.2.0] - 2027-01-01

Released as `v0.24.0`, `sdk/go/v0.2.0`, `sdk/kotlin/v0.3.0`, `sdk/swift/v0.2.0` and `sdk/typescript/v0.2.0`.

### Added

- **Limits that each app sets.** `AppRules.limits` has the rates of sends, typing notices, searches and reports, the uploads of a user a day and their bytes, and the users that one message mentions. What an app leaves out goes by `limits`, `uploads` and `messages.max_mentions` of the configuration as before, which `AppSettings.default_limits` shows, and no database changes. An earlier version does not know them, and drops them from an app whose rules are saved with it.
- `GetRules`, `GET /v1/rules` and command `0x00010029` over pier, gives signed-in users the rules of their app that clients need, such as how long a message may be edited and recalled, with the limits of messages and uploads. The change of a rule shows in it at once. The Go client has it as `Rules`, the others as `getRules`.

### Dependencies

- lark and sdk/go require `lark/api v0.8.0`.

## [api 0.8.0] - 2027-01-01

Released as `api/v0.8.0`.

### Added

- [`api`](https://github.com/luminyra/lark/compare/api/v0.7.1...api/v0.8.0): `AppRules.limits` and `AppSettings.default_limits`, and `ChatService.GetRules` with the command `COMMAND_GET_RULES`. Servers before `v0.24.0` do not know them.

## [0.23.1] - 2027-01-01

Released as `v0.23.1`.

### Fixed

- Settling a report with a silence no longer shortens one that ends later: the member stays silenced until the later time.

## [0.23.0] - 2026-12-31

Released as `v0.23.0`.

### Dependencies

- Require `silo v0.3.0`.

### Added

- `storage.public_url` is the bucket's address at a gateway, for storage that clients do not reach. The addresses of attachments lead there and stay signed for `storage.endpoint`.

## [sdk/typescript 0.1.1] - 2026-12-31

Released as `sdk/typescript/v0.1.1`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/lark`.

## [0.22.0] - 2026-12-31

Released as `v0.22.0`.

### Upgrading

- With `storage`, lark must reach the bucket itself, and its credentials must also allow it to delete and list. Presigning alone needed neither.
- A migration adds the tables `upload_quotas` and `upload_claims`. Stop the replicas of an older version first: they would send messages whose files are not in place.

### Added

- `uploads.daily_count` and `uploads.daily_bytes` bound what a user uploads a day, 300 files and 1 GiB by default. Beyond that `CreateUpload` fails with `LARK_UPLOAD_LIMIT`.

### Changed

- A message, or a group's picture, can only name a file that was uploaded, and fails with `LARK_INVALID_ARGUMENT` before.
- `CreateUpload` refuses content types with parameters, such as `audio/webm;codecs=opus`: send `audio/webm`.

### Fixed

- A file stays as it was when a message first named it, also while the address of its upload still works.
- Uploads that nothing names are deleted after 7 days.
- `CreateUpload` refuses files that can run script in a browser, such as HTML and SVG, whatever the configuration. Downloads name the type of the response and have a browser save everything but images, sounds and videos.
- A request that names more than 100,000 users, to create a group or add members, is refused with `LARK_INVALID_ARGUMENT`, and long lists of users no longer take time that grows with their square.

### Dependencies

- Requires `tick v0.4.2`.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` is a Ktor `HttpClient` instead of an `OkHttpClient`, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), and Android needs API 26.

## [0.21.0] - 2026-12-31

Released as `v0.21.0`.

### Dependencies

- Require `dove v0.7.0`, `pier/api v0.1.2`, `pier/sdk v0.3.0`, `ward/api v0.11.1`, `ward/sdk v0.15.0`.

### Added

- An app that ward deleted without lark hearing of it goes too, once ward left it out of its answers for a day of hourly checks. Nothing is removed while ward does not answer, or when most apps are missing.

### Changed

- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one.

### Fixed

- clients: A response with an enum value newer than the client no longer fails in Swift or loses the value in Kotlin. Swift has `.unknown(String)`, so a `switch` needs a `default`. Kotlin enums are value classes with the same constants, whose `name` is what the server sent: `entries` and `valueOf` are gone, and a `when` needs an `else`.
- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [sdk 0.8.0] - 2026-12-31

Released as `sdk/v0.8.0`.

### Added

- sdk: `sdk/admin` calls lark's operator API from a trusted backend, with the operator's Ward access token on each call through `AsOperator`.

## [0.20.2] - 2026-12-30

Released as `v0.20.2`.

### Changed

- Use shared Consul configuration, operator identity checks, admin CORS and unary RPC middleware selection.

## [0.20.1, api 0.7.1, sdk 0.7.1] - 2026-12-29

Released as `v0.20.1`, `api/v0.7.1`, `sdk/v0.7.1`.

### Dependencies

- [`lark`](https://github.com/luminyra/lark/compare/v0.20.0...v0.20.1) updates its Go module dependencies, including `beam v0.4.1`, `memo v0.9.4`, `mint v0.2.1`, `obs/otelcask v0.1.6`.
- [`api`](https://github.com/luminyra/lark/compare/api/v0.7.0...api/v0.7.1) updates its Go module dependencies, including `trans/rest v0.7.1`.
- [`sdk`](https://github.com/luminyra/lark/compare/sdk/v0.7.0...sdk/v0.7.1) updates its Go module dependencies, including `seal v0.11.0`.

## [0.20.0] - 2026-12-28

Released as `v0.20.0`.

### Added

- A [one-time database upgrade](scripts/upgrade-v0.17.0.sql) keeps conversations and messages from v0.17.0. [Run it before importing the apps](README.md#moving-apps-out-of-the-file).
- **When ward deletes an app, lark deletes everything of it**: its settings and keys at once, and then its conversations, messages, reports and change logs, but not its attachments in the bucket. It hears of it over NATS, through a new durable consumer, `<ward.events.group>-apps` on `ward.events.*.app.>`, or by a webhook of ward's configuration, and needs a ward that sends `app.deleted`. NATS permissions that name lark's consumers need the new one. No configuration or database change is needed; apps deleted before are not found by it.

### Changed

- The standalone `web/` directory has been removed. Use the [lark management pages in Deck](https://github.com/luminyra/deck/tree/main/modules/lark).

## [0.19.0] - 2026-12-27

Released as `v0.19.0`.

### Changed

- Web console: the settings of an app are called App settings, and stand in the order that every console has: its status, what the service does for it, its webhook, the keys for its backends, its key at ward, and deleting it. An app is set up rather than added, as it is made at ward.
- Web console: a report, a group, a user, the word list and push open in a dialog over the list, each with an address of its own. The list keeps its filters and its place. What was typed there and not saved is asked about before it is lost.

## [0.18.0] - 2026-12-27

Released as `v0.18.0`.

This version needs a new database: `0001_init.sql` changed in place, and a database of an earlier version fails cask's checksum check. `lark import` moves the apps of the old configuration file into it.

### Changed

- **Breaking:** the apps are in the database, and operators change them through `lark.admin.v1.AdminService` while lark runs. The configuration refuses `[[apps]]`, `[reactions]`, `[reports]`, `[filter]`, `push.hide_previews`, `groups.max_members`, `.members_can_add`, `.members_can_mention_all` and `.read_receipts`, and `messages.recall_window`, `.edit_window`, `.moderators_recall` and `.strict_mentions`, and requires `[secrets]`, with a key from `lark keygen`. Move them with `lark import old.toml -yes -config lark.toml`. What held for all apps is a rule of each now. lark shows the names and icons that ward has of the apps.
- **Breaking:** an app has one word list, which is in the database, in place of files that lark read again. `lark import` makes one of them.
- **Breaking:** `lark admin-key` is gone: operators make the keys of backends with `CreateAppKey`, and revoke them with `RevokeAppKey`. Keys from before go on working once imported.
- A push notification that goes out a minute or more after its message tells of the message as it is then. It is dropped for who has read it, when the message was recalled, and, unless it mentions the recipient, when a later message is in the conversation.
- lark calls push services only at public addresses, which it checks when it connects, unless `push.allow_networks` lists the network.
- `ListApps` lists the apps by ID, those that are turned off among them, with their icons.
- An `rk_` key of an app reads push tokens too; with one, lark does not tell ward of tokens that no longer work.
- **Breaking:** event bodies name their times `createTime`, of a message, and `time`, of everything else, before `createdAt` and `at`, and in the event module the fields are `CreateTime` and `Time`. Replace lark and what reads its events together.
- **Breaking:** lark reads ward's events on `ward.events.*.user.>` and `ward.events.*.session.>`, as a ward that puts the app in its subjects publishes them, through two new durable consumers. To miss none of its events: replace ward first; wait until ward has sent all it had staged before (`SELECT count(*) FROM event_outbox WHERE sent IS NULL AND dead IS NULL` in ward's database was 0 once since the new ward started); let the old lark handle what waits on its old durables; and replace lark then, within the time that ward's stream keeps events, 7 days by default. The new durable of the user events begins at the start of the stream. Delete the old ones, whose filters are `ward.events.user.>` and `ward.events.session.>`, afterwards. That of the session events begins with what comes after lark has started, so a push token that changed between the two replacements may still be used until `ward.targets_ttl` has passed.
- lark no longer needs NATS to start or to be ready. While NATS is away it stays in Consul and serves HTTP and gRPC; frames, push notifications and events wait in the outboxes, typing notices are dropped, and each replica limits on its own. It catches up by itself, also when the stream of the limits was deleted. A wrong address or refused credentials no longer stop the start: the log and `messaging_client_connected` say so. See [Without NATS](README.md#without-nats).
- An app ID may have a dot, `*` or `>` with events on: the app is one token of the subject, with such a byte as `%XX`.

### Added

- **Limits on groups, which each app sets.** `AppRules.group_rates` bounds how many groups a user makes in ten minutes, 10 by default, and how many people they add, 200; zero is no limit. Beyond them calls fail with `LARK_RATE_LIMITED`. An app from before has the default. The app's backends have no limit.
- `ListStreams` has pages: `page_token` and `next_page_token`.
- The access token of a session that ward ended, or of a user or machine that it disabled or deleted, is refused at once, instead of working on until it expires, up to 15 minutes. lark remembers them for `ward.token_ttl`, over a consumer of its own of each replica on ward's stream, `<ward.events.group>-ended-<ward.events.replica>`, which it makes anew at each start: NATS permissions that name lark's consumers have to allow `CONSUMER.CREATE`, `DELETE`, `INFO` and `MSG.NEXT` of this one too.
- `lark.admin.v1.AdminService` adds, changes, turns off and deletes apps: `CreateApp`, `GetApp`, `UpdateApp`, `DeleteApp`, `SetWardKey`, `ListAppKeys`, `CreateAppKey`, `RevokeAppKey`, `GetPush`, `SavePush`, `DeletePush`, `GetWordList` and `SaveWordList`. Changing needs a role of its own, `console.settings_roles`, `lark.settings` by default, which neither includes `lark.admin` nor is part of it; every operator may read. A change holds for every replica within about a second. Secrets are sealed in the database and never shown, and the audit log has the names of what was changed.
- `lark import` and `lark keygen`. The import reads the `LARK_` variables of what moved too, and replaces `${VAR}` in the old file, as lark did. It refuses variables that it cannot read, by name.
- `push.max_wait`, an hour by default: while the push settings of an app cannot be used, its notifications wait that long after their messages, and go out once an operator has repaired them. `GetPush` says that they wait, and why.
- `lark user delete APP [ID...] [-yes]` finds the users and machines whom ward deleted without lark hearing of it, and with `-yes` deletes what lark keeps of them, as the event would have. It asks ward with the app's ward key.
- `Events.AppID` of the SDK: a receiver that serves one app names it, and events of any other are logged and dropped.
- The metric `messaging_client_connected`, whether lark is connected to NATS.
- `[identity]`: with it, both listeners serve mutual TLS with lark's seal/workload identity and learn the calling service, `callers` limits which services may call, and lark calls ward and reads its keys with its certificate, adding a service token when it has a secret. `ward.insecure` cannot go with it, and `auth.jwks_url` must name ward itself. Without the section nothing changes. See [Between services](README.md#between-services).
- `data.userId` in every event: who did what it tells of, under the name that all services' events share. It is absent when the app's backend did it. `senderId` and `actorId` stay.
- `ReportMessages`, over pier (`0x00010028`), gRPC and HTTP (`:report`), reports up to 20 messages of a conversation to the operators of lark, with a kind of the app's and a note. Off by default; operators turn it on for an app. A report keeps a copy of the messages until 90 days, or what the app's rules say, after it was settled. `limits.report_rate` bounds reports per user. See [Reporting messages](README.md#reporting-messages).
- `[console]` and `lark.admin.v1.AdminService`: the API of a web console for lark's operators, over HTTP under `/v1/admin` and gRPC, off while `console.app` is empty. Operators sign in to a ward app of their own with the role `lark.viewer` or `lark.admin`; they look through groups, users and reports, silence and remove members, silence and disband groups, and settle reports, each change with a reason and a record in the audit log. They cannot read messages, except those that were reported. Reports are listed the newest first, or by `order` those that wait longest. `lark.chat.v1.AdminService`, for the apps' backends, stays as it is. See [The console](README.md#the-console).
- `web/`, a console for operators over that API, in English and Simplified Chinese: a queue of reports, those that wait longest first, whose messages an administrator opens, which is recorded, and settles; groups with their members, silences and disbanding; what lark knows of a user; an overview; the audit log; and the settings of apps: adding, turning off and deleting them, their rules, word list, push services, key at ward and the keys of their backends, for the role `lark.settings`. It is a static site, or an nginx image, deployed apart from lark: list its address in `console.cors_origins`, or serve both from one origin. `LARK_FILES` of the image names where the pictures of reported messages come from. deck can embed it. See [web/README.md](web/README.md).
- The events `report.created` and `report.settled`, with the new `event.ReportData` and `event.Handlers.Report`. They say nothing of what was written.
- sdk: `Client.ReportMessages`.

### Fixed

- An answer no longer grows beyond what a WebSocket connection of pier carries, 64 KiB: a page of messages, conversations, changes, members, reactions, search hits or streams ends after about 60,000 bytes, whatever size was asked for, and says that there is more. A few long messages ended the connection of whoever read them, again and again.
- A request over HTTP with a body is checked for its caller before the body is read, and a body may take `http.body_timeout`, 10 seconds, instead of 30. Anyone without a token could hold a connection for that long.
- An update of a user that bears the same time as their deletion no longer brings the name of the deleted user back.
- lark hears of ward's machines through a third durable consumer, `<ward.events.group>-machines`, or the same webhook: a deleted machine leaves its conversations and the reports as a deleted user does, and notifications of a machine's messages show its display name instead of its ID. A webhook of ward's for lark has to take the `machine.*` events too.
- After a restart of PostgreSQL the first requests no longer fail with an internal error: lark does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.

### Security

- An error about the configuration no longer quotes a value that is malformed or lacks its quotation marks, which may be a secret, and one about `nats.url` does not quote the address, which may hold a password. `nats.url` and the hashes of admin keys are marked as secrets, so that a log of the configuration would hide them.
- **Breaking:** `telemetry.otlp_endpoint` must be `host:port` or a gRPC target such as `dns:///collector:4317`; one with `http://`, `https://` or a password is refused at the start, without quoting it. A `nats.url` needs a scheme or a port, as in `nats://nats` or `nats:4222`: a password in its place was looked up as the name of a server, and the log told it.
- `lark check` finds a malformed `nats.url`, such as a host name alone, and so does the start, before it connects to anything. Until now only the attempt to connect did.

## [sdk 0.7.0] - 2026-12-27

Released as `sdk/v0.7.0`.

### Added

- sdk: `Client.ReportMessages`.

### Changed

- sdk: requires api v0.7.0, event v0.5.0 and dove/envelope v0.2.0.

## [event 0.5.0, api 0.7.0] - 2026-12-27

Released as `event/v0.5.0`, `api/v0.7.0`.

### Added

- event: `ReportCreated` and `ReportSettled` with `ReportData`, and `userId` in the data of every event.
- api: `lark.admin.v1.AdminService`, for the operators of lark, and `ReportMessages`.

### Changed

- **Breaking:** event: the times are `CreateTime` (`createTime`) of a message, before `CreatedAt`, and `Time` (`time`) of everything else, before `At`.
- event: requires dove/envelope v0.2.0.

## [0.17.0] - 2026-12-24

Released as `v0.17.0`.

### Added

- `CreateGroup` takes a `client_group_id`, the client's own ID of the group, which makes it idempotent as `client_msg_id` makes sending: the same caller creating with the same ID, at once or later and on any replica, gets the first group as it is now. A caller who left it gets `LARK_NOT_MEMBER`, and a disbanded one answers the new error `LARK_GROUP_DISBANDED` for the new setting `groups.client_id_retention`, `720h` by default. Without the ID, each call makes a group, as before.
- `AdminService.CreateGroup` makes a group for a user with its members and attributes in one transaction, so that no group is left without its attributes, and once for each `client_group_id` of the app's backends. The `CREATED` system message and the `conversation.created` event carry the attributes of such a group.
- `MarkUnread`, over pier (`0x00010026`), gRPC and HTTP (`:markUnread`), marks a conversation unread for the caller on all their devices, with the new change `MARKED_UNREAD` and `Membership.marked_unread`. The next `MarkRead`, also one that moves nothing, or message of the caller ends it, with a `READ` change. It moves no read position and sends no receipt; in the badge, a marked conversation without unread messages counts as one.
- `UnhideConversation`, over pier (`0x00010027`), gRPC and HTTP (`:unhide`), puts a conversation that the caller hid back on their list, on all their devices, with the new change `UNHIDDEN`. Until now only the next message did.
- **Breaking:** `0001_init` changes in place: `members` gains `marked_unread`, and there is a new table `client_groups`. A database made by an earlier version fails cask's checksum check: recreate it, or stop lark, back the database up and run this on the database of v0.16.0, before the new version starts:

  ```sql
  ALTER TABLE members ADD COLUMN marked_unread BOOLEAN NOT NULL DEFAULT false;
  CREATE TABLE client_groups (
      app_id          TEXT NOT NULL,
      creator_id      TEXT NOT NULL,
      client_group_id TEXT NOT NULL,
      conversation_id BIGINT NOT NULL,
      disbanded_at    TIMESTAMPTZ NULL,
      PRIMARY KEY (app_id, creator_id, client_group_id)
  );
  CREATE INDEX client_groups_conversation ON client_groups (conversation_id);
  CREATE INDEX client_groups_disbanded ON client_groups (disbanded_at) WHERE disbanded_at IS NOT NULL;
  UPDATE cask_migrations SET checksum = '74f5c3fbe7042a5900257217dd7b207e6d374ceb566cc08d084796507c3efda3' WHERE version = 1;
  ```

## [sdk 0.6.0] - 2026-12-24

Released as `sdk/v0.6.0`.

### Added

- sdk: `Client.CreateGroup`, `Client.CreateGroupFor` and `Client.MarkUnread`.

### Changed

- sdk: requires lark/api v0.6.0, lark/event v0.4.1 and trans/rpc v0.8.1.

## [event 0.4.1, api 0.6.0] - 2026-12-24

Released as `event/v0.4.1`, `api/v0.6.0`.

### Added

- event: `ConversationData.Attributes` is also set in `conversation.created`, for a group that the app's backend made with attributes.
- api: `AdminService.CreateGroup`, `ChatService.MarkUnread`, `CreateGroupRequest.client_group_id`, `Membership.marked_unread`, `CHANGE_TYPE_MARKED_UNREAD`, `ChatService.UnhideConversation` and `CHANGE_TYPE_UNHIDDEN`.

## [0.16.0] - 2026-12-23

Released as `v0.16.0`.

### Added

- Message search, off until `search.enabled` is set. `SearchMessages`, over pier (`0x00010022`), gRPC and HTTP, finds messages by their words among those the caller may read, in all their conversations or one, filtered by sender, kind and time, the newest first, with page tokens and highlighted positions. Chinese, Japanese and Korean need no dictionary. New settings `search.enabled`, `search.timeout`, `search.interval`, `search.batch_size`, `limits.search_rate` and `limits.search_window`; new errors `LARK_SEARCH_UNAVAILABLE` and `LARK_SEARCH_TOO_BROAD`; new metric `lark_search_duration_seconds`.
- Emoji reactions, off until `reactions.enabled` is set. `AddReaction`, `RemoveReaction` and `ListReactions`, over pier (`0x00010023` to `0x00010025`), gRPC and HTTP. Each change is a numbered event of the new kind `REACTION`, delivered and synced as edits are, and `PullMessages` and `SearchMessages` return each message's `reactions` with their counts and the caller's own. Turn them on once every client knows the new kind. New settings `reactions.enabled`, `reactions.max_per_user` and `reactions.max_emojis`; new errors `LARK_REACTIONS_UNAVAILABLE`, `LARK_NOT_REACTABLE` and `LARK_TOO_MANY_REACTIONS`.
- **Breaking:** `0001_init` changes in place: `messages` gains `terms` and two indexes, `members` gains an index, and there is a new table `reactions`. A database made by an earlier version fails cask's checksum check: recreate it, or stop lark, back the database up and run this on the database of v0.15.3, before the new version starts:

  ```sql
  ALTER TABLE messages ADD COLUMN terms TSVECTOR NULL;
  CREATE INDEX messages_terms ON messages USING gin (terms) WITH (fastupdate = off) WHERE terms IS NOT NULL;
  CREATE INDEX messages_unindexed ON messages (id) WHERE terms IS NULL AND NOT recalled AND kind BETWEEN 1 AND 6;
  CREATE INDEX members_joined ON members (conversation_id, joined_at, user_id);
  CREATE TABLE reactions (
      id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
      conversation_id BIGINT NOT NULL,
      seq             BIGINT NOT NULL,
      user_id         TEXT NOT NULL,
      emoji           TEXT NOT NULL,
      created_at      TIMESTAMPTZ NOT NULL,
      FOREIGN KEY (conversation_id, seq) REFERENCES messages (conversation_id, seq) ON DELETE CASCADE
  );
  CREATE INDEX reactions_message ON reactions (conversation_id, seq, id);
  CREATE UNIQUE INDEX reactions_once ON reactions (conversation_id, seq, user_id, emoji) WHERE user_id <> '';
  UPDATE cask_migrations SET checksum = 'bd643ded57cca9f81df23ad02170ff0f1c3606872aae10e206f3bfdb5ae7c183' WHERE version = 1;
  ```

### Changed

- `ListMembers` reads a page of a large group from an index, in the order members joined, instead of reading and sorting every member. In a group of 100,000 members, the query for a page of 100 takes about 0.02 ms instead of 15 or more.
- A push notification counts unread messages only for the members it reaches: those without a device to notify, or with the app in the foreground, cost no count. In a group of 1,000 members with 100 conversations each, of whom a tenth are reachable, the queries and sends of a message take about 5 ms instead of 22.
- Housekeeping and the sweep of idle streams run at multiples of `sync.housekeeping` and `streams.sweep`, such as on the hour, on every replica at the same moment, instead of counting from each start. A failure is logged as `scheduled job failed`, at error level, with the job's name.
- The consumers of ward's events log their failures with `source`, `"ward events"`, and `subject`, in the words of dove, and stop within `lifecycle.shutdown_timeout`. They stopped after at most 10 seconds each.
- An invalid setting under `apps[].push` or `auth.jwks` is reported on its own, by its full name, such as `apps[0].push.apns.key_id`.

### Fixed

- lark creates its events stream again when the stream is deleted while lark runs. Events stayed in the outbox until a restart.

## [sdk 0.5.0] - 2026-12-23

Released as `sdk/v0.5.0`.

### Added

- sdk: `Client.Search` walks the hits of a search. `Client.React` and `Client.Unreact` add and remove a reaction, and `Client.Reactions` walks who reacted.

### Changed

- sdk: requires lark/api v0.5.0 and lark/event v0.4.0.

### Fixed

- sdk: `AsUser` replaces an authorization the context already carries. It added a second one, which lark refuses.

## [event 0.4.0, api 0.5.0] - 2026-12-23

Released as `event/v0.4.0`, `api/v0.5.0`.

### Added

- event: `message.reaction_added` and `message.reaction_removed`, with `ReactionData` and `Handlers.Reaction`.
- api: `SearchMessages`, `AddReaction`, `RemoveReaction` and `ListReactions` of `ChatService`, with their messages.

### Changed

- event: the types and functions that every event package shares come from `github.com/luminyra/dove/envelope`, now the module's only dependency. The bodies, subjects and names are the same. `Type` and `Message` are aliases, so methods cannot be declared on them, and the text of `ErrMalformed` no longer starts with `lark/event: `.

## [0.15.3] - 2026-12-22

Released as `v0.15.3`.

### Fixed

- An event of ward's that cannot be handled, as while the database is down, is redelivered until it is, up to five minutes apart. It was dropped after 10 deliveries, so an outage could leave a deleted user's messages or an old name in place.
- A late event no longer overwrites a user's newer name or brings back a deleted user.
- lark subscribes again when ward's stream or a consumer is deleted, instead of ending the process.

## [0.15.2] - 2026-12-22

Released as `v0.15.2`.

### Changed

- The `http.server.*` metrics no longer carry `server.address` and `server.port`, which came from the client's `Host` header: update dashboards and alert rules that use them (obs/telemetry v0.9.0).
- Requires seal v0.9.2.

### Fixed

- A client's key that is not valid UTF-8 or holds a NUL no longer trips the shared rate limits' store breaker for everyone, and a call that gives up waiting no longer lets more than the burst through (resil v0.7.2).
- A NATS connection survives refused credentials, such as during a rotation, instead of closing for good. Consumers whose durable or stream was deleted stop with an error, which ends lark so that it subscribes again on restart, instead of idling unnoticed (dove/nats v0.7.3).

## [sdk 0.4.2] - 2026-12-22

Released as `sdk/v0.4.2`.

### Security

- sdk: requires seal v0.9.2, which rejects a replayed HMAC-signed request whose body was held back past the skew window.

## [0.15.1] - 2026-12-21

Released as `v0.15.1`.

### Changed

- Frames reach devices through pier's SDK, pier/sdk v0.2.1, which opens pier's routes bucket read-only instead of creating it with lark's own settings: lark no longer resets the replicas pier chose for the bucket, and its NATS user no longer needs to manage the bucket's stream. lark starts without the bucket; until a pier node has created it, deliveries fail and the delivery relay retries them, and typing notices are dropped.
- Dependencies are updated to their latest releases. ward's webhook secrets must decode to at least 16 bytes (hail v0.9.1 through ward/sdk v0.8.1). NATS metrics carry `messaging.destination.template` instead of `messaging.destination.name` (obs/oteldove v0.3.0); update dashboards and alerts that filter on the old attribute.

### Fixed

- Updating a row with `updated` or `version` in the set is refused instead of corrupting optimistic locking (cask v0.7.0).
- Outbox: on budget exhaustion only the first failure counts, and the publisher's timeout stays under half the lease (dove/outbox v0.5.1); invalid NATS header keys fail permanently (dove/nats v0.7.2).
- Access tokens: a JWKS fetch that runs out of time reports the keys as unavailable (503), and a duplicate `kid` sets aside only that key (seal v0.9.1).
- Consul configuration: at least one second passes between blocking queries, and a key over 1 MiB is rejected (conf/consul v0.5.2).
- A panicking cache weigher or error hook is handled like a loader panic or logged (memo v0.9.2).
- Storage buckets with dots in their names use path-style requests over HTTPS (silo v0.2.1).
- A service component starts at most once (srv v0.8.2).

## [sdk 0.4.1] - 2026-12-21

Released as `sdk/v0.4.1`.

### Changed

- sdk requires api v0.4.1, seal v0.9.1 and trans/rpc v0.7.1.

## [api 0.4.1] - 2026-12-21

Released as `api/v0.4.1`.

### Changed

- api requires trans/rest v0.6.1.

## [0.15.0] - 2026-12-20

Released as `v0.15.0`.

### Added

- `limits.typing_rate` and `limits.typing_window`, `30` per `10s` by default: typing notices per user, counted across replicas like sends. lark drops the notices beyond it before any database lookup, and the call still succeeds. Each notice used to cost three queries and a fan-out to up to `full_push_limit` members, unbounded.
- `lark_push_skipped_total` counts `stale`: a push retry whose recipient left or muted the conversation, or cleared past the message, before it went out.

### Changed

- A push retry to a token reads the recipient's membership again before it goes out, and sends their badge as it is then. Retries staged by an earlier version go out as before.
- `SendMessage` and `StartStream` validate their input before counting it against `limits.send_rate`, as edits and recalls do: an invalid request no longer costs the caller a send.
- Spans of the use cases keep their status Unset for `LARK_` refusals, and a failed one's status describes its error type, not its message. Requires writ v0.5.0, writ/otelwrit v0.3.0 and writ/writsql v0.4.1.
- Group creation and member additions insert the members, and their change log entries, with one statement per 500 rows instead of one per row, while the conversation is locked.
- The logs of the background tasks carry their context.

### Fixed

- A push notification that reached some recipients is no longer sent again to all of them when another recipient fails: a recipient whose tokens cannot be looked up is retried alone, as before, and a retry that cannot be staged is logged and given up. Only a notification that reached nobody fails, for the relay to retry.
- When staging a token's retry failed, the rest of that send's results were skipped, so refused tokens after it were never unregistered at ward.

## [0.14.2] - 2026-12-20

Released as `v0.14.2`.

### Changed

- Requires writ v0.3.0 and writ/writsql v0.3.0: the mappers of the delivery and events outboxes take the command's context. Frames and events are unchanged, byte for byte.

## [0.14.1] - 2026-12-20

Released as `v0.14.1`.

### Changed

- One `writsql.CommitTo` layer stages both the frames for devices, in `lark_delivery`, and lark's events, in `lark_events`, from the events a command raised, each through an outbox sink without writ's headers; the event relay no longer strips them. Frames, their relay and the events stay as they were, byte for byte. Delivery raised outside a command fails instead of being staged without the command's transaction.
- `writ.Log` classifies `LARK_` errors as refusals through `writ.RefusedWhen`, replacing lark's own middleware.
- Requires writ v0.2.0 and writ/writsql v0.2.0.

## [0.14.0] - 2026-12-20

Released as `v0.14.0`.

### Changed

- The use cases that write run as [writ](https://github.com/luminyra/writ) commands, one per file, behind one chain of layers: a span and the `writ_call_duration_seconds` histogram per command (`writ_operation`, such as `chats.Send`), a log record per command, at debug level on success and info level for `LARK_` refusals, validation before any transaction, and the transaction itself. The API, the frames, the push notifications and the errors are unchanged.
- lark's events are staged by `writsql.Commit` from the commands' domain events, in the command's transaction, in the same `lark_events` outbox: the subjects, keys, headers and bodies stay byte for byte, a golden test holds them, and the relay leaves out the `writ-*` headers that Commit stores with them. `Dove-Time` is now the time of the change, the event's `timestamp`, rather than the moment it was staged in the same transaction.
- Requires writ v0.1.0, writ/writsql v0.1.0 and writ/otelwrit v0.1.0.

### Fixed

- `make image` failed when `go.work` listed no module missing from the build context.

## [0.13.1] - 2026-12-18

Released as `v0.13.1`.

### Changed

- `lark version` reports the module version, else the commit with `+dirty` for a modified tree, else `devel`, through `srv.Version`.

## [0.13.0] - 2026-12-18

Released as `v0.13.0`.

### Added

- `AdminService`, over gRPC alone, for the apps' trusted backends, called with admin keys that `lark admin-key` makes and `apps[].admin_keys` lists by hash: `SetDirectAccess` and `GetDirectAccess` decide, with a revision, whether two users may talk directly, and `AddMembers` adds members without a user.
- `apps[].direct_access = "restricted"` lets pairs talk only once allowed; denied pairs fail to send, edit, type, upload or open a conversation with `LARK_CONTACT_DENIED`, and keep their history. `apps[].direct_read_receipts = false` stops receipts in direct conversations. `apps[].group_additions = "admin"` leaves adding members to `AdminService.AddMembers`.
- `SetMemberSilence` and `SetGroupSilence`, over HTTP, gRPC and pier (`0x00010018`, `0x00010019`), with `LARK_MEMBER_SILENCED` and `LARK_GROUP_SILENCED`, the `SILENCED` change, the `SILENCE_CHANGED` system message, `Conversation.silence_all` and `silence_until` on memberships and members.
- `ClearHistory` (`0x0001001a`) clears a member's own history through a seq, with the `CLEARED` change and `Membership.cleared_through`.
- `SetPinned` (`0x0001001b`), with the `PINNED` change and `Membership.pin_time`; `ListConversations` takes `order = PINNED_FIRST`, whose page tokens start with `p1.`, and `include_summary`, as `GetConversation` does, for the newest readable message's preview and the unread mentions.
- `messages.strict_mentions` refuses mentions of anyone who is not a member.
- Conversation attributes: string keys and values that the app's backend keeps on a conversation with `AdminService.SetConversationAttributes` and `GetConversationAttributes`, within `attributes.max_count`, `.max_key_bytes` and `.max_value_bytes`. `Conversation.attributes` shows them to members, `ListConversations` filters by `attribute_key` and `attribute_value`, a change posts an `ATTRIBUTES_CHANGED` system message with `SystemEvent.attributes`, and other backends hear `conversation.attributes_changed` with `ConversationData.attributes`.
- Streaming messages: `StartStream`, `AppendStream`, `FinishStream`, `AbortStream`, `ListStreams` and `GetStream`, over HTTP, gRPC and pier (`0x0001001c` to `0x00010021`). Pieces are numbered so retried appends land once, devices get `StreamDelta` (`0x00018006`) and `StreamNotice` (`0x00018007`) frames, and finishing posts an ordinary `TEXT` message with `Message.stream_id`, which `message.created` events carry as `streamId`. Idle streams expire. New errors `LARK_STREAM_NOT_FOUND`, `LARK_STREAM_ENDED`, `LARK_STREAM_OUT_OF_ORDER` and `LARK_TOO_MANY_STREAMS`; new settings `streams.idle_timeout`, `.sweep`, `.retention`, `.max_active`, `.append_rate` and `.append_window`.
- `users.machine_prefixes`, `["machine_"]` by default, names the IDs of members that are machines, such as ward's `machine_<UUID>` subjects and a backend's own `agent:` IDs: they get no push notifications, lark asks ward for no tokens of theirs, and `lark_push_skipped_total` counts them as `machine`.

### Changed

- **Breaking:** `0001_init` gains the `direct_access` and `streams` tables, `conversations.silence_all` and `attributes`, `messages.stream_id` and the members' `silenced_until`, `cleared_through` and `pinned_at`: drop and recreate the database.
- Requires api v0.4.0, event v0.3.0, sdk v0.4.0, ward api/v0.4.0, event/v0.2.0 and sdk/v0.8.0, srv v0.8.1, memo v0.9.1 (with memo nats/v0.3.0), ioc v0.3.1, seal v0.9.0, hail v0.8.1, cask v0.6.0, beam v0.3.0, comb v0.2.0, trans v0.7.0, trans/rpc v0.7.0, trans/rest v0.6.0 and obs/telemetry v0.8.0.

### Fixed

- A first message to a peer that failed, such as one the word filter rejected, left an empty direct conversation behind; the conversation is now made in the send's transaction.
- `PullMessages` and deliveries sent an `EDIT` event's new text to members who joined after the edited message; they get the event without its text.

## [sdk 0.4.0] - 2026-12-18

Released as `sdk/v0.4.0`.

### Added

- sdk: `ClientConfig.AdminKey`, `Client.Admin` and `Client.SetDirectAccess`; `Client.SetAttributes` and `Client.ConversationsWith`; `Client.StartStream` and `Stream`, whose `Append` numbers the pieces, `Finish` and `Abort`.

sdk requires api v0.4.0, event v0.3.0, seal v0.9.0 and trans/rpc v0.7.0.

## [event 0.3.0, api 0.4.0] - 2026-12-18

Released as `event/v0.3.0`, `api/v0.4.0`.

### Added

- event: `ConversationAttributesChanged`, `ConversationData.Attributes` and `MessageData.StreamID`.
- api: conversation attributes, with `AdminService.SetConversationAttributes` and `GetConversationAttributes`, `Conversation.attributes`, the `attribute_key` and `attribute_value` filters of `ListConversations`, the `ATTRIBUTES_CHANGED` system message and `SystemEvent.attributes`; streaming messages, with `StartStream`, `AppendStream`, `FinishStream`, `AbortStream`, `ListStreams` and `GetStream`, the `StreamDelta` and `StreamNotice` frames and `Message.stream_id`.
- api requires trans/rest v0.6.0 and trans/proto v0.3.4.

## [0.12.0] - 2026-12-16

Released as `v0.12.0`.

### Added

- `[discovery]` registers lark's gRPC address in Consul while it is ready and withdraws it before draining, and lets `ward.address` be `disc:///ward`.

### Changed

- Calls to ward go through `obs/oteltrans.Client`: they carry the trace, take `ward.timeout` as their deadline, retry idempotent methods and open a breaker while ward keeps failing.
- Requires ward sdk v0.7.0, disc consul/v0.5.0 and obs oteltrans/v0.2.0.

## [sdk 0.3.0] - 2026-12-16

Released as `sdk/v0.3.0`.

### Added

- sdk: `Connect` dials lark through `github.com/luminyra/trans/rpc` with its `ClientOptions`: a `disc:///lark` address with a discoverer, balanced round robin, and the interceptors and stats handlers of `obs/oteltrans.Client` for tracing, deadlines, retries and a breaker.

### Changed

- sdk: `Dial` goes through `Connect`, so it balances round robin over the addresses a target resolves to instead of picking the first.

## [0.11.0] - 2026-12-16

Released as `v0.11.0`, with `sdk/v0.2.0`.

### Changed

- **Breaking:** the configuration file, and the Consul key, are TOML. `deploy/lark.yaml` is now `deploy/lark.toml`, `deploy/dev.sh` writes `lark.local.toml`, and the image runs `-config /etc/lark/lark.toml`. Sections become tables such as `[database]`, and each app is an `[[apps]]` table. Environment variables and flags are unchanged.
- sdk: **Breaking:** `ClientConfig` carries `toml` tags instead of `yaml` tags. It requires api v0.2.0, so every method reaches lark's newest API, and seal v0.7.0.
- Requires ward/sdk v0.6.0, seal v0.7.0, conf v0.5.0, cask v0.5.0, beam v0.2.0, silo v0.2.0, sl v0.7.0, srv v0.7.0, dove nats/v0.7.0, outbox/v0.4.0 and obs/telemetry v0.7.0.

## [0.10.0] - 2026-12-16

Released as `v0.10.0`, with `api/v0.2.0`.

### Added

- Every `ChatService` method is a pier command: conversations, groups, members, mute, hide, uploads and download links (`0x00010008` to `0x00010017`), so clients that keep a pier connection need no HTTP calls. `api`: the new `Command` values.

## [0.9.0] - 2026-12-15

Released as `v0.9.0`, with `api/v0.1.0` and `sdk/v0.1.0`.

### Added

- `github.com/luminyra/lark/sdk`, package `lark`: a client for Go backends. `Dial` calls `ChatService` as a user with their access token (`AsUser`) or as any user or agent with an identity it signs with one of lark's `auth.gateway_secrets` (`As`); `SendText`, and `History`, `Conversations` and `Members` as iterators; `Events`, `Dove`, `NewConsumer` and `Subjects` for lark's NATS events.

### Changed

- **Breaking:** the generated Go code under `api/gen/go` is the module `github.com/luminyra/lark/api`, so that callers need not require lark itself. Import paths are unchanged; require `github.com/luminyra/lark/api` instead of `github.com/luminyra/lark`.

## [0.8.1] - 2026-12-15

Released as `v0.8.1`.

- NATS is opened with dove/nats `Connect`, with the same reconnection and logging; requires ward sdk v0.5.0, hail v0.7.0, memo v0.7.0, otelresil v0.2.0 and seal v0.6.0.

## [0.8.0] - 2026-12-15

Released as `v0.8.0`.

### Changed

- **Breaking:** the migrations are squashed into one, `0001_init`, which creates the current schema. Until 1.0 it changes in place instead of gaining new migrations. A database made by an earlier version fails cask's checksum check: drop and recreate it.

## [0.7.0] - 2026-12-15

Released as `v0.7.0`, with `event/v0.2.0`.

Release `event/v0.2.0` first, then bump the root module's requirement of `github.com/luminyra/lark/event` to v0.2.0 and release lark.

### Added

- Mentions: a message of any kind that members send carries `mentions`, the IDs of the users or agents it addresses, and `mention_all`, every member of a group. lark validates their form like user IDs, drops repeats and allows at most `messages.max_mentions` (50), without checking that they are members or ward users. Only the owner and admins may mention everyone, unless `groups.members_can_mention_all` is set, and never in a direct conversation (`LARK_NOT_A_GROUP`). Mentions are stored in the message's JSON content.
- Replies: `reply_to_seq` names an earlier message of the conversation, sent by a member, readable by the sender and not recalled, that a message answers. Stored in the new column `messages.reply_to_seq` (migration 0006, added without a table rewrite).
- `Message`, `SendMessageRequest` and `EditMessageRequest` have the new fields (`mentions` 15/8/4, `mention_all` 16/9/5, `reply_to_seq` 17/10), so they reach clients in responses, `MessagePush` frames, pulls and `EDIT` events. Clients that ignore them keep working.
- A member who muted a conversation still gets a push notification of a message that mentions them, by ID or with everyone.
- `lark/event` v0.2.0: `MessageData` gains `mentions`, `mentionAll` and `replyToSeq`, and `MessageChangeData` an edit's new `mentions` and `mentionAll`, all omitted when empty and sent even with `events.include_content` off. `MessageData.Mentioned` reports whether a message addresses an ID. The change is additive: receivers built on v0.1.0 ignore the new fields.

### Changed

- `EditMessage` replaces the message's mentions with the request's: an edit from a client that does not send mentions clears them.

## [0.6.0] - 2026-12-15

Released as `v0.6.0`, with `event/v0.1.0`.

### Added

- Events for other backends: with `events.enabled`, lark publishes `message.created`, `message.edited`, `message.recalled`, `members.added`, `members.removed`, `members.role_changed`, `conversation.created`, `conversation.updated` and `conversation.disbanded` to NATS JetStream on `<events.subject_prefix>.<app>.<type>`, `lark.events.<app>.<type>` by default, in the stream `LARK_EVENTS`, which lark creates when it is missing. Each event is staged in the new `lark_events` outbox (migration 0005) in the transaction of its change and published once that commits, at least once, with a stable `Dove-Id`, in commit order per conversation. `events.include_content` leaves message content out when off. A NATS outage holds up only events.
- The module `github.com/luminyra/lark/event`, without dependencies: the event types, `Subject` and `Subjects`, `Decode`, `TypeOf` and `Handlers`, which gives each event to a function of its type. The root module requires it, so release `event/v0.1.0` first.

### Changed

- With events on, app IDs must be NATS subject tokens, and `database.max_open_conns` must also exceed `events.concurrency`.

## [0.5.1] - 2026-12-15

Released as `v0.5.1`.

- Use cask v0.4.1 to avoid migration lock deadlocks during concurrent index builds. Run one migrator during mixed-version upgrades. Existing installations of 0004 keep their checksums.

## [0.5.0] - 2026-12-15

Released as `v0.5.0`.

- Create 0004 indexes concurrently without a table rewrite. Mask legacy recalled edits on read and enforce join sequence on attachment downloads. Use a new-only session durable and namespace invalidation subjects with ward.events.subject_prefix. Update ACLs before rollout.

- Clear sender idempotency keys during anonymization, preserve member pagination after departures, bound push fanout, batch badges and cleanup, validate object keys and expire node leases conservatively. Report gateway verification status.

- Erase edit history on recall and require a live attachment or avatar reference for new download URLs. Migration 0004 indexes these checks. Historical edits are filtered at read time.

## [0.4.0] - 2026-12-15

- Share the durable ward session consumer across replicas. Grant Core NATS publish and subscribe on `memo.invalidate.lark.push_targets` for invalidation. Old per-replica consumers expire after inactivity.

## [0.3.2] - 2026-12-15

### Fixed

- A message kind or member role out of range in a request no longer wraps around to a known one: a kind of 257 was taken as text and a role of 258 as admin. Such numbers are now refused like any unknown kind or role.
- Member counts beyond the API's int32 saturate instead of wrapping, and a push frame refuses a negative command.

### Changed

- `make lint` is listed in the README; it is not part of `make check`.

### Dependencies

- Requires pier `api` v0.1.1.

## [0.3.1] - 2026-12-15

### Changed

- `auth.jwks_url` is passed to ward's SDK (`VerifierConfig.JWKSURL`, sdk v0.4.2) instead of being reached by rewriting requests in the key-set client. seal's rule for key URLs now applies to it, so a plain `http` URL outside loopback needs `auth.jwks.allow_http`, which `lark check` and startup now say, as pier does.

### Dependencies

- Requires ward `sdk` v0.4.2.

## [0.3.0] - 2026-12-15

### Changed

- **Breaking:** pier's caller arrives in seal's `Identity-*` headers, as pier v0.4.0 and later send it, in place of `Pier-User`, `Pier-Session`, `Pier-Device`, `Pier-Platform` and `Pier-App`. A request without them fails with the new `LARK_UNAUTHENTICATED`. lark reads pier's other headers with pier's `api` module.
- **Breaking:** push tokens come from ward's gRPC API with ward's SDK. `ward.url` is replaced by `ward.address`, `ward.insecure` and `ward.timeout`, and `apps[].secret_key` must be an `sk_` key.
- **Breaking:** ward's events come from its `WARD_EVENTS` JetStream stream (`ward.events`). Webhooks are optional and served on the internal listener only, at `ward.webhook.path`, with the secrets in `ward.webhook.secrets` or `ward.webhook.app_secrets`; `apps[].webhook_secrets` and `http.webhook_path` are removed.
- **Breaking:** `nats.forget_subject` is removed: a session's events reach every replica through a consumer of its own.
- **Breaking:** `auth.algorithms` is removed; ward's SDK checks access tokens. `auth.jwks_url` is optional, defaulting to `<issuer>/.well-known/jwks.json`, and `auth.leeway` is new.
- **Breaking** (Go): `lark.Options.HTTPClient` is removed.
- lark is wired with ioc and srv: the internal listener is srv's, and resources close in reverse order on shutdown.

### Added

- `auth.gateway_secrets`: lark verifies the `Identity-*` headers that pier and quay sign, over NATS, HTTP and gRPC, and takes the caller from them.
- Configuration reload on `SIGHUP` and Consul changes. The webhook secrets apply at once; other changes are logged and wait for a restart.
- `ward.targets_capacity`, and `ward.events.{stream, subject_prefix, group, disabled}`.
- NATS connection errors are logged.

### Dependencies

- Requires ward `sdk` v0.4.1, `event` v0.1.0 and `api` v0.3.0, pier `api` v0.1.0, ioc v0.2.0, srv v0.5.0, seal v0.4.0, hail v0.5.0 and trans `rpc` v0.5.0.
- Works with pier v0.4.0 or later, and ward v0.4.0 or later with `nats.url` set, or webhooks pointed at the internal listener.

## [0.2.0] - 2026-12-15

### Added

- Metrics of the push token cache (`cache_*`, `cache_name="push_targets"`), the send limit (`resil_calls_total` and `resil_store_errors_total`, `resil_policy="send"`), outbox retries (`resil_retries_total`, `delivery` and `push`) and the Go runtime (`go_*`).
- `telemetry.otlp_logs` sends log records to the OTLP collector as well, linked to their traces.

### Dependencies

- Requires memo v0.4.0, obs `telemetry` v0.6.0, `otelmemo` v0.1.0 and `otelresil` v0.1.0.

## [0.1.0] - 2026-12-15

### Added

- Direct conversations and groups of ward users, scoped by app, with owners, admins, member limits, muting, hiding, leaving and ownership transfer.
- Messages numbered per conversation without gaps, in the transaction that stores them, from the conversation's row, which serializes a conversation's sends; snowflake message IDs from ordo; idempotent client message IDs; text, attachment and custom kinds; recall and edit as numbered events; and system messages for group changes.
- Read positions, unread counts and read receipts.
- Incremental sync with an opaque cursor over each user's change log, numbered without gaps in the same way, and their conversations' activity.
- The `lark.chat.v1.ChatService` API over pier (commands `0x00010001`–`0x00010007`), gRPC and HTTP/JSON.
- Delivery after commit through two dove outboxes, whose relays the committing replica wakes at once and which forward lanes in parallel: frames to connected devices through moor, addressed by app and user as pier keys connections, and APNs, FCM and WNS notifications through beam with ward's push tokens, for the sessions that the same route lookup did not find in the foreground. Push retries wait in the outbox until they are due.
- A word filter, per-user send rates across replicas, and limits on message, group and attachment sizes.
- ward's webhooks, verified with hail: display names, deleted users, ended sessions and, if ward sends it, `session.push_tokens_changed`.
- Attachments uploaded and downloaded with presigned URLs of an S3-compatible bucket.
- `make check`, which CI runs: formatting, module, vet, go fix and caskvet checks, and race tests with coverage against a disposable PostgreSQL.
