CREATE TABLE soju_marks (
    network_id INTEGER PRIMARY KEY REFERENCES networks (id) ON DELETE CASCADE,
    source     TEXT    NOT NULL DEFAULT '',
    at         INTEGER NOT NULL,
    floor      INTEGER NOT NULL,
    saved_at   INTEGER NOT NULL,
    chats      TEXT    NOT NULL DEFAULT '{}'
);

INSERT INTO soju_marks (network_id, at, floor, saved_at)
SELECT network_id, max(newest), min(oldest), max(newest) FROM (
    SELECT b.network_id,
        (SELECT m.ts FROM message_log m WHERE m.buffer_id = b.id AND m.flags & 72 = 8 AND m.ts <= CAST(strftime('%s', 'now') AS INTEGER) * 1000 ORDER BY m.ts DESC LIMIT 1) AS newest,
        (SELECT m.ts FROM message_log m WHERE m.buffer_id = b.id ORDER BY m.ts LIMIT 1) AS oldest
    FROM buffers b WHERE NOT b.deleting
)
WHERE newest IS NOT NULL
GROUP BY network_id;
