ALTER TABLE message_log ADD COLUMN userhost TEXT;
ALTER TABLE message_log ADD COLUMN account TEXT;
ALTER TABLE message_log ADD COLUMN command TEXT;
ALTER TABLE message_log ADD COLUMN reply_msgid TEXT;
CREATE TABLE auto_away (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    enabled INTEGER NOT NULL,
    message TEXT NOT NULL,
    delay   INTEGER NOT NULL
);
