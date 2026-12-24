-- Conversations of every app. A direct conversation is unique per pair of
-- users of an app, by direct_key; a group has none.
CREATE TABLE conversations (
    id           BIGINT PRIMARY KEY,
    app_id       TEXT NOT NULL,
    type         SMALLINT NOT NULL,
    direct_key   TEXT NULL,
    name         TEXT NOT NULL DEFAULT '',
    avatar_key   TEXT NOT NULL DEFAULT '',
    owner_id     TEXT NOT NULL DEFAULT '',
    -- The highest seq committed, and how many messages count as unread.
    max_seq      BIGINT NOT NULL DEFAULT 0,
    msg_count    BIGINT NOT NULL DEFAULT 0,
    member_count INTEGER NOT NULL DEFAULT 0,
    -- The owner silenced the whole group, leaving it to the owner and admins.
    silence_all  BOOLEAN NOT NULL DEFAULT false,
    -- The app backend's key/value metadata of the conversation, a JSON
    -- object of strings, which ListConversations filters on.
    attributes   JSONB NOT NULL DEFAULT '{}',
    created_at   TIMESTAMPTZ NOT NULL,
    -- The database's time of the last message or change, which sync
    -- watermarks compare with.
    updated_at   TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX conversations_direct ON conversations (app_id, direct_key) WHERE direct_key IS NOT NULL;

-- Who is in which conversation, with their read position, as the
-- conversation's seq and msg_count at it.
CREATE TABLE members (
    conversation_id BIGINT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    user_id         TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    role            SMALLINT NOT NULL,
    read_seq        BIGINT NOT NULL DEFAULT 0,
    read_count      BIGINT NOT NULL DEFAULT 0,
    join_seq        BIGINT NOT NULL DEFAULT 1,
    muted           BOOLEAN NOT NULL DEFAULT false,
    hidden          BOOLEAN NOT NULL DEFAULT false,
    -- The owner or an admin silenced the member until then. A member who
    -- leaves and comes back starts unsilenced.
    silenced_until  TIMESTAMPTZ NULL,
    -- The member's own floor of what they read, which only moves up.
    cleared_through BIGINT NOT NULL DEFAULT 0,
    -- Pinned to the top of the member's list, most recently pinned first.
    pinned_at       TIMESTAMPTZ NULL,
    joined_at       TIMESTAMPTZ NOT NULL,
    -- The member marked the conversation unread, until they mark it read or
    -- send a message.
    marked_unread   BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (conversation_id, user_id)
);
CREATE INDEX members_user ON members (app_id, user_id);
-- The pages of a conversation's members, in the order they joined.
CREATE INDEX members_joined ON members (conversation_id, joined_at, user_id);
CREATE INDEX members_hidden ON members (conversation_id) WHERE hidden;

-- The groups created with a client's ID, so that a retry finds the first
-- one. creator_id is empty for those that the app's backends made. A row
-- outlives its group for groups.client_id_retention, and so names it
-- without a foreign key.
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

-- The decisions of an app's trusted backend on whether a pair of users,
-- named by their direct_key, may talk directly. A denial is kept, with its
-- revision, so that an allowance that arrives late cannot undo it.
CREATE TABLE direct_access (
    app_id     TEXT NOT NULL,
    direct_key TEXT NOT NULL,
    allowed    BOOLEAN NOT NULL,
    revision   BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, direct_key)
);

-- Messages and events, numbered per conversation. content is the domain's
-- chat.Content as JSON.
CREATE TABLE messages (
    conversation_id BIGINT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    seq             BIGINT NOT NULL,
    id              BIGINT NOT NULL,
    sender_id       TEXT NOT NULL,
    kind            SMALLINT NOT NULL,
    client_msg_id   TEXT NULL,
    content         JSONB NOT NULL,
    target_seq      BIGINT NOT NULL DEFAULT 0,
    -- The message this one answers, by its seq in the same conversation; 0
    -- for none. Mentions need no column: they are part of content.
    reply_to_seq    BIGINT NOT NULL DEFAULT 0,
    -- The stream that this message finished, 0 for one sent at once.
    stream_id       BIGINT NOT NULL DEFAULT 0,
    msg_count       BIGINT NOT NULL,
    recalled        BOOLEAN NOT NULL DEFAULT false,
    edited_at       TIMESTAMPTZ NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    -- With search on, the words of the message as lark splits them, and
    -- c:<conversation_id>, which keeps a search of one conversation from
    -- reading the matches of every other. NULL when not indexed.
    terms           TSVECTOR NULL,
    PRIMARY KEY (conversation_id, seq)
);
CREATE UNIQUE INDEX messages_id ON messages (id);
CREATE UNIQUE INDEX messages_client ON messages (conversation_id, sender_id, client_msg_id) WHERE client_msg_id IS NOT NULL;
CREATE INDEX messages_edits ON messages (conversation_id, target_seq, kind) WHERE target_seq > 0;
-- Without a pending list, so that no send waits to flush it and no search
-- reads through it.
CREATE INDEX messages_terms ON messages USING gin (terms) WITH (fastupdate = off) WHERE terms IS NOT NULL;
-- What the search indexer has left to do. It is empty with search on.
CREATE INDEX messages_unindexed ON messages (id) WHERE terms IS NULL AND NOT recalled AND kind BETWEEN 1 AND 6;
CREATE INDEX messages_attachment ON messages (conversation_id, (content->'attachment'->>'key')) WHERE NOT recalled AND content->'attachment'->>'key' IS NOT NULL;
CREATE INDEX messages_thumbnail ON messages (conversation_id, (content->'attachment'->>'thumbnail_key')) WHERE NOT recalled AND content->'attachment'->>'thumbnail_key' IS NOT NULL;

-- Who reacted to which message, with which emoji. id orders the reactions
-- to a message, whose conversation is locked while they change. An
-- anonymized user's reactions stay, with an empty user_id.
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

-- Messages that their senders write a piece at a time. A stream takes no
-- seq: finishing it posts its text as a message, whose seq it records.
-- Ended streams stay for streams.retention, so that retries answer as
-- before.
CREATE TABLE streams (
    id              BIGINT PRIMARY KEY,
    conversation_id BIGINT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    app_id          TEXT NOT NULL,
    sender_id       TEXT NOT NULL,
    -- The client_msg_id of the message that finishing posts.
    client_msg_id   TEXT NOT NULL,
    -- What the sender appended, before the word filter.
    text            TEXT NOT NULL DEFAULT '',
    -- The index of the next piece; an append of another index is a retry
    -- or out of order.
    next_index      INTEGER NOT NULL DEFAULT 0,
    -- 1 active, 2 finished, 3 aborted, 4 expired, 5 rejected.
    state           SMALLINT NOT NULL,
    seq             BIGINT NOT NULL DEFAULT 0,
    reply_to_seq    BIGINT NOT NULL DEFAULT 0,
    mentions        JSONB NOT NULL DEFAULT '[]',
    mention_all     BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL,
    -- An active stream ends as expired once this passes without an append.
    expires_at      TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX streams_client ON streams (conversation_id, sender_id, client_msg_id);
CREATE INDEX streams_active ON streams (conversation_id, created_at) WHERE state = 1;
CREATE INDEX streams_expiry ON streams (expires_at) WHERE state = 1;
CREATE INDEX streams_ended ON streams (updated_at) WHERE state <> 1;

-- Each user's change log, numbered per user.
CREATE TABLE user_changes (
    app_id          TEXT NOT NULL,
    user_id         TEXT NOT NULL,
    seq             BIGINT NOT NULL,
    type            SMALLINT NOT NULL,
    conversation_id BIGINT NOT NULL,
    data            JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, user_id, seq)
);
CREATE INDEX user_changes_created ON user_changes (created_at);

-- Display names from ward's webhooks, for push notifications.
CREATE TABLE users (
    app_id     TEXT NOT NULL,
    user_id    TEXT NOT NULL,
    name       TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, user_id)
);

-- Sequence numbers are taken in the business transaction: a message's
-- from its conversation's max_seq, a change's from its user's head here.
-- Both rows stay locked until the transaction ends, so numbers commit in
-- order and a rollback leaves no gap.
CREATE TABLE user_logs (
    app_id  TEXT NOT NULL,
    user_id TEXT NOT NULL,
    -- The seq of the user's newest change.
    max_seq BIGINT NOT NULL,
    PRIMARY KEY (app_id, user_id)
);

-- Leases of the node IDs of the message ID generators, one per replica.
CREATE TABLE id_nodes (
    node    INTEGER PRIMARY KEY,
    owner   TEXT NOT NULL,
    expires TIMESTAMPTZ NOT NULL
);

-- Two dove outboxes: lark_delivery stages frames to connected devices,
-- lark_push stages push notifications, so that slow push services never
-- hold up frames.
CREATE TABLE IF NOT EXISTS lark_delivery_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS lark_delivery (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS lark_delivery_unsent ON lark_delivery(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS lark_delivery_sent ON lark_delivery(sent);
CREATE TABLE IF NOT EXISTS lark_delivery_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);
CREATE TABLE IF NOT EXISTS lark_push_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS lark_push (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS lark_push_unsent ON lark_push(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS lark_push_sent ON lark_push(sent);
CREATE TABLE IF NOT EXISTS lark_push_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);

-- The events outbox: lark_events stages the events that other backends
-- hear of over NATS JetStream, apart from frames and push notifications, so
-- that a NATS outage never holds up delivery.
CREATE TABLE IF NOT EXISTS lark_events_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS lark_events (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS lark_events_unsent ON lark_events(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS lark_events_sent ON lark_events(sent);
CREATE TABLE IF NOT EXISTS lark_events_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);
