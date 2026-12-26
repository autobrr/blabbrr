CREATE TABLE soju_moves (
    network_id INTEGER PRIMARY KEY REFERENCES networks (id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    state      TEXT    NOT NULL,
    reason     TEXT    NOT NULL DEFAULT '',
    untrusted  TEXT    NOT NULL DEFAULT '',
    source     TEXT    NOT NULL,
    fetched    INTEGER NOT NULL DEFAULT 0,
    paused     INTEGER NOT NULL DEFAULT 0,
    owed       INTEGER NOT NULL DEFAULT 0,
    channels   TEXT    NOT NULL DEFAULT '[]',
    plan       TEXT    NOT NULL DEFAULT ''
);

ALTER TABLE message_log ADD COLUMN echoed_ts INTEGER;
ALTER TABLE message_log ADD COLUMN echoed_after INTEGER;
