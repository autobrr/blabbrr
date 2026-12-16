package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type DiskUsage struct {
	Compression                                                       string
	Packed                                                            int64
	Database, WAL, Reusable, Messages, Search, Indexes, Other, Blocks int64
}

func existingStore(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("find the database: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("expected an existing blabbrr database file")
	}
	return nil
}

func openInspection(ctx context.Context, path string) (*sql.DB, error) {
	if err := existingStore(path); err != nil {
		return nil, err
	}
	if err := registerFunctions(); err != nil {
		return nil, err
	}
	db, err := openReader(path)
	if err != nil {
		return nil, fmt.Errorf("open the database for inspection: %w", err)
	}
	if err := checkFormat(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func (p compressionIndexes) description() string {
	if p.ready() {
		return "ready"
	}
	if p.incremental {
		return fmt.Sprintf("preparing through ID %d of %d", p.through, p.target)
	}
	return "not prepared"
}

func CompressionProgress(ctx context.Context, path string) (indexes string, blocks int64, err error) {
	db, err := openInspection(ctx, path)
	if err != nil {
		return "", 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	state, err := compressionStatus(ctx, db)
	if err != nil {
		return "", 0, err
	}
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='history_blocks')").Scan(&exists); err != nil {
		return "", 0, err
	}
	if exists {
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM history_blocks").Scan(&blocks); err != nil {
			return "", 0, fmt.Errorf("count compressed blocks: %w", err)
		}
	}
	return state.description(), blocks, nil
}

func Inspect(ctx context.Context, path string) (usage DiskUsage, err error) {
	db, err := openInspection(ctx, path)
	if err != nil {
		return usage, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	err = db.QueryRowContext(ctx, `SELECT
  coalesce(sum(pgsize) FILTER (WHERE name IN ('messages','message_log')),0),
  coalesce(sum(pgsize) FILTER (WHERE name GLOB 'messages_fts_*'),0),
  coalesce(sum(pgsize) FILTER (WHERE name GLOB 'messages_*' AND name NOT GLOB 'messages_fts_*'),0),
  coalesce(sum(pgsize) FILTER (WHERE name GLOB 'history_block*'),0),
  coalesce(sum(pgsize) FILTER (WHERE name NOT GLOB 'history_block*' AND name NOT IN ('messages','message_log') AND name NOT GLOB 'messages_*'),0),
  (SELECT page_size FROM pragma_page_size)*(SELECT freelist_count FROM pragma_freelist_count)
 FROM dbstat WHERE aggregate=TRUE`).Scan(&usage.Messages, &usage.Search, &usage.Indexes, &usage.Blocks, &usage.Other, &usage.Reusable)
	if err != nil {
		return usage, fmt.Errorf("inspect database pages: %w", err)
	}
	state, err := compressionStatus(ctx, db)
	if err != nil {
		return usage, err
	}
	usage.Compression = state.description()
	if usage.Blocks != 0 {
		if err := db.QueryRowContext(ctx, "SELECT coalesce(sum(records),0) FROM history_blocks").Scan(&usage.Packed); err != nil {
			return usage, fmt.Errorf("read compressed message count: %w", err)
		}
	}
	if usage.Database, err = fileSize(path); err != nil {
		return usage, err
	}
	usage.WAL, err = fileSize(path + "-wal")
	return usage, err
}

func checkFormat(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read history format: %w", err)
	}
	if version < 0 || version > 3 {
		return fmt.Errorf("history format %d requires a newer version of blabbrr", version)
	}
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name IN ('networks','buffers','messages','messages_fts','migrations')`).Scan(&tables); err != nil {
		return fmt.Errorf("read history schema: %w", err)
	}
	if tables != 5 {
		return errors.New("expected a blabbrr database")
	}
	return nil
}

func withExclusiveStore(ctx context.Context, path string, work func(*sql.DB) error) error {
	return withLockedStore(ctx, path, true, work)
}

func withLockedStore(ctx context.Context, path string, enableWAL bool, work func(*sql.DB) error) (err error) {
	if err := existingStore(path); err != nil {
		return err
	}
	if err := registerFunctions(); err != nil {
		return err
	}
	db, err := openLocked(path, enableWAL)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if _, err := db.ExecContext(ctx, "BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return inUse(fmt.Errorf("lock the database: %w", err))
	}
	if err := checkFormat(ctx, db); err != nil {
		return err
	}
	return work(db)
}

func PrepareRename(ctx context.Context, path string) error {
	return withLockedStore(ctx, path, false, func(db *sql.DB) error {
		return truncateJournal(ctx, db)
	})
}

func truncateJournal(ctx context.Context, db queryer) error {
	var busy, frames, written int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &written); err != nil {
		return inUse(err)
	}
	if busy != 0 || frames != written {
		return ErrInUse
	}
	return nil
}

func Backup(ctx context.Context, path, target string, copyFiles func() error) error {
	return exportHistory(ctx, path, target, copyFiles, nil)
}

func exportHistory(ctx context.Context, path, target string, copyFiles func() error, compact func(context.Context, string) error) error {
	return withExclusiveStore(ctx, path, func(db *sql.DB) error {
		if err := copyDatabase(ctx, db, target); err != nil {
			return err
		}
		if compact != nil {
			if err := compact(ctx, target); err != nil {
				return err
			}
		}
		if err := copyFiles(); err != nil {
			return err
		}
		return Verify(ctx, target)
	})
}

func copyDatabase(ctx context.Context, db *sql.DB, target string) error {
	dest, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create backup file: %w", err)
	}
	if err := dest.Close(); err != nil {
		return err
	}
	loc := url.URL{Scheme: "file", Path: filepath.ToSlash(target)}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", loc.String()); err != nil {
		return fmt.Errorf("copy the database: %w", err)
	}
	return nil
}

func Verify(ctx context.Context, path string) error {
	return withExclusiveStore(ctx, path, func(db *sql.DB) error {
		var result string
		if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
			return fmt.Errorf("check SQLite pages: %w", err)
		}
		if result != "ok" {
			return errors.New("database integrity check failed")
		}
		var badReference bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&badReference); err != nil {
			return fmt.Errorf("check references: %w", err)
		}
		if badReference {
			return errors.New("history contains broken references")
		}
		return verifyIndexes(ctx, db)
	})
}

func verifyIndexes(ctx context.Context, db *sql.DB) error {
	if err := verifyPreparation(ctx, db); err != nil {
		return err
	}
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read store version: %w", err)
	}
	if version == 0 {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("open legacy search check: %w", err)
		}
		_, err = tx.ExecContext(ctx, `ALTER TABLE messages RENAME TO message_log;
 CREATE VIEW messages AS SELECT id,text FROM message_log WHERE flags & 8!=0;
 INSERT INTO messages_fts(messages_fts,rank) VALUES('integrity-check',1)`)
		if err := errors.Join(err, tx.Rollback()); err != nil {
			return fmt.Errorf("check legacy search postings: %w", err)
		}
		return nil
	}
	segments, err := searchRanges(ctx, db, 1, newestPossibleID)
	if err != nil {
		return err
	}
	if len(segments) == 0 || segments[0].first != 1 {
		return errors.New("missing initial search range")
	}
	for i, segment := range segments {
		if i != 0 && segment.first <= segments[i-1].last {
			return errors.New("overlapping search ranges")
		}
		name := segment.name()
		if _, err := db.ExecContext(ctx, segment.sql(`INSERT INTO $index($index,rank) VALUES('integrity-check',1)`)); err != nil {
			return fmt.Errorf("check search index %s against messages: %w", name, err)
		}
	}
	var covered domain.MessageID
	for _, segment := range segments {
		if covered+1 < segment.first {
			if err := checkUnindexed(ctx, db, covered, segment.first, version >= 2); err != nil {
				return err
			}
		}
		covered = segment.last
	}
	if err := checkUnindexed(ctx, db, covered, newestPossibleID, version >= 2); err != nil {
		return err
	}
	if version >= 2 {
		if err := checkLabels(ctx, db, false); err != nil {
			return err
		}
		return verifyBlocks(ctx, db)
	}
	return nil
}

func checkUnindexed(ctx context.Context, db *sql.DB, from, to domain.MessageID, blocks bool) error {
	found, err := hasUncompressed(ctx, db, from, to, blocks)
	if err != nil {
		return err
	}
	if found {
		return errors.New("search ranges do not cover every conversation")
	}
	return nil
}

func hasUncompressed(ctx context.Context, db *sql.DB, from, to domain.MessageID, blocks bool) (bool, error) {
	condition := "flags & 8!=0 AND id>? AND id<?"
	if blocks {
		condition += " AND block_id IS NULL"
	}
	var found bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM message_log WHERE "+condition+")", from, to).Scan(&found); err != nil {
		return false, fmt.Errorf("check index coverage: %w", err)
	}
	return found, nil
}
