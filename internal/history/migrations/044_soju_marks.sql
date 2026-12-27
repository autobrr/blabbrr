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

WITH clock AS (SELECT CAST(strftime('%s', 'now') AS INTEGER) * 1000 AS now),
looks AS MATERIALIZED (
    SELECT network_id, coalesce((SELECT min(first_id) FROM receipt_windows WHERE started > max(at - 60000, floor) / 1000 - 3600), 1) AS first_id
    FROM soju_marks
),
doubts AS MATERIALIZED (
    SELECT network_id, (
        SELECT after.time + 60000 FROM (
            SELECT id, coalesce(received * 1000, now) AS time FROM message_log, clock
            WHERE id > looks.first_id AND buffer_id NOT IN (SELECT id FROM buffers WHERE deleting)
            UNION ALL SELECT first_id, now FROM reserved_ids, clock
            UNION ALL SELECT seq + 1, now FROM sqlite_sequence, clock WHERE name = 'message_log'
        ) after
        WHERE after.id > looks.first_id
            AND NOT EXISTS (SELECT 1 FROM message_log m WHERE m.id = after.id - 1 AND m.buffer_id NOT IN (SELECT id FROM buffers WHERE deleting))
            AND NOT EXISTS (SELECT 1 FROM reserved_ids WHERE after.id - 1 >= first_id AND after.id - 1 < lowest_id)
        ORDER BY after.id DESC LIMIT 1
    ) AS until
    FROM looks
)
UPDATE soju_marks SET chats = json_object('doubt', doubts.until)
FROM doubts WHERE doubts.network_id = soju_marks.network_id AND doubts.until IS NOT NULL;
