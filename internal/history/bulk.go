package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

const (
	bulkTableBytes = 64
	bulkIndexBytes = 160
	bulkShardBytes = 128 << 20
)

var ErrReplaced = errors.New("another import just replaced the database, and this one changed nothing. Run it again")

type BulkOptions struct {
	Path        string
	KeyFile     string
	Compression *CompactOptions
	Workers     int
	CheckSpace  func(ImportSpace) error
	Indexing    func(done, total int)
}

type Bulk struct {
	options  BulkOptions
	original *sql.DB
	keys     *encryption.Keyring
	folder   string
	file     string
	db       *sql.DB
	tx       *sql.Tx
	batch    Batch
	loaded   bool
}

type BulkPlan struct {
	Lines map[domain.BufferID]int64
	Nicks map[string]int64
}

func BulkImport(ctx context.Context, options BulkOptions, fill func(context.Context, *Bulk) error) (err error) {
	if options.Compression != nil {
		if err := options.Compression.validate(); err != nil {
			return err
		}
	}
	if err := registerFunctions(); err != nil {
		return fmt.Errorf("register the search functions: %w", err)
	}
	opened, err := openOriginal(options.Path)
	if err != nil {
		return err
	}
	original := opened.db
	closed := false
	closeOriginal := func() error {
		if closed {
			return nil
		}
		closed = true
		return original.Close()
	}
	defer func() { err = errors.Join(err, closeOriginal()) }()
	if err := opened.lock(ctx); err != nil {
		return err
	}
	setup, err := prepareDatabase(ctx, original, options.Path, options.KeyFile)
	if err != nil {
		return inUse(err)
	}
	b := &Bulk{options: options, original: original, keys: setup.ring, folder: options.Path + ".import"}
	defer func() { err = errors.Join(err, b.discard()) }()
	if err := fill(ctx, b); err != nil {
		return err
	}
	if b.db == nil {
		return nil
	}
	if !b.loaded {
		if err := b.Load(ctx, BulkPlan{}, func(context.Context, func(BulkLine) error) error { return nil }); err != nil {
			return err
		}
	}
	return b.publish(ctx, closeOriginal)
}

type originalDatabase struct {
	db   *sql.DB
	path string
	file os.FileInfo
}

func openOriginal(path string) (*originalDatabase, error) {
	file, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		created, createErr := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if createErr != nil {
			return nil, fmt.Errorf("create the database: %w", createErr)
		}
		file, err = created.Stat()
		err = errors.Join(err, created.Close())
	}
	if err != nil {
		return nil, err
	}
	if identified := os.SameFile(file, file); !identified {
		return nil, fmt.Errorf("identify the database file %s", path)
	}
	db, err := openLocked(path, false)
	if err != nil {
		return nil, err
	}
	return &originalDatabase{db: db, path: path, file: file}, nil
}

func (o *originalDatabase) lock(ctx context.Context) error {
	if _, err := o.db.ExecContext(ctx, "BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return inUse(fmt.Errorf("lock the database: %w", err))
	}
	current, err := os.Stat(o.path)
	if err != nil {
		return err
	}
	if !os.SameFile(o.file, current) {
		return ErrReplaced
	}
	return nil
}

func (b *Bulk) discard() error {
	var err error
	if b.tx != nil {
		err = b.tx.Rollback()
	}
	if b.db != nil {
		err = errors.Join(err, b.db.Close(), os.RemoveAll(b.folder))
	}
	return err
}

func (b *Bulk) NetworkNames(ctx context.Context) ([]string, error) {
	tx, err := b.original.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list network names: %w", err)
	}
	defer rollback(tx)
	batch := Batch{tx: tx}
	return batch.NetworkNames(ctx)
}

func (b *Bulk) Begin(ctx context.Context, rows, text int64) error {
	size, err := fileSize(b.options.Path)
	if err != nil {
		return err
	}
	if b.options.CheckSpace != nil {
		stored := text * 2
		if b.options.Compression != nil && b.options.Compression.All {
			stored = text / 2
		}
		added := stored + rows*(bulkTableBytes+bulkIndexBytes)
		if err := b.options.CheckSpace(ImportSpace{Database: size + added, Additional: size + added + bulkShardBytes}); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(b.folder); err != nil {
		return fmt.Errorf("remove an unfinished import: %w", err)
	}
	if err := os.Mkdir(b.folder, 0o700); err != nil {
		return fmt.Errorf("create the import folder: %w", err)
	}
	b.file = filepath.Join(b.folder, "history.db")
	err = copyDatabase(ctx, b.original, b.file)
	if err == nil {
		if err = keepOwner(b.options.Path, b.file); err != nil {
			err = fmt.Errorf("keep the owner and permissions of the database: %w", err)
		}
	}
	if err == nil {
		b.db, err = openLocked(b.file, false)
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(b.folder))
	}
	if _, err := b.db.ExecContext(ctx, "PRAGMA foreign_keys=OFF; PRAGMA journal_mode=OFF; PRAGMA synchronous=OFF; PRAGMA cache_size=-65536"); err != nil {
		return fmt.Errorf("prepare the import database: %w", err)
	}
	if b.tx, err = b.db.BeginTx(ctx, nil); err != nil {
		return fmt.Errorf("begin the import: %w", err)
	}
	b.batch = Batch{tx: b.tx, keys: b.keys}
	return nil
}

func (b *Bulk) AddNetwork(ctx context.Context, config domain.NetworkConfig) (domain.NetworkID, error) {
	return b.batch.AddNetwork(ctx, config)
}

func (b *Bulk) AddBuffer(ctx context.Context, draft BufferDraft) (domain.BufferID, error) {
	return b.batch.AddBuffer(ctx, draft)
}

func (b *Bulk) publish(ctx context.Context, closeOriginal func() error) error {
	err := b.db.Close()
	b.db = nil
	defer os.RemoveAll(b.folder)
	if err != nil {
		return fmt.Errorf("close the import database: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := syncFile(b.file); err != nil {
		return fmt.Errorf("save the import database: %w", err)
	}
	var mode string
	if err := b.original.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil || mode != "delete" {
		return errors.Join(errors.New("could not close the journal of the original database"), err)
	}
	if runtime.GOOS == "windows" {
		if err := closeOriginal(); err != nil {
			return err
		}
	}
	if err := os.Rename(b.file, b.options.Path); err != nil {
		return fmt.Errorf("replace the database: %w", err)
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	return syncFile(filepath.Dir(b.options.Path))
}

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		file, err = os.Open(path)
	}
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func (b *Bulk) compressible(ctx context.Context) (map[domain.BufferID]bool, error) {
	rooms := make(map[domain.BufferID]bool)
	if b.options.Compression == nil {
		return rooms, nil
	}
	rows, err := b.tx.QueryContext(ctx, `SELECT b.id,b.kind,b.name,b.channel_type,coalesce(json_extract(n.config,'$.config.address'),'')
 FROM buffers b JOIN networks n ON n.id=b.network_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var policy RoomRetention
		var address string
		if err := rows.Scan(&policy.ID, &policy.Kind, &policy.Name, &policy.Type, &address); err != nil {
			return nil, err
		}
		rooms[policy.ID] = b.options.Compression.compresses(policy, address)
	}
	return rooms, rows.Err()
}
