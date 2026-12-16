package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var ErrInUse = errors.New("history: another process has the database open")

const sqliteBusy = 5

type Batch struct {
	Compression *CompactOptions
	tx          *sql.Tx
	rows        appender
	networks    []domain.NetworkID
	conn        *sql.Conn
	path        string
	checkSpace  func(ImportSpace) error
}

type ImportSpace struct {
	Database, Additional int64
}

func Offline(ctx context.Context, path string, checkSpace func(ImportSpace) error, fill func(context.Context, *Batch) error) (err error) {
	if err := registerFunctions(); err != nil {
		return fmt.Errorf("register the search functions: %w", err)
	}
	db, err := openOffline(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := migrate(ctx, db); err != nil {
		return inUse(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return inUse(fmt.Errorf("open offline connection: %w", err))
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return inUse(fmt.Errorf("begin offline batch: %w", err))
	}
	defer rollback(tx)
	insert, err := tx.PrepareContext(ctx, insertMessage)
	if err != nil {
		return fmt.Errorf("prepare import: %w", err)
	}
	defer insert.Close()
	batch := &Batch{tx: tx, rows: appender{tx: tx, message: insert}, conn: conn, path: path, checkSpace: checkSpace}
	if err := fill(ctx, batch); err != nil {
		return err
	}
	for _, network := range batch.networks {
		if _, err := tx.ExecContext(ctx,
			`UPDATE buffers SET read_upto = coalesce((SELECT max(id) FROM message_log WHERE buffer_id = buffers.id), 0)
			 WHERE network_id = ?`, network); err != nil {
			return fmt.Errorf("mark network %d read: %w", network, err)
		}
	}
	if err := batch.Flush(ctx); err != nil {
		return err
	}
	if batch.Compression != nil && len(batch.networks) > 0 {
		if err := batch.packNewNetworks(ctx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit offline batch: %w", err)
	}
	return nil
}

func inUse(err error) error {
	if failure, ok := errors.AsType[*sqlite.Error](err); ok && failure.Code()&0xff == sqliteBusy {
		return fmt.Errorf("%w: %w", ErrInUse, err)
	}
	return err
}

func (b *Batch) NetworkNames(ctx context.Context) ([]string, error) {
	rows, err := b.tx.QueryContext(ctx, `SELECT name FROM networks ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list network names: %w", err)
	}
	names, err := collect(rows, func(rows *sql.Rows) (string, error) {
		var name string
		return name, rows.Scan(&name)
	})
	if err != nil {
		return nil, fmt.Errorf("list network names: %w", err)
	}
	return names, nil
}

func (b *Batch) AddNetwork(ctx context.Context, config domain.NetworkConfig) (domain.NetworkID, error) {
	blob, err := json.Marshal(storedNetwork{Config: config, Secrets: config.Secrets})
	if err != nil {
		return 0, fmt.Errorf("encode network %q: %w", config.Name, err)
	}
	var id domain.NetworkID
	err = b.tx.QueryRowContext(ctx,
		`INSERT INTO networks (name, config, position) VALUES (?, ?, (SELECT coalesce(max(position), 0) + 1 FROM networks))
		 RETURNING id`, config.Name, string(blob)).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("add network %q: %w", config.Name, err)
	}
	b.networks = append(b.networks, id)
	return id, nil
}

type BufferDraft struct {
	Network domain.NetworkID
	Name    string
	Kind    domain.BufferKind
	Muted   bool
	Closed  bool
}

func (b *Batch) AddBuffer(ctx context.Context, draft BufferDraft) (domain.BufferID, error) {
	var id domain.BufferID
	err := b.tx.QueryRowContext(ctx,
		`INSERT INTO buffers (network_id, name, folded, kind, muted, closed) VALUES (?, ?, ?, ?, ?, ?)
		 RETURNING id`, draft.Network, draft.Name, domain.Fold(draft.Name), string(draft.Kind), draft.Muted, draft.Closed).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("add buffer %q: %w", draft.Name, err)
	}
	return id, nil
}

func (b *Batch) Append(ctx context.Context, draft Draft) error {
	_, err := b.rows.add(ctx, draft)
	return err
}

func (b *Batch) Flush(ctx context.Context) error {
	if err := b.rows.index(ctx); err != nil {
		return err
	}
	b.rows.firstText, b.rows.lastText = 0, 0
	if b.checkSpace == nil {
		return nil
	}
	if _, err := b.tx.ExecContext(ctx, "SAVEPOINT flush_fts; RELEASE flush_fts"); err != nil {
		return fmt.Errorf("flush pending search terms: %w", err)
	}
	var database, pageSize int64
	if err := b.tx.QueryRowContext(ctx, "SELECT page_count*page_size,page_size FROM pragma_page_count,pragma_page_size").Scan(&database, &pageSize); err != nil {
		return fmt.Errorf("measure imported history: %w", err)
	}
	current, err := fileSize(b.path)
	if err != nil {
		return err
	}
	var cached int
	if err := b.conn.Raw(func(raw any) error {
		var err error
		cached, _, err = raw.(sqlite.DBStatus).Status(sqlite.DBStatusCacheUsed, false)
		return err
	}); err != nil {
		return fmt.Errorf("measure pending journal writes: %w", err)
	}
	const walHeader, frameHeader = 32, 24
	cachedPages := (int64(cached) + pageSize - 1) / pageSize
	journal := walHeader + cachedPages*(pageSize+frameHeader)
	return b.checkSpace(ImportSpace{Database: database, Additional: max(0, database-current) + journal})
}
