-- One-time upgrade from lark v0.17.0. Stop all replicas and back up first.
-- Run with psql -X -v ON_ERROR_STOP=1 on the service schema.
BEGIN;
-- Keep the migration ledger and all DDL in the same schema.
SELECT set_config('search_path', quote_ident(current_schema()), true);
LOCK TABLE cask_migrations IN EXCLUSIVE MODE;
DO $check$
BEGIN
    IF (SELECT count(*) FROM cask_migrations) <> 1 OR NOT EXISTS (
        SELECT FROM cask_migrations
        WHERE version = 1 AND name = '0001_init.sql' AND finished_at IS NOT NULL
          AND checksum = '74f5c3fbe7042a5900257217dd7b207e6d374ceb566cc08d084796507c3efda3'
    ) THEN
        RAISE EXCEPTION 'expected the completed lark v0.17.0 schema';
    END IF;
END
$check$;

-- The apps of ward that lark serves. What ward calls an app is asked of ward,
-- not kept here. settings is a JSON object of the app's rules: who may
-- talk and add members, the read receipts, what may be recalled and edited, the
-- reactions and the reports. ward_key is one of the app's secret keys at ward, sealed with the key of
-- lark's [secrets] and bound to the app, and ward_key_hint its end. revision
-- is that of settings_revision when the row was changed last, here and below.
CREATE TABLE apps (
    app_id        TEXT        COLLATE "C" PRIMARY KEY,
    enabled       BOOLEAN     NOT NULL,
    settings      JSONB       NOT NULL,
    ward_key      TEXT        NOT NULL DEFAULT '',
    ward_key_hint TEXT        NOT NULL DEFAULT '',
    revision      BIGINT      NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL
);

-- The lark_ keys of the apps' backends, of which only the SHA-256 is kept,
-- in hex, and the end, to tell them apart.
CREATE TABLE app_keys (
    id         TEXT        COLLATE "C" PRIMARY KEY,
    app_id     TEXT        COLLATE "C" NOT NULL REFERENCES apps (app_id) ON DELETE CASCADE,
    name       TEXT        NOT NULL,
    digest     TEXT        NOT NULL UNIQUE,
    hint       TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    created_by TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX app_keys_app ON app_keys (app_id, created_at, id);

-- With which push services the notifications of an app are sent. settings is a
-- JSON object of the names and values that are no secret. secrets is one of
-- those that are, sealed with the key of lark's [secrets] and bound to the app,
-- the revision and settings, so that it opens in no other row and beside no
-- other settings. hints says of each by name what may be shown of it, such as
-- its end.
CREATE TABLE app_push (
    app_id     TEXT        COLLATE "C" PRIMARY KEY REFERENCES apps (app_id) ON DELETE CASCADE,
    enabled    BOOLEAN     NOT NULL,
    settings   JSONB       NOT NULL,
    secrets    TEXT        NOT NULL DEFAULT '',
    hints      JSONB       NOT NULL DEFAULT '{}',
    revision   BIGINT      NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

-- The words that an app's texts are checked against, in the text format of comb,
-- and whether they are masked or refused. Without a row, all pass.
CREATE TABLE app_filters (
    app_id     TEXT        COLLATE "C" PRIMARY KEY REFERENCES apps (app_id) ON DELETE CASCADE,
    mode       TEXT        NOT NULL,
    words      TEXT        NOT NULL,
    revision   BIGINT      NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

-- One row, which every change of the four tables above counts up, so that the
-- replicas see that there is one. Its lock lets one change at a time happen.
CREATE TABLE settings_revision (
    id       BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    revision BIGINT  NOT NULL
);

INSERT INTO settings_revision (revision) VALUES (1);

-- An app's groups, the newest first, for its operators: all, those that are
-- silenced, and those of an owner or with a name. None holds a column that
-- sending changes, so that a send still updates its row in place.
CREATE INDEX conversations_groups ON conversations (app_id, id) WHERE type = 2;
CREATE INDEX conversations_silenced ON conversations (app_id, id) WHERE type = 2 AND silence_all;
CREATE INDEX conversations_owner ON conversations (app_id, owner_id, id) WHERE type = 2;
CREATE INDEX conversations_name ON conversations (app_id, lower(name) text_pattern_ops) WHERE type = 2;

-- Members' reports of messages to the operators of lark. A report outlives
-- its conversation, and so names it without a foreign key.
CREATE TABLE reports (
    id                BIGINT PRIMARY KEY,
    app_id            TEXT NOT NULL,
    conversation_id   BIGINT NOT NULL,
    conversation_type SMALLINT NOT NULL,
    -- The group's name when the report was made.
    conversation_name TEXT NOT NULL DEFAULT '',
    -- Empty, as the note is, once ward deleted the user.
    reporter_id       TEXT NOT NULL,
    kind              TEXT NOT NULL,
    note              TEXT NOT NULL DEFAULT '',
    -- The messages' sequence numbers, a JSON array in ascending order.
    seqs              JSONB NOT NULL,
    -- 1 open, 2 dismissed, 3 upheld.
    state             SMALLINT NOT NULL DEFAULT 1,
    -- Whether report_messages still has the copies. The note goes with them.
    copied            BOOLEAN NOT NULL DEFAULT true,
    recalled          INTEGER NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL,
    settled_at        TIMESTAMPTZ NULL,
    -- The operator's ward user ID, and why.
    settled_by        TEXT NOT NULL DEFAULT '',
    settle_reason     TEXT NOT NULL DEFAULT ''
);
-- One open report per reporter and set of messages.
CREATE UNIQUE INDEX reports_once ON reports (app_id, conversation_id, reporter_id, seqs) WHERE state = 1 AND reporter_id <> '';
CREATE INDEX reports_app ON reports (app_id, id);
CREATE INDEX reports_state ON reports (app_id, state, id);
CREATE INDEX reports_kind ON reports (app_id, kind, id);
CREATE INDEX reports_reporter ON reports (app_id, reporter_id, id) WHERE reporter_id <> '';
CREATE INDEX reports_conversation ON reports (conversation_id, id);
CREATE INDEX reports_expiry ON reports (app_id, settled_at) WHERE copied AND settled_at IS NOT NULL;

-- Who sent the messages of a report. Users whom ward deleted are not here.
CREATE TABLE report_users (
    report_id      BIGINT NOT NULL REFERENCES reports (id) ON DELETE CASCADE,
    user_id        TEXT NOT NULL,
    app_id         TEXT NOT NULL,
    -- Until when settling the report silenced them.
    silenced_until TIMESTAMPTZ NULL,
    PRIMARY KEY (report_id, user_id)
);
CREATE INDEX report_users_user ON report_users (app_id, user_id, report_id);

-- The messages of a report as they were when it was made, so that a recall
-- does not take them from the operators. How long
-- they are kept after the report was settled is a setting of the app.
CREATE TABLE report_messages (
    report_id  BIGINT NOT NULL REFERENCES reports (id) ON DELETE CASCADE,
    seq        BIGINT NOT NULL,
    message_id BIGINT NOT NULL,
    sender_id  TEXT NOT NULL,
    kind       SMALLINT NOT NULL,
    content    JSONB NOT NULL,
    edited_at  TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (report_id, seq)
);

-- How many messages the members of each app sent in each of the last days,
-- in UTC. With the console on, a background job counts each message once, in
-- the order of their IDs, which is that of time: counted_through is the last
-- ID it looked at, and counted_until the time up to which it has counted,
-- NULL until it first caught up.
CREATE TABLE message_days (
    app_id   TEXT NOT NULL,
    day      DATE NOT NULL,
    messages BIGINT NOT NULL,
    PRIMARY KEY (app_id, day)
);
CREATE INDEX message_days_day ON message_days (day);
CREATE TABLE message_days_progress (
    one             BOOLEAN PRIMARY KEY DEFAULT true CHECK (one),
    counted_through BIGINT NOT NULL,
    counted_until   TIMESTAMPTZ NULL
);
INSERT INTO message_days_progress (counted_through) VALUES (0);

-- What operators changed, and which reports they opened, in the console:
-- wake's schema, whose rows no statement can update.
CREATE TABLE IF NOT EXISTS lark_audit (
	id uuid PRIMARY KEY,
	stream text NOT NULL,
	seq bigint NOT NULL DEFAULT 0,
	occurred_at timestamptz NOT NULL,
	recorded_at timestamptz NOT NULL,
	actor_kind text NOT NULL,
	actor_id text NOT NULL,
	on_behalf_of_kind text NOT NULL DEFAULT '',
	on_behalf_of_id text NOT NULL DEFAULT '',
	action text NOT NULL,
	resource_type text NOT NULL,
	resource_id text NOT NULL DEFAULT '',
	parent_type text NOT NULL DEFAULT '',
	parent_id text NOT NULL DEFAULT '',
	outcome text NOT NULL,
	reason text NOT NULL DEFAULT '',
	request_id text NOT NULL DEFAULT '',
	trace_id text NOT NULL DEFAULT '',
	client_ip text NOT NULL DEFAULT '',
	user_agent text NOT NULL DEFAULT '',
	attrs json NOT NULL DEFAULT '{}',
	prev_hash text NOT NULL DEFAULT '',
	hash text NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS lark_audit_chain ON lark_audit (stream, seq) WHERE seq > 0;

CREATE INDEX IF NOT EXISTS lark_audit_stream ON lark_audit (stream, occurred_at, id);

CREATE INDEX IF NOT EXISTS lark_audit_time ON lark_audit (occurred_at, id);

CREATE INDEX IF NOT EXISTS lark_audit_actor ON lark_audit (actor_id, occurred_at, id);

CREATE INDEX IF NOT EXISTS lark_audit_resource ON lark_audit (resource_type, resource_id, occurred_at, id);

CREATE INDEX IF NOT EXISTS lark_audit_request ON lark_audit (request_id) WHERE request_id <> '';

CREATE INDEX IF NOT EXISTS lark_audit_trace ON lark_audit (trace_id) WHERE trace_id <> '';

CREATE TABLE IF NOT EXISTS lark_audit_heads (
	stream text PRIMARY KEY,
	seq bigint NOT NULL,
	hash text NOT NULL,
	purged_seq bigint NOT NULL DEFAULT 0,
	purged_hash text NOT NULL DEFAULT ''
);

CREATE OR REPLACE FUNCTION lark_audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'wake: % is append-only', TG_TABLE_NAME;
END
$$;

CREATE OR REPLACE TRIGGER lark_audit_append_only BEFORE UPDATE ON lark_audit
	FOR EACH ROW EXECUTE FUNCTION lark_audit_append_only();

-- Only record the new baseline if every statement above succeeded.
UPDATE cask_migrations
SET checksum = '8915aaf699500931cc2dcd95af74dbb2a94c74a0c9fba6aaeffe32d863198a1a'
WHERE version = 1;
COMMIT;
