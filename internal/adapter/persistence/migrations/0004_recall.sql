-- cask:no-transaction
CREATE INDEX CONCURRENTLY messages_edits ON messages (conversation_id, target_seq, kind) WHERE target_seq > 0;
CREATE INDEX CONCURRENTLY messages_attachment ON messages (conversation_id, (content->'attachment'->>'key')) WHERE NOT recalled AND content->'attachment'->>'key' IS NOT NULL;
CREATE INDEX CONCURRENTLY messages_thumbnail ON messages (conversation_id, (content->'attachment'->>'thumbnail_key')) WHERE NOT recalled AND content->'attachment'->>'thumbnail_key' IS NOT NULL;
