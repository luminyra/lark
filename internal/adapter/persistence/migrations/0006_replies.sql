-- The message a message answers, by its seq in the same conversation; 0
-- for none. A constant default adds the column without rewriting the table.
-- Mentions need no column: they are part of content.
ALTER TABLE messages ADD COLUMN reply_to_seq BIGINT NOT NULL DEFAULT 0;
