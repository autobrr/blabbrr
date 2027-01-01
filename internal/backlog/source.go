package backlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/sqlitefile"
)

type Snapshot struct {
	Archive history.Archive
	history.ArchiveSource
	close func() error
	more  func(ctx context.Context) (*sql.Tx, error)
}

func (s *Snapshot) Close() error { return s.close() }

type Selection struct {
	User    int64
	Network int64
}

type Choice struct {
	ID   int64
	Name string
}

type SelectionError struct {
	Field   string
	Options []Choice
}

func (e *SelectionError) Error() string { return "choose a single " + e.Field + " by ID" }

func choose(ctx context.Context, db *sql.Tx, label, query string, id int64, args ...any) (Choice, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return Choice{}, fmt.Errorf("read archive %s list: %w", label, err)
	}
	defer rows.Close()
	var choices []Choice
	for rows.Next() {
		var c Choice
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return Choice{}, fmt.Errorf("read archive %s: %w", label, err)
		}
		if c.ID <= 0 {
			return Choice{}, fmt.Errorf("invalid %s ID", label)
		}
		if c.ID == id {
			return c, nil
		}
		choices = append(choices, c)
	}
	if err := rows.Err(); err != nil {
		return Choice{}, err
	}
	if id == 0 && len(choices) == 1 {
		return choices[0], nil
	}
	if len(choices) == 0 {
		return Choice{}, fmt.Errorf("the archive contains no matching %s", label)
	}
	return Choice{}, &SelectionError{Field: label, Options: choices}
}

func sqliteSnapshot(ctx context.Context, path string, format string, tables []string, open func(*sql.Tx) (*Snapshot, error)) (*Snapshot, error) {
	file, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("choose a regular, nonempty SQLite snapshot")
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if info, err := os.Lstat(file + suffix); err == nil {
			if info.Size() != 0 {
				return nil, errors.New("use a standalone SQLite backup with no journal, WAL or shared memory file")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", sqlitefile.URL(file, "mode=ro&immutable=1&_pragma=query_only(1)&_pragma=trusted_schema(0)&_pragma=cache_size(-8192)"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return inspect(ctx, db, sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) (*Snapshot, error) {
		for _, name := range tables {
			var ddl string
			err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE name=? COLLATE NOCASE AND type='table'", name).Scan(&ddl)
			if err != nil || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE TABLE") {
				return nil, fmt.Errorf("expected a %s SQLite snapshot with a %s table", format, name)
			}
		}
		return open(tx)
	})
}

func inspect(ctx context.Context, db *sql.DB, options sql.TxOptions, open func(*sql.Tx) (*Snapshot, error)) (*Snapshot, error) {
	tx, err := db.BeginTx(ctx, &options)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	closeSnapshot := func() error {
		err := tx.Rollback()
		if errors.Is(err, sql.ErrTxDone) {
			err = nil
		}
		return errors.Join(err, db.Close())
	}
	snapshot, err := open(tx)
	if err != nil {
		return nil, errors.Join(err, closeSnapshot())
	}
	snapshot.close = closeSnapshot
	snapshot.more = func(ctx context.Context) (*sql.Tx, error) {
		db.SetMaxOpenConns(maxReaders + 1)
		return db.BeginTx(ctx, &options)
	}
	return snapshot, nil
}

func roomKind(name string) domain.BufferKind {
	switch {
	case name == domain.ServerBufferName:
		return domain.BufferServer
	case domain.IsChannelName(name):
		return domain.BufferChannel
	case name != "":
		return domain.BufferQuery
	default:
		return ""
	}
}

func validText(text string) bool { return len(text) <= 1<<20 && !strings.ContainsAny(text, "\x00\r\n") }

func archiveMode(line *history.ArchiveLine) {
	parts := strings.Fields(line.Text)
	for i, token := range parts {
		if (i == 0 || token[0] == '-' || token[0] == '+') && strings.Contains(token, "k") && len(parts) > i+1 {
			line.RedactText(parts[0] + " [hidden]")
			return
		}
	}
}
