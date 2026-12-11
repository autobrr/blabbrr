ALTER TABLE messages ADD COLUMN speaker TEXT;
ALTER TABLE messages ADD COLUMN cut INTEGER NOT NULL DEFAULT 0;

CREATE TABLE relays (
    buffer_id   INTEGER NOT NULL REFERENCES buffers (id) ON DELETE CASCADE,
    nick_folded TEXT    NOT NULL,
    shape       TEXT    NOT NULL,
    chosen      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (buffer_id, nick_folded)
) WITHOUT ROWID;
