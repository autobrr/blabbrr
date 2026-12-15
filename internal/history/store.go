package history

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/autobrr/autobrr/pkg/sqlite3store"
	"modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

var ErrNotFound = errors.New("history: not found")

type Store struct {
	writerDSN     string
	path          string
	receiptWindow atomic.Int64
	changes       atomic.Int64
	waitingPages  atomic.Int64
	dirty         chan struct{}
	writer        *sql.DB
	reader        *sql.DB
	logins        *sqlite3store.SQLite3Store
	insert        *sql.Stmt
	indexText     *sql.Stmt
}

type Reader struct {
	waitingPages *atomic.Int64
	path         string
	db           *sql.DB
	window       int
}

const (
	wordsFunction   = "blabbrr_has_words"
	literalFunction = "blabbrr_contains_folded"
)

var registerFunctions = sync.OnceValue(func() error {
	if err := sqlite.RegisterDeterministicScalarFunction(literalFunction, 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		folded, _ := args[1].(string)
		return strings.Contains(strings.ToLower(text), folded), nil
	}); err != nil {
		return err
	}
	return sqlite.RegisterDeterministicScalarFunction(wordsFunction, 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		words, _ := args[1].(string)
		return hasWords(text, words), nil
	})
})

func Open(ctx context.Context, path string) (*Store, error) { return OpenWithSync(ctx, path, "normal") }

func OpenWithSync(ctx context.Context, path, mode string) (*Store, error) {
	switch strings.ToLower(mode) {
	case "", "normal":
		mode = "NORMAL"
	case "full":
		mode = "FULL"
	default:
		return nil, errors.New("history sync must be normal or full")
	}
	writerDSN := dsn(path, mode)
	if err := registerFunctions(); err != nil {
		return nil, fmt.Errorf("register the search functions: %w", err)
	}
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open history writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	if err := migrate(ctx, writer); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	if _, err := writer.ExecContext(ctx, `DELETE FROM sessions WHERE expiry < julianday('now')`); err != nil {
		return nil, errors.Join(fmt.Errorf("drop the logins that ran out: %w", err), writer.Close())
	}
	reader, err := sql.Open("sqlite", dsn(path, ""))
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open history reader: %w", err), writer.Close())
	}
	readers := min(max(runtime.GOMAXPROCS(0), 4), 8)
	reader.SetMaxOpenConns(readers)
	reader.SetMaxIdleConns(readers)
	insert, err := writer.PrepareContext(ctx, insertMessage)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("prepare append: %w", err), reader.Close(), writer.Close())
	}
	indexText, err := writer.PrepareContext(ctx, indexAppended)
	if err != nil {
		defer insert.Close()
		return nil, errors.Join(fmt.Errorf("prepare text index: %w", err), reader.Close(), writer.Close())
	}
	logins := sqlite3store.New(writer, sqlite3store.WithCleanupInterval(0))
	return &Store{path: path, writerDSN: writerDSN, dirty: make(chan struct{}, 1), writer: writer, reader: reader, logins: logins, insert: insert, indexText: indexText}, nil
}

func (s *Store) Logins() *sqlite3store.SQLite3Store {
	return s.logins
}

func (s *Store) Reader() *Reader {
	return &Reader{path: s.path, waitingPages: &s.waitingPages, db: s.reader, window: candidateWindow}
}

func (s *Store) Close(ctx context.Context) error {
	_, optimizeErr := s.writer.ExecContext(ctx, "PRAGMA optimize")
	return errors.Join(optimizeErr, s.insert.Close(), s.indexText.Close(), s.reader.Close(), s.writer.Close())
}

func openCheckpointer(writerDSN string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open history checkpoint connection: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func dsn(path string, mode string) string {
	pragmas := []string{
		"busy_timeout(5000)",
		"foreign_keys(ON)",
		"mmap_size(33554432)",
		"cache_size(-16000)",
	}
	query := url.Values{}
	if mode == "" {
		query.Set("mode", "ro")
	} else {
		pragmas = append(pragmas, "journal_mode(WAL)", "synchronous("+mode+")", "wal_autocheckpoint(8192)")
		query.Set("_txlock", "immediate")
	}
	for _, pragma := range pragmas {
		query.Add("_pragma", pragma)
	}
	absolute, err := filepath.Abs(path)
	if err == nil {
		path = absolute
	}
	location := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: query.Encode()}
	return location.String()
}

func openOffline(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", path, err)
	}
	query := url.Values{}
	for _, pragma := range []string{"busy_timeout(1000)", "locking_mode(EXCLUSIVE)", "cache_size(-16000)", "foreign_keys(ON)", "journal_mode(WAL)", "synchronous(NORMAL)"} {
		query.Add("_pragma", pragma)
	}
	query.Set("_txlock", "immediate")
	location := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute), RawQuery: query.Encode()}
	db, err := sql.Open("sqlite", location.String())
	if err != nil {
		return nil, fmt.Errorf("open history offline: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS migrations (filename TEXT PRIMARY KEY)`); err != nil {
		return fmt.Errorf("create migrations table: %w", err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := applyMigration(ctx, db, name); err != nil {
			return err
		}
	}
	return nil
}

func applyMigration(ctx context.Context, db *sql.DB, name string) error {
	filename := strings.TrimPrefix(name, "migrations/")
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", filename, err)
	}
	defer rollback(tx)
	var applied int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM migrations WHERE filename = ?`, filename).Scan(&applied); err != nil {
		return fmt.Errorf("check migration %s: %w", filename, err)
	}
	if applied > 0 {
		return nil
	}
	body, err := migrationFiles.ReadFile(name)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", filename, err)
	}
	if _, err := tx.ExecContext(ctx, string(body)); err != nil {
		return fmt.Errorf("apply migration %s: %w", filename, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migrations (filename) VALUES (?)`, filename); err != nil {
		return fmt.Errorf("record migration %s: %w", filename, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", filename, err)
	}
	return nil
}

func rollback(tx *sql.Tx) {
	_ = tx.Rollback()
}
