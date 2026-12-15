ALTER TABLE messages RENAME TO message_log;
CREATE TABLE search_ranges (
    first_id INTEGER PRIMARY KEY CHECK (first_id > 0),
    last_id INTEGER NOT NULL CHECK (last_id >= first_id)
);
INSERT INTO search_ranges VALUES (1, max(250000, coalesce((SELECT seq FROM sqlite_sequence WHERE name='message_log'), 0)));

CREATE VIEW messages AS
    SELECT id, text FROM message_log
    WHERE flags & 8 != 0 AND id <= (SELECT last_id FROM search_ranges WHERE first_id = 1);

ALTER TABLE migrations RENAME COLUMN filename TO script;
PRAGMA user_version = 1;
