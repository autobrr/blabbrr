ALTER TABLE buffers ADD COLUMN mentions_excluded INTEGER;
ALTER TABLE buffers ADD COLUMN mentions_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE buffers ADD COLUMN mentions_through INTEGER NOT NULL DEFAULT 0;
UPDATE buffers SET history_version = history_version + 1, mentions_version = 1,
    mentions_through = (SELECT coalesce(max(id), 0) FROM message_log)
WHERE kind = 'server';
