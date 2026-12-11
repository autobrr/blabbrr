CREATE TABLE networks (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    name   TEXT NOT NULL UNIQUE,
    config TEXT NOT NULL
);

CREATE TABLE buffers (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    folded     TEXT    NOT NULL,
    kind       TEXT    NOT NULL,
    muted      INTEGER NOT NULL DEFAULT 0,
    read_upto  INTEGER NOT NULL DEFAULT 0,
    UNIQUE (network_id, folded)
);

CREATE TABLE messages (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    buffer_id   INTEGER NOT NULL REFERENCES buffers (id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    kind        TEXT    NOT NULL,
    nick        TEXT    NOT NULL,
    nick_folded TEXT    NOT NULL,
    text        TEXT    NOT NULL,
    flags       INTEGER NOT NULL DEFAULT 0,
    msgid       TEXT,
    client_tag  TEXT,
    reply_to    INTEGER,
    reply_kind  TEXT,
    reply_lead  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX messages_buffer ON messages (buffer_id, id);
CREATE INDEX messages_buffer_nick ON messages (buffer_id, nick_folded, id);
CREATE UNIQUE INDEX messages_client_tag ON messages (client_tag) WHERE client_tag IS NOT NULL;
CREATE INDEX messages_msgid ON messages (buffer_id, msgid) WHERE msgid IS NOT NULL;
CREATE INDEX messages_mentions ON messages (id) WHERE flags & 2 != 0;
CREATE INDEX messages_buffer_mentions ON messages (buffer_id, id) WHERE flags & 2 != 0;

CREATE VIRTUAL TABLE messages_fts USING fts5 (
    text,
    content = 'messages',
    content_rowid = 'id',
    tokenize = 'trigram',
    detail = none
);
