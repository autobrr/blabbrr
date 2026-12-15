ALTER TABLE search_ranges ADD COLUMN discarded INTEGER NOT NULL DEFAULT 0;
CREATE TABLE history_group_queue (
    revision INTEGER PRIMARY KEY AUTOINCREMENT,
    stripe INTEGER NOT NULL UNIQUE
);
CREATE TRIGGER queue_inserted_block AFTER INSERT ON history_blocks
BEGIN
    INSERT INTO history_group_queue(stripe) VALUES ((NEW.last_id - 1) / 262144)
        ON CONFLICT(stripe) DO UPDATE SET revision=excluded.revision;
END;
CREATE TRIGGER queue_removed_block AFTER DELETE ON history_blocks
BEGIN
    INSERT INTO history_group_queue(stripe) VALUES ((OLD.last_id - 1) / 262144)
        ON CONFLICT(stripe) DO UPDATE SET revision=excluded.revision;
END;
CREATE TRIGGER queue_changed_block AFTER UPDATE OF data, last_id ON history_blocks
BEGIN
    INSERT INTO history_group_queue(stripe) VALUES ((OLD.last_id - 1) / 262144), ((NEW.last_id - 1) / 262144)
        ON CONFLICT(stripe) DO UPDATE SET revision=excluded.revision;
END;
