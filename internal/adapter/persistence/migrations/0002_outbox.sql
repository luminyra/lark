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
