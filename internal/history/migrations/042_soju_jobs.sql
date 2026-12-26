CREATE TABLE soju_jobs (
    network_id INTEGER PRIMARY KEY REFERENCES networks (id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    state      TEXT    NOT NULL,
    reason     TEXT    NOT NULL DEFAULT '',
    source     TEXT    NOT NULL DEFAULT '',
    listed     INTEGER NOT NULL DEFAULT 0,
    partial    INTEGER NOT NULL DEFAULT 0,
    chats      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE soju_job_chats (
    network_id INTEGER NOT NULL REFERENCES soju_jobs (network_id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    latest     INTEGER NOT NULL,
    buffer_id  INTEGER NOT NULL DEFAULT 0,
    reveal     INTEGER NOT NULL DEFAULT 0,
    fetched    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (network_id, name)
) WITHOUT ROWID;

CREATE INDEX soju_job_chats_by_buffer ON soju_job_chats (buffer_id) WHERE reveal;

ALTER TABLE buffers ADD COLUMN added_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE buffers ADD COLUMN imported INTEGER NOT NULL DEFAULT 0;
