ALTER TABLE buffers ADD COLUMN ordinary_unknown INTEGER NOT NULL DEFAULT 0;
UPDATE buffers SET ordinary_unknown = 1 WHERE pinned AND ordinary_rank <= 0;
