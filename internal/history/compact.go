package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type CompactOptions struct {
	All            bool
	Days, Recent   int
	AnnounceSource func(string, string) string
}
type CompactTotals struct {
	Messages, Blocks int64
}

func CompactCopy(ctx context.Context, path, target string, copyFiles func() error, options CompactOptions) (CompactTotals, error) {
	if options.Days < 1 || options.Days > 36500 || options.Recent < 0 || options.Recent > 1000000 || (!options.All && options.AnnounceSource == nil) {
		return CompactTotals{}, errors.New("invalid history compression settings")
	}
	var totals CompactTotals
	err := exportHistory(ctx, path, target, copyFiles, func(ctx context.Context, destination string) error {
		return withExclusiveStore(ctx, destination, func(db *sql.DB) error {
			return compact(ctx, db, options, &totals)
		})
	})
	if err != nil {
		return CompactTotals{}, err
	}
	return totals, nil
}

func compact(ctx context.Context, db *sql.DB, options CompactOptions, totals *CompactTotals) error {
	if err := migrate(ctx, db); err != nil {
		return err
	}
	if err := verifyIndexes(ctx, db); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("read compression settings: %w", err)
	}
	defer rollback(tx)
	current, err := storage(ctx, tx, options.AnnounceSource)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("finish compression settings: %w", err)
	}
	segments, err := searchRanges(ctx, db, 1, newestPossibleID)
	if err != nil {
		return err
	}
	for _, r := range segments {
		if _, err := db.ExecContext(ctx, r.sql("INSERT INTO $index($index) VALUES('delete-all')")); err != nil {
			return fmt.Errorf("prepare new search index: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, "CREATE TEMP TABLE compact_rows (id INTEGER PRIMARY KEY, block INTEGER NOT NULL)"); err != nil {
		return fmt.Errorf("create compression workspace: %w", err)
	}
	var jobs []SealRequest
	cutoff := time.Now().UTC().AddDate(0, 0, -options.Days)
	for _, room := range current.Rooms {
		if !options.All && room.Type != "announce" && (room.Type != "auto" || room.DetectedBy == "") {
			continue
		}
		request := SealRequest{Buffer: room.ID, Cutoff: cutoff, Revision: current.Revision}
		if err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM message_log WHERE buffer_id=? ORDER BY id DESC LIMIT 1 OFFSET ?),0)`, room.ID, options.Recent).Scan(&request.Through); err != nil {
			return fmt.Errorf("read recent messages: %w", err)
		}
		if request.Through > 0 {
			jobs = append(jobs, request)
		}
	}
	var start domain.MessageID
	for len(jobs) > 0 {
		var first domain.MessageID
		if err := db.QueryRowContext(ctx, "SELECT coalesce(min(id),0) FROM message_log WHERE id>?", start).Scan(&first); err != nil {
			return fmt.Errorf("read next compression window: %w", err)
		}
		if first == 0 {
			break
		}
		start = (first - 1) / blockSpan * blockSpan
		end := start + blockSpan
		active := jobs[:0]
		for _, request := range jobs {
			if request.Through > end {
				active = append(active, request)
				request.Through = end
			}
			for {
				done, err := compactBatch(ctx, db, request, totals)
				if err != nil {
					return err
				}
				if done {
					break
				}
			}
		}
		if err := updateCompressedRows(ctx, db, start, end); err != nil {
			return err
		}
		jobs, start = active, end
	}
	for _, r := range segments {
		if r.first > 1 {
			remaining, err := hasUncompressed(ctx, db, r.first-1, r.last+1, true)
			if err != nil {
				return err
			}
			if !remaining {
				if err := r.retire(ctx, db); err != nil {
					return err
				}
				continue
			}
		}
		if _, err := db.ExecContext(ctx, r.sql("INSERT INTO $index($index) VALUES('rebuild')")); err != nil {
			return fmt.Errorf("index recent messages: %w", err)
		}
	}
	if totals.Messages > 0 {
		if err := shareLabels(ctx, db); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS messages_archived ON message_log (block_id) WHERE block_id IS NOT NULL;
 CREATE INDEX IF NOT EXISTS messages_hot ON message_log (id) WHERE block_id IS NULL;
 CREATE INDEX IF NOT EXISTS messages_hot_rooms ON message_log (buffer_id) WHERE block_id IS NULL;`); err != nil {
			return fmt.Errorf("index recent history: %w", err)
		}
	}
	if err := indexGroups(ctx, db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("compact history copy: %w", err)
	}
	return nil
}

func compactBatch(ctx context.Context, db *sql.DB, request SealRequest, totals *CompactTotals) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("open compressed copy: %w", err)
	}
	defer rollback(tx)
	var done bool
	for range 32 {
		source, err := readBlock(ctx, tx, request)
		if err != nil {
			return false, err
		}
		if source.through == 0 {
			done = true
			break
		}
		if len(source.lines) > 0 {
			b, err := encodeBlock(source.lines)
			if err != nil {
				return false, err
			}
			if b.storageSize() < b.raw {
				if err := installBlock(ctx, tx, request.Buffer, source, b, false); err != nil {
					return false, err
				}
				totals.Messages += int64(len(source.lines))
				totals.Blocks++
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE buffers SET sealed_through=? WHERE id=?", source.through, request.Buffer); err != nil {
			return false, fmt.Errorf("advance compression position: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("write compressed copy: %w", err)
	}
	return done, nil
}

func updateCompressedRows(ctx context.Context, db *sql.DB, start, end domain.MessageID) error {
	const step = 16384
	for first := start; first < end; first += step {
		if _, err := db.ExecContext(ctx, `UPDATE message_log SET block_id=(SELECT block FROM compact_rows WHERE id=message_log.id),text=NULL,style=NULL,
		 original_bytes=length(CAST(text AS BLOB))+coalesce(length(CAST(style AS BLOB)),0)
		 WHERE id IN (SELECT id FROM compact_rows WHERE id>?1 AND id<=?2) AND block_id IS NULL`, first, first+step); err != nil {
			return fmt.Errorf("update compressed message rows: %w", err)
		}
	}
	_, err := db.ExecContext(ctx, "DELETE FROM compact_rows")
	return err
}
