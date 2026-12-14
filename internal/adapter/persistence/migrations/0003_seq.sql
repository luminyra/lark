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

-- Continue every log where it stands: past its newest change, and past
-- what ordo's sequencer had reserved for it, so that no cursor a device
-- holds is ahead of its log.
INSERT INTO user_logs (app_id, user_id, max_seq)
SELECT k.app_id, k.user_id, greatest(
    coalesce((SELECT max(c.seq) FROM user_changes c WHERE c.app_id = k.app_id AND c.user_id = k.user_id), 0),
    coalesce((SELECT o.max_seq FROM ordo_seq o WHERE o.seq_key = 'u:' || k.app_id || ':' || k.user_id), 0))
FROM (SELECT app_id, user_id FROM user_changes UNION SELECT app_id, user_id FROM members) k;

DROP TABLE ordo_seq;
