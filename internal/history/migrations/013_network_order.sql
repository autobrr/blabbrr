ALTER TABLE networks ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
UPDATE networks SET position = id;
