# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
