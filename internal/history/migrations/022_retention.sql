ALTER TABLE messages ADD COLUMN received INTEGER;
ALTER TABLE networks ADD COLUMN retention TEXT;
ALTER TABLE buffers ADD COLUMN retention TEXT;
ALTER TABLE buffers ADD COLUMN channel_type TEXT NOT NULL DEFAULT 'auto'
    CHECK (channel_type IN ('auto', 'announce', 'chat'));
ALTER TABLE buffers ADD COLUMN history_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE buffers ADD COLUMN expired_through INTEGER NOT NULL DEFAULT 0;

CREATE TABLE history_settings (
    id           INTEGER PRIMARY KEY CHECK (id = 1),
    revision     INTEGER NOT NULL DEFAULT 0,
    retention    TEXT NOT NULL DEFAULT '{}',
    legacy_head  INTEGER NOT NULL DEFAULT 0,
    expired      INTEGER NOT NULL DEFAULT 0,
    last_check   INTEGER NOT NULL DEFAULT 0
);
INSERT INTO history_settings (id, legacy_head) SELECT 1, coalesce(max(id), 0) FROM messages;

CREATE TABLE receipt_windows (
    first_id INTEGER PRIMARY KEY,
    started  INTEGER NOT NULL
);
CREATE INDEX receipt_windows_time ON receipt_windows (started, first_id);
