package history

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const messagesPerIndex = 250_000

type searchRange struct {
	first, last domain.MessageID
}

func (r searchRange) name() string {
	if r.first <= 1 {
		return "messages_fts"
	}
	return "messages_fts_" + strconv.FormatInt(int64(r.first), 10)
}

func (r searchRange) view() string {
	if r.first == 1 {
		return "messages"
	}
	return "search_content_" + strconv.FormatInt(int64(r.first), 10)
}

func (r searchRange) sql(statement string) string {
	return strings.ReplaceAll(statement, "$index", r.name())
}

func rangeBefore(ctx context.Context, db queryer, before domain.MessageID) (searchRange, error) {
	var r searchRange
	err := db.QueryRowContext(ctx, `SELECT first_id,last_id FROM search_ranges WHERE first_id<? ORDER BY first_id DESC LIMIT 1`, before).Scan(&r.first, &r.last)
	if err != nil {
		return searchRange{}, fmt.Errorf("read search range: %w", err)
	}
	return r, nil
}

func rotateSearch(ctx context.Context, tx *sql.Tx, first domain.MessageID) (searchRange, error) {
	return startSearchRange(ctx, tx, searchRange{first: first, last: first + messagesPerIndex - 1})
}

func startSearchRange(ctx context.Context, tx *sql.Tx, r searchRange) (searchRange, error) {
	if _, err := tx.ExecContext(ctx, "INSERT INTO search_ranges(first_id,last_id) VALUES(?,?)", r.first, r.last); err != nil {
		return searchRange{}, fmt.Errorf("start search range: %w", err)
	}
	const schema = `CREATE VIEW $view AS SELECT id,text FROM message_log
 WHERE flags & 8 != 0 AND block_id IS NULL AND id BETWEEN $first AND $last;
 CREATE VIRTUAL TABLE $index USING fts5(text,content='$view',content_rowid='id',tokenize='trigram',detail=none);
 INSERT INTO $index($index,rank) VALUES('pgsz',1000);
 INSERT INTO $index($index,rank) VALUES('crisismerge',64)`
	start := strconv.FormatInt(int64(r.first), 10)
	sql := strings.NewReplacer("$index", r.name(), "$view", r.view(), "$first", start, "$last", strconv.FormatInt(int64(r.last), 10)).Replace(schema)
	if _, err := tx.ExecContext(ctx, sql); err != nil {
		return searchRange{}, fmt.Errorf("create search range: %w", err)
	}
	return r, nil
}

func (a *appender) index(ctx context.Context) error {
	if a.firstText == 0 {
		return nil
	}
	segment, err := rangeBefore(ctx, a.tx, a.firstText+1)
	if err != nil {
		return err
	}
	for first := a.firstText; first <= a.lastText; {
		if first > segment.last {
			segment, err = rotateSearch(ctx, a.tx, first)
			if err != nil {
				return err
			}
		}
		end := min(segment.last, a.lastText)
		if err := segment.add(ctx, a.tx, first, end); err != nil {
			return err
		}
		first = end + 1
	}
	return nil
}

func (r searchRange) add(ctx context.Context, tx *sql.Tx, first, last domain.MessageID) error {
	if _, err := tx.ExecContext(ctx, r.sql(`INSERT INTO $index(rowid,text)
  SELECT id,text FROM message_log WHERE id BETWEEN ? AND ? AND flags & ? !=0 AND block_id IS NULL ORDER BY id`), first, last, flagConversational); err != nil {
		return fmt.Errorf("index message text: %w", err)
	}
	return nil
}

func indexBelow(ctx context.Context, tx *sql.Tx, first, last domain.MessageID) error {
	for last >= first {
		segment, err := rangeBefore(ctx, tx, last+1)
		if err != nil {
			return err
		}
		if segment.last < last {
			segment, err = startSearchRange(ctx, tx, searchRange{first: max(segment.last+1, last-messagesPerIndex+1), last: last})
			if err != nil {
				return err
			}
		}
		if err := segment.add(ctx, tx, max(first, segment.first), last); err != nil {
			return err
		}
		last = segment.first - 1
	}
	return nil
}

func searchRanges(ctx context.Context, db queryer, first, last domain.MessageID) ([]searchRange, error) {
	rows, err := db.QueryContext(ctx, `SELECT first_id,last_id FROM search_ranges WHERE last_id>=? AND first_id<=? ORDER BY first_id`, first, last)
	if err != nil {
		return nil, fmt.Errorf("read affected search ranges: %w", err)
	}
	return collect(rows, func(row *sql.Rows) (searchRange, error) {
		var r searchRange
		err := row.Scan(&r.first, &r.last)
		return r, err
	})
}

func removePostings(ctx context.Context, tx *sql.Tx, first, last domain.MessageID, where string, args ...any) error {
	segments, err := searchRanges(ctx, tx, first, last)
	if err != nil {
		return err
	}
	for _, segment := range segments {
		sql := segment.sql(`INSERT INTO $index($index,rowid,text)
  SELECT 'delete',id,text FROM message_log ` + where + ` AND flags & ? !=0 AND block_id IS NULL AND id BETWEEN ? AND ?`)
		result, err := tx.ExecContext(ctx, sql, append(args, flagConversational, segment.first, segment.last)...)
		if err != nil {
			return fmt.Errorf("remove search text: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("count removed search entries: %w", err)
		}
		if n > 0 && segment.last-segment.first < messagesPerIndex {
			if _, err := tx.ExecContext(ctx, "UPDATE search_ranges SET discarded=discarded+? WHERE first_id=?", n, segment.first); err != nil {
				return fmt.Errorf("mark search index for cleanup: %w", err)
			}
		}
	}
	return nil
}

func refreshSearchViews(ctx context.Context, tx *sql.Tx) error {
	segments, err := searchRanges(ctx, tx, 1, newestPossibleID)
	if err != nil {
		return err
	}
	for _, r := range segments {
		const view = `DROP VIEW $view;
 CREATE VIEW $view AS SELECT id,text FROM message_log
 WHERE flags & 8!=0 AND block_id IS NULL AND id BETWEEN $first AND (SELECT last_id FROM search_ranges WHERE first_id=$first)`
		statement := strings.NewReplacer("$view", r.view(), "$first", strconv.FormatInt(int64(r.first), 10)).Replace(view)
		if _, err := tx.ExecContext(ctx, statement); err != nil { //nolint:gosec // G701: only message IDs are filled in
			return fmt.Errorf("update search contents: %w", err)
		}
	}
	return nil
}

func (r searchRange) retire(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start search index retirement: %w", err)
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, "DROP TABLE "+r.name()+"; DROP VIEW "+r.view()); err != nil {
		return fmt.Errorf("retire empty search index: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_ranges WHERE first_id=?", r.first); err != nil {
		return fmt.Errorf("remove search range: %w", err)
	}
	return tx.Commit()
}
