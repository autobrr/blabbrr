package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const preparationBatch = 2048

type compressionIndexes struct {
	native, incremental bool
	through, target     domain.MessageID
}

func (p compressionIndexes) ready() bool { return p.native || p.usePlainIndex() }

func (p compressionIndexes) usePlainIndex() bool {
	return !p.native && p.incremental && p.through == p.target
}

func compressionStatus(ctx context.Context, db queryer) (compressionIndexes, error) {
	var p compressionIndexes
	err := db.QueryRowContext(ctx, `SELECT
 count(*) FILTER(WHERE type='index' AND name IN ('messages_hot','messages_hot_rooms','messages_archived'))=3,
 count(*) FILTER(WHERE type='table' AND name='history_preparation')=1 FROM sqlite_schema`).Scan(&p.native, &p.incremental)
	if err == nil && p.incremental {
		err = db.QueryRowContext(ctx, "SELECT through_id,target_id FROM history_preparation WHERE id=1").Scan(&p.through, &p.target)
	}
	if err != nil {
		return p, fmt.Errorf("read compression progress: %w", err)
	}
	return p, nil
}

func (s *Store) prepareCompression(ctx context.Context) (bool, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer rollback(tx)
	state, err := compressionStatus(ctx, tx)
	if err != nil || state.ready() {
		return state.ready(), err
	}
	if !s.maintenanceReady() {
		return false, nil
	}
	if !state.incremental {
		var large bool
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0),EXISTS(SELECT 1 FROM message_log LIMIT 1 OFFSET ?) FROM message_log", preparationBatch).Scan(&state.target, &large); err != nil {
			return false, fmt.Errorf("read initial history size: %w", err)
		}
		if !large {
			if err := createCompressionIndexes(ctx, tx); err != nil {
				return false, err
			}
			return true, tx.Commit()
		}
		if err := prepareBlockKeys(ctx, tx); err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, incrementalIndexes); err != nil {
			return false, fmt.Errorf("start compression preparation: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO history_preparation VALUES(1,0,?)", state.target); err != nil {
			return false, err
		}
	}
	var end domain.MessageID
	err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM message_log
 WHERE id>?1 AND id<=?2 ORDER BY id LIMIT 1 OFFSET ?3),?2)`, state.through, state.target, preparationBatch-1).Scan(&end)
	if err != nil {
		return false, fmt.Errorf("read compression batch: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO messages_plain(id,buffer_id)
 SELECT id,buffer_id FROM message_log WHERE id>? AND id<=? AND block_id IS NULL ORDER BY id`, state.through, end); err != nil {
		return false, fmt.Errorf("index recent messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE history_preparation SET through_id=? WHERE id=1", end); err != nil {
		return false, fmt.Errorf("save compression progress: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit compression preparation: %w", err)
	}
	s.wrote(1)
	return end == state.target, nil
}

const incrementalIndexes = `CREATE TABLE history_preparation(
 id INTEGER PRIMARY KEY CHECK(id=1), through_id INTEGER NOT NULL, target_id INTEGER NOT NULL CHECK(through_id BETWEEN 0 AND target_id));
 CREATE TABLE messages_plain(id INTEGER PRIMARY KEY,buffer_id INTEGER NOT NULL);
 CREATE INDEX messages_plain_rooms ON messages_plain(buffer_id);
 CREATE TRIGGER plain_insert AFTER INSERT ON message_log WHEN NEW.block_id IS NULL BEGIN
   INSERT INTO messages_plain(id,buffer_id) VALUES(NEW.id,NEW.buffer_id);
 END;
 CREATE TRIGGER plain_delete AFTER DELETE ON message_log WHEN OLD.block_id IS NULL BEGIN
   DELETE FROM messages_plain WHERE id=OLD.id;
 END;
 CREATE TRIGGER plain_update AFTER UPDATE OF id,buffer_id,block_id ON message_log BEGIN
   DELETE FROM messages_plain WHERE id=OLD.id;
   INSERT INTO messages_plain(id,buffer_id) SELECT NEW.id,NEW.buffer_id WHERE NEW.block_id IS NULL;
 END;`

func verifyPreparation(ctx context.Context, db *sql.DB) error {
	p, err := compressionStatus(ctx, db)
	if err != nil || !p.incremental {
		return err
	}
	var wrong bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages_plain p LEFT JOIN message_log m ON m.id=p.id
 WHERE m.id IS NULL OR m.buffer_id<>p.buffer_id OR m.block_id IS NOT NULL)
 OR EXISTS(SELECT 1 FROM message_log m WHERE (m.id<=? OR m.id>?) AND block_id IS NULL
 AND NOT EXISTS(SELECT 1 FROM messages_plain p WHERE p.id=m.id))`, p.through, p.target).Scan(&wrong); err != nil {
		return fmt.Errorf("check plain message index: %w", err)
	}
	if wrong {
		return errors.New("inconsistent plain message index")
	}
	return nil
}
