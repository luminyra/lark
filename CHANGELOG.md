# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Direct conversations and groups of ward users, scoped by app, with owners, admins, member limits, muting, hiding, leaving and ownership transfer.
- Messages numbered per conversation, with snowflake IDs, idempotent client message IDs, text, attachment and custom kinds, recall and edit as numbered events, and system messages for group changes.
- Read positions, unread counts and read receipts.
- Incremental sync with an opaque cursor over each user's change log and their conversations' activity.
- The `lark.chat.v1.ChatService` API over pier (commands `0x00010001`–`0x00010007`), gRPC and HTTP/JSON.
- Delivery after commit through two outboxes: frames to connected devices through moor, and APNs, FCM and WNS notifications through beam with ward's push tokens.
- A word filter, per-user send rates across replicas, and limits on message, group and attachment sizes.
- ward's webhooks, verified with hail: display names, deleted users and ended sessions.
- Attachments uploaded and downloaded with presigned URLs of an S3-compatible bucket.
