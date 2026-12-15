-- Erase edits of messages recalled before this migration (kind 9 is Edit).
UPDATE messages e SET content = '{}'
FROM messages m
WHERE e.conversation_id = m.conversation_id AND e.target_seq = m.seq
  AND e.kind = 9 AND m.recalled;

CREATE INDEX messages_edits ON messages (conversation_id, target_seq, kind) WHERE target_seq > 0;
CREATE INDEX messages_attachment ON messages (conversation_id, (content->'attachment'->>'key')) WHERE NOT recalled AND content->'attachment'->>'key' IS NOT NULL;
CREATE INDEX messages_thumbnail ON messages (conversation_id, (content->'attachment'->>'thumbnail_key')) WHERE NOT recalled AND content->'attachment'->>'thumbnail_key' IS NOT NULL;
