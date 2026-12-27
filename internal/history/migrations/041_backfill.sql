CREATE TABLE reserved_ids (
    network_id INTEGER PRIMARY KEY REFERENCES networks (id) ON DELETE CASCADE,
    first_id   INTEGER NOT NULL,
    last_id    INTEGER NOT NULL,
    lowest_id  INTEGER NOT NULL,
    stage      TEXT    NOT NULL DEFAULT '',
    staged     INTEGER NOT NULL DEFAULT 0,
    placed     INTEGER NOT NULL DEFAULT 0,
    skipped    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE backfill_rooms (
    buffer_id  INTEGER PRIMARY KEY,
    network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    place      TEXT    NOT NULL,
    newest     INTEGER NOT NULL DEFAULT 0,
    pages      INTEGER NOT NULL DEFAULT 0,
    complete   INTEGER NOT NULL DEFAULT 0,
    cut        INTEGER,
    placed     INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX backfill_rooms_network ON backfill_rooms (network_id);

CREATE TABLE backfill_lines (
    id          INTEGER PRIMARY KEY,
    network_id  INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    buffer_id   INTEGER NOT NULL,
    sort_ts     INTEGER NOT NULL,
    ts          INTEGER NOT NULL,
    kind        TEXT    NOT NULL,
    nick        TEXT    NOT NULL,
    nick_folded TEXT    NOT NULL,
    text        TEXT    NOT NULL,
    flags       INTEGER NOT NULL,
    msgid       TEXT,
    style       TEXT,
    role        TEXT,
    speaker     TEXT,
    cut         INTEGER NOT NULL,
    userhost    TEXT,
    account     TEXT,
    command     TEXT,
    reply_msgid TEXT,
    live_head   INTEGER NOT NULL
);

CREATE INDEX backfill_lines_order ON backfill_lines (network_id, sort_ts, buffer_id, id);
CREATE INDEX backfill_lines_room ON backfill_lines (buffer_id);

CREATE TABLE backfill_replies (
    buffer_id  INTEGER NOT NULL REFERENCES buffers (id) ON DELETE CASCADE,
    msgid      TEXT    NOT NULL,
    message_id INTEGER NOT NULL,
    PRIMARY KEY (buffer_id, msgid, message_id)
) WITHOUT ROWID;
