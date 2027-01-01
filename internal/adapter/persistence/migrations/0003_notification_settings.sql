-- What each user set about their push notifications. A user without a row has
-- the defaults.
CREATE TABLE notification_settings (
    app_id        TEXT        NOT NULL,
    user_id       TEXT        NOT NULL,
    -- 1 all, 2 direct conversations and mentions, 3 none.
    level         SMALLINT    NOT NULL,
    -- 1 full, 2 the sender alone, 3 hidden.
    preview       SMALLINT    NOT NULL,
    silent        BOOLEAN     NOT NULL,
    mute_machines BOOLEAN     NOT NULL,
    -- A BCP 47 tag, or empty for the wording of lark's configuration.
    language      TEXT        NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, user_id)
);
