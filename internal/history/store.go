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

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/encryption"
	"github.com/s0up4200/blabbrr/internal/sqlitefile"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

var ErrNotFound = errors.New("history: not found")

type Store struct {
	writerDSN     string
	path          string
	receiptWindow atomic.Int64
	maintainAfter atomic.Int64
	changes       atomic.Int64
	waitingPages  atomic.Int64
	dirty         chan struct{}
	writer        *sql.DB
	reader        *sql.DB
	insert        *sql.Stmt
	keys          *encryption.Keyring
	keyFile       string
	credentials   KeyReport
}

// Options tune how a store opens.
type Options struct {
	// Sync is normal or full.
	Sync string
	// KeyFile is the encryption key file. Empty means blabbrr.key beside the
	// database, created on first use. A named file is never created.
	KeyFile string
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
	lowerFunction   = "blabbrr_lower"
)

var registerFunctions = sync.OnceValue(func() error {
	if err := sqlite.RegisterDeterministicScalarFunction(literalFunction, 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		folded, _ := args[1].(string)
		return strings.Contains(strings.ToLower(text), folded), nil
	}); err != nil {
		return err
	}
	if err := sqlite.RegisterDeterministicScalarFunction("blabbrr_payload", 2, payload); err != nil {
		return err
	}
	if err := sqlite.RegisterDeterministicScalarFunction(lowerFunction, 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		name, _ := args[0].(string)
		return strings.ToLower(name), nil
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
	return OpenWith(ctx, path, Options{Sync: mode})
}

func OpenWith(ctx context.Context, path string, options Options) (*Store, error) {
	mode := options.Sync
	switch strings.ToLower(mode) {
	case "", "normal":
		mode = "NORMAL"
	case "full":
		mode = "FULL"
	default:
		return nil, errors.New("history sync must be normal or full")
	}
	writerDSN := dsn(path, mode)
	writer, err := openWriter(writerDSN)
	if err != nil {
		return nil, err
	}
	setup, err := prepareWriter(ctx, path, writer, options.KeyFile)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	credentials, err := reseal(ctx, writer, setup.ring)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	credentials.Generated = setup.generated
	reader, err := openReader(path)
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
	return &Store{path: path, writerDSN: writerDSN, dirty: make(chan struct{}, 1), writer: writer, reader: reader, insert: insert, keys: setup.ring, keyFile: setup.file, credentials: credentials}, nil
}

// KeyFilePath names the encryption key file this store reads.
func (s *Store) KeyFilePath() string { return s.keyFile }

// Credentials reports what the startup pass found: the values it moved to
// the current key, the ones no key opens and the keys nothing uses any more.
func (s *Store) Credentials() KeyReport { return s.credentials }

func (s *Store) Reader() *Reader {
	return &Reader{path: s.path, waitingPages: &s.waitingPages, db: s.reader, window: candidateWindow}
}

func (s *Store) Close(ctx context.Context) error {
	defer clearBlocks()
	_, optimizeErr := s.writer.ExecContext(ctx, "PRAGMA optimize")
	return errors.Join(optimizeErr, s.insert.Close(), s.reader.Close(), s.writer.Close())
}

func openReader(path string) (*sql.DB, error) { return sql.Open("sqlite", dsn(path, "")) }

func openWriter(writerDSN string) (*sql.DB, error) {
	if err := registerFunctions(); err != nil {
		return nil, fmt.Errorf("register history functions: %w", err)
	}
	db, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open history writer: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func dsn(path string, mode string) string {
	pragmas := []string{
		"busy_timeout(5000)",
		"foreign_keys(ON)",
		"mmap_size(8388608)",
	}
	query := url.Values{}
	if mode == "" {
		query.Set("mode", "ro")
		pragmas = append(pragmas, "cache_size(-2048)")
	} else {
		pragmas = append(pragmas, "cache_size(-8192)", "journal_mode(WAL)", "synchronous("+mode+")", "wal_autocheckpoint(8192)")
		query.Set("_txlock", "immediate")
	}
	for _, pragma := range pragmas {
		query.Add("_pragma", pragma)
	}
	return sqlitefile.URL(path, query.Encode())
}

func openOffline(path string) (*sql.DB, error) {
	return openLocked(path, true)
}

func openLocked(path string, enableWAL bool) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", path, err)
	}
	query := url.Values{}
	for _, pragma := range []string{"busy_timeout(1000)", "locking_mode(EXCLUSIVE)", "cache_size(-16000)", "foreign_keys(ON)"} {
		query.Add("_pragma", pragma)
	}
	if enableWAL {
		query.Add("_pragma", "journal_mode(WAL)")
	}
	query.Add("_pragma", "synchronous(NORMAL)")
	query.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", sqlitefile.URL(absolute, query.Encode()))
	if err != nil {
		return nil, fmt.Errorf("open history offline: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func openShard(path string) (*sql.DB, error) {
	query := url.Values{"_pragma": {"foreign_keys(OFF)", "journal_mode(OFF)", "synchronous(OFF)", "locking_mode(EXCLUSIVE)", "cache_size(-16000)"}}
	db, err := sql.Open("sqlite", sqlitefile.URL(path, query.Encode()))
	if err != nil {
		return nil, fmt.Errorf("open imported messages: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func prepareWriter(ctx context.Context, path string, writer *sql.DB, keyFile string) (_ keySetup, err error) {
	var version int
	if err := writer.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return keySetup{}, inUse(fmt.Errorf("read history format: %w", err))
	}
	if version == 3 {
		pending, err := plaintextLeft(ctx, writer)
		if err != nil {
			return keySetup{}, inUse(err)
		}
		if !pending {
			return prepareDatabase(ctx, writer, path, keyFile)
		}
	} else if version > 3 {
		return prepareDatabase(ctx, writer, path, keyFile)
	}
	writer.SetMaxIdleConns(0)
	defer writer.SetMaxIdleConns(1)
	exclusive, err := openOffline(path)
	if err != nil {
		return keySetup{}, err
	}
	defer func() { err = errors.Join(err, exclusive.Close()) }()
	setup, err := prepareDatabase(ctx, exclusive, path, keyFile)
	return setup, inUse(err)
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
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read history format: %w", err)
	}
	var column string
	switch version {
	case 0:
		column = "filename"
	case 1, 2, 3:
		column = "script"
	default:
		return fmt.Errorf("history format %d requires a newer version of blabbrr", version)
	}
	var applied bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM migrations WHERE `+column+`=?)`, filename).Scan(&applied); err != nil {
		return fmt.Errorf("check migration %s: %w", filename, err)
	}
	if applied {
		return nil
	}
	body, err := migrationFiles.ReadFile(name)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", filename, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migrations VALUES (?)`, filename); err != nil {
		return fmt.Errorf("record migration %s: %w", filename, err)
	}
	if _, err := tx.ExecContext(ctx, string(body)); err != nil {
		return fmt.Errorf("apply migration %s: %w", filename, err)
	}
	if filename == "025_history_blocks.sql" {
		if err := refreshSearchViews(ctx, tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", filename, err)
	}
	return nil
}

func rollback(tx *sql.Tx) {
	_ = tx.Rollback()
}
