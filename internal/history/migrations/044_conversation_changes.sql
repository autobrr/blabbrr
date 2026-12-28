ALTER TABLE buffers ADD COLUMN state_version INTEGER NOT NULL DEFAULT 0;

CREATE TRIGGER buffer_state_changed AFTER UPDATE OF closed, pinned ON buffers
WHEN OLD.closed IS NOT NEW.closed OR OLD.pinned IS NOT NEW.pinned
BEGIN
    UPDATE buffers SET state_version = OLD.state_version + 1 WHERE id = NEW.id;
END;
