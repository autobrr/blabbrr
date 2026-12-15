ALTER TABLE buffers ADD COLUMN sealed_through INTEGER NOT NULL DEFAULT 0;
CREATE TABLE history_blocks (
    id INTEGER PRIMARY KEY,
    buffer_id INTEGER NOT NULL REFERENCES buffers (id) ON DELETE CASCADE,
    first_id INTEGER NOT NULL,
    last_id INTEGER NOT NULL,
    min_ts INTEGER NOT NULL,
    max_ts INTEGER NOT NULL,
    records INTEGER NOT NULL,
    raw_bytes INTEGER NOT NULL,
    summary BLOB,
    data BLOB NOT NULL,
    CHECK (first_id BETWEEN 1 AND last_id AND last_id - first_id < 262144),
    CHECK (records BETWEEN 1 AND 256 AND raw_bytes BETWEEN 1 AND 65536),
    CHECK (min_ts <= max_ts)
);
CREATE INDEX history_blocks_last ON history_blocks (last_id);
CREATE INDEX history_blocks_buffer ON history_blocks (buffer_id, last_id);
ALTER TABLE message_log ALTER COLUMN text DROP NOT NULL;
ALTER TABLE message_log ADD COLUMN block_id INTEGER REFERENCES history_blocks (id);
ALTER TABLE message_log ADD COLUMN original_bytes INTEGER;
CREATE TRIGGER validate_history_insert BEFORE INSERT ON message_log
WHEN NEW.block_id IS NOT NULL OR NEW.text IS NULL OR NEW.original_bytes IS NOT NULL
BEGIN
    SELECT raise(ABORT, 'incoming messages require text');
END;
CREATE TRIGGER validate_history_update BEFORE UPDATE OF text, style, block_id, original_bytes ON message_log
WHEN (NEW.block_id IS NULL) != (NEW.text IS NOT NULL)
    OR (NEW.block_id IS NULL) != (NEW.original_bytes IS NULL)
    OR (NEW.block_id IS NOT NULL AND NEW.style IS NOT NULL)
BEGIN
    SELECT raise(ABORT, 'message must have exactly one payload');
END;
CREATE TABLE history_block_counts (
    block_id INTEGER PRIMARY KEY REFERENCES history_blocks(id) ON DELETE CASCADE,
    summary BLOB NOT NULL
);
CREATE TRIGGER invalidate_message_counts AFTER UPDATE OF flags, received, ts, client_tag ON message_log
WHEN OLD.block_id IS NOT NULL
BEGIN
    DELETE FROM history_block_counts WHERE block_id=OLD.block_id;
END;
CREATE TRIGGER invalidate_block_counts AFTER UPDATE OF records ON history_blocks
BEGIN
    DELETE FROM history_block_counts WHERE block_id=OLD.id;
END;

CREATE TABLE history_names(
    id INTEGER PRIMARY KEY,
    name TEXT UNIQUE NOT NULL,
    uses INTEGER NOT NULL DEFAULT 0 CHECK(uses>=0)
);
CREATE TABLE history_block_filters (
    stripe INTEGER PRIMARY KEY CHECK(stripe>=0),
    summary BLOB NOT NULL,
    catalog BLOB
);
CREATE TABLE history_block_masks (
    stripe INTEGER NOT NULL REFERENCES history_block_filters(stripe) ON DELETE CASCADE,
    page INTEGER NOT NULL,
    bits BLOB NOT NULL,
    PRIMARY KEY (stripe, page)
);
CREATE TRIGGER invalidate_new_filter AFTER INSERT ON history_blocks
BEGIN
    DELETE FROM history_block_filters WHERE stripe=(NEW.last_id-1)/262144;
END;
CREATE TRIGGER invalidate_changed_filter AFTER UPDATE OF data, last_id ON history_blocks
BEGIN
    DELETE FROM history_block_filters WHERE stripe IN ((OLD.last_id-1)/262144, (NEW.last_id-1)/262144);
END;
CREATE TRIGGER invalidate_removed_filter AFTER DELETE ON history_blocks
BEGIN
    DELETE FROM history_block_filters WHERE stripe=(OLD.last_id-1)/262144;
END;
PRAGMA user_version = 2;
