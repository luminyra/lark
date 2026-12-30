-- How many uploads each user was given, and of how many bytes, on the last
-- day, in UTC, that they were given any. Rows of days gone by are deleted.
CREATE TABLE upload_quotas (
    app_id  TEXT   NOT NULL,
    user_id TEXT   NOT NULL,
    day     DATE   NOT NULL,
    uploads BIGINT NOT NULL,
    bytes   BIGINT NOT NULL,
    PRIMARY KEY (app_id, user_id)
);
CREATE INDEX upload_quotas_day ON upload_quotas (day);

-- Who copies an uploaded file to its key in the bucket, which happens once:
-- others who name the key wait while a claim lasts.
CREATE TABLE upload_claims (
    object_key TEXT PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX upload_claims_expiry ON upload_claims (expires_at);
