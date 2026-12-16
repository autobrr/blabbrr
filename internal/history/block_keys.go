package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func prepareBlockKeys(ctx context.Context, tx *sql.Tx) error {
	var empty bool
	if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM history_blocks)
 AND NOT EXISTS(SELECT 1 FROM history_block_counts)
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='history_block_keys')`).Scan(&empty); err != nil {
		return err
	}
	if !empty {
		return nil
	}
	schema, err := emptyBlockTables()
	if err != nil {
		return err
	}
	const separateKeys = `
 DROP TRIGGER invalidate_message_counts;
 DROP TRIGGER invalidate_block_counts;
 DROP TABLE history_block_counts;
 ALTER TABLE history_blocks RENAME TO history_block_keys;
 DROP TABLE history_block_keys;
 CREATE TABLE history_block_keys(id INTEGER PRIMARY KEY,free INTEGER NOT NULL CHECK(free IN (0,1)));
 CREATE INDEX history_block_free ON history_block_keys(id) WHERE free=1;
 `
	for _, statement := range []string{separateKeys, schema, blockKeyTriggers} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("prepare bounded block cleanup: %w", err)
		}
	}
	return nil
}

func emptyBlockTables() (string, error) {
	var schema strings.Builder
	for _, part := range [][3]string{
		{"025_history_blocks.sql", "CREATE TABLE history_blocks (", "ALTER TABLE message_log"},
		{"025_history_blocks.sql", "CREATE TABLE history_block_counts (", "CREATE TABLE history_names"},
		{"025_history_blocks.sql", "CREATE TRIGGER invalidate_new_filter", "PRAGMA user_version"},
		{"026_search_cleanup.sql", "CREATE TRIGGER queue_inserted_block", ""},
	} {
		data, err := migrationFiles.ReadFile("migrations/" + part[0])
		if err != nil {
			return "", err
		}
		_, sql, ok := strings.Cut(string(data), part[1])
		if !ok {
			return "", errors.New("missing block table definition")
		}
		if part[2] != "" {
			sql, _, ok = strings.Cut(sql, part[2])
			if !ok {
				return "", errors.New("incomplete block table definition")
			}
		}
		schema.WriteString(part[1])
		schema.WriteString(sql)
	}
	return schema.String(), nil
}

func availableBlockKey(ctx context.Context, tx *sql.Tx) (sql.NullInt64, error) {
	var key sql.NullInt64
	var pooled bool
	if err := tx.QueryRowContext(ctx, hasBlockKeys).Scan(&pooled); err != nil || !pooled {
		return key, err
	}
	err := tx.QueryRowContext(ctx, "SELECT min(id) FROM history_block_keys WHERE free=1").Scan(&key)
	return key, err
}

const hasBlockKeys = "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='history_block_keys')"

func verifyBlockKeys(ctx context.Context, db *sql.DB) error {
	var pooled, wrong bool
	if err := db.QueryRowContext(ctx, hasBlockKeys).Scan(&pooled); err != nil || !pooled {
		return err
	}
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM history_block_keys k
 FULL JOIN history_blocks b ON b.id=k.id WHERE k.id IS NULL OR (b.id IS NULL)<>k.free)`).Scan(&wrong)
	if err != nil {
		return fmt.Errorf("check compressed block keys: %w", err)
	}
	if wrong {
		return errors.New("inconsistent compressed block keys")
	}
	return nil
}

const blockKeyTriggers = `
 CREATE TRIGGER reserve_history_key AFTER INSERT ON history_blocks BEGIN
   INSERT INTO history_block_keys VALUES(NEW.id,0) ON CONFLICT(id) DO UPDATE SET free=0;
 END;
 CREATE TRIGGER check_history_reference BEFORE UPDATE OF block_id,buffer_id,id ON message_log
 WHEN NEW.block_id IS NOT NULL AND NOT EXISTS(
  SELECT 1 FROM history_blocks WHERE id=NEW.block_id AND buffer_id=NEW.buffer_id AND NEW.id BETWEEN first_id AND last_id
 ) BEGIN SELECT raise(ABORT,'invalid history block reference'); END;
 CREATE TRIGGER protect_history_block BEFORE DELETE ON history_blocks
 WHEN EXISTS(SELECT 1 FROM buffers WHERE id=OLD.buffer_id)
 AND EXISTS(SELECT 1 FROM message_log WHERE buffer_id=OLD.buffer_id AND id BETWEEN OLD.first_id AND OLD.last_id AND block_id=OLD.id)
 BEGIN SELECT raise(ABORT,'history block still in use'); END;
 CREATE TRIGGER protect_history_range BEFORE UPDATE OF first_id,last_id,buffer_id,id ON history_blocks
 WHEN NEW.id<>OLD.id OR NEW.buffer_id<>OLD.buffer_id OR EXISTS(
   SELECT 1 FROM message_log WHERE buffer_id=OLD.buffer_id AND id BETWEEN OLD.first_id AND OLD.last_id
   AND block_id=OLD.id AND id NOT BETWEEN NEW.first_id AND NEW.last_id
 ) BEGIN SELECT raise(ABORT,'invalid history block range'); END;
 CREATE TRIGGER release_history_key AFTER DELETE ON history_blocks BEGIN
   UPDATE history_block_keys SET free=1 WHERE id=OLD.id;
 END;
`
