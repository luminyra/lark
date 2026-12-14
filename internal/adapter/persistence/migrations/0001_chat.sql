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
    joined_at       TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (conversation_id, user_id)
);
CREATE INDEX members_user ON members (app_id, user_id);
CREATE INDEX members_hidden ON members (conversation_id) WHERE hidden;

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
    msg_count       BIGINT NOT NULL,
    recalled        BOOLEAN NOT NULL DEFAULT false,
    edited_at       TIMESTAMPTZ NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (conversation_id, seq)
);
CREATE UNIQUE INDEX messages_id ON messages (id);
CREATE UNIQUE INDEX messages_client ON messages (conversation_id, sender_id, client_msg_id) WHERE client_msg_id IS NOT NULL;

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

-- The sequencers' high-water marks (ordo.SQLStore): c:<conversation> and
-- u:<app>:<user>.
CREATE TABLE IF NOT EXISTS ordo_seq (
    seq_key TEXT PRIMARY KEY,
    max_seq BIGINT NOT NULL
);

-- Leases of the node IDs of the message ID generators, one per replica.
CREATE TABLE id_nodes (
    node    INTEGER PRIMARY KEY,
    owner   TEXT NOT NULL,
    expires TIMESTAMPTZ NOT NULL
);
