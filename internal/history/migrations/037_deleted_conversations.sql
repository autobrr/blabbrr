ALTER TABLE buffers ADD COLUMN deleting INTEGER NOT NULL DEFAULT 0;
-- Removing a compressed block checks message_log.block_id for rows that still
-- point at it. Without this index each check reads the whole table.
CREATE INDEX IF NOT EXISTS messages_archived ON message_log (block_id) WHERE block_id IS NOT NULL;
