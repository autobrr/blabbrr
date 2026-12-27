ALTER TABLE buffers ADD COLUMN ordinary_rank INTEGER NOT NULL DEFAULT 0;
ALTER TABLE buffers ADD COLUMN pinned_rank INTEGER NOT NULL DEFAULT 0;

WITH pins AS (
    SELECT b.id, row_number() OVER (
        ORDER BY n.position, n.id, b.kind = 'query', b.position <= 0, b.position, blabbrr_lower(b.name), b.id
    ) AS place
    FROM buffers b JOIN networks n ON n.id = b.network_id
    WHERE b.pinned AND b.kind != 'server' AND NOT b.deleting
)
UPDATE buffers SET pinned_rank = pins.place FROM pins WHERE pins.id = buffers.id;

WITH channels AS (
    SELECT id, max(position) OVER (PARTITION BY network_id) > 0 AS arranged, row_number() OVER (
        PARTITION BY network_id ORDER BY position <= 0, position, blabbrr_lower(name), id
    ) AS place
    FROM buffers WHERE kind = 'channel' AND NOT pinned AND NOT deleting
)
UPDATE buffers SET ordinary_rank = channels.place FROM channels
WHERE channels.id = buffers.id AND channels.arranged;

WITH direct AS (
    SELECT b.id, b.position, row_number() OVER (
        ORDER BY n.position, n.id, b.position <= 0, b.position, blabbrr_lower(b.name), b.id
    ) AS place, row_number() OVER (ORDER BY blabbrr_lower(b.name), b.id) AS alphabetical
    FROM buffers b JOIN networks n ON n.id = b.network_id
    WHERE b.kind = 'query' AND NOT b.pinned AND NOT b.deleting
)
UPDATE buffers SET ordinary_rank = direct.place FROM direct
WHERE direct.id = buffers.id AND EXISTS (SELECT 1 FROM direct WHERE position > 0 OR place != alphabetical);

WITH peers AS (
    SELECT id, CASE WHEN pinned THEN pinned_rank ELSE ordinary_rank END AS place, row_number() OVER (
        PARTITION BY network_id, kind, pinned ORDER BY CASE WHEN pinned THEN pinned_rank ELSE ordinary_rank END
    ) AS position
    FROM buffers WHERE kind != 'server' AND NOT deleting
)
UPDATE buffers SET position = CASE WHEN peers.place > 0 THEN peers.position ELSE 0 END
FROM peers WHERE peers.id = buffers.id;
