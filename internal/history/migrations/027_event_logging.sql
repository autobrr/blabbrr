ALTER TABLE history_settings ADD COLUMN event_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE history_settings ADD COLUMN event_logging TEXT;
ALTER TABLE networks ADD COLUMN event_logging TEXT;
ALTER TABLE buffers ADD COLUMN event_logging TEXT;
