package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

var ErrInUse = errors.New("history: another process has the database open")

const sqliteBusy = 5

// indexStep is how many messages are indexed between two checks of the space
// that is left.
const indexStep = 100_000

type Batch struct {
	Compression *CompactOptions
	tx          *sql.Tx
	keys        *encryption.Keyring
	rows        appender
	networks    []domain.NetworkID
	conn        *sql.Conn
	path        string
	checkSpace  func(ImportSpace) error
}

type ImportSpace struct {
	Database, Additional int64
}

func Offline(ctx context.Context, path, keyFile string, checkSpace func(ImportSpace) error, fill func(context.Context, *Batch) error) (err error) {
	if err := registerFunctions(); err != nil {
		return fmt.Errorf("register the search functions: %w", err)
	}
	db, err := openOffline(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	setup, err := prepareDatabase(ctx, db, path, keyFile)
	if err != nil {
		return inUse(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return inUse(fmt.Errorf("open offline connection: %w", err))
	}
	defer conn.Close()
	// A transaction keeps the undo log of each statement where temporary data
	// went as it began. In memory it saves several file writes per message.
	// Everything else temporary, such as sorting for an index, may be large and
	// goes to disk.
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store=MEMORY"); err != nil {
		return fmt.Errorf("prepare offline batch: %w", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return inUse(fmt.Errorf("begin offline batch: %w", err))
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, "PRAGMA temp_store=DEFAULT"); err != nil {
		return fmt.Errorf("prepare offline batch: %w", err)
	}
	insert, err := tx.PrepareContext(ctx, insertMessage)
	if err != nil {
		return fmt.Errorf("prepare import: %w", err)
	}
	defer insert.Close()
	batch := &Batch{tx: tx, keys: setup.ring, rows: appender{tx: tx, message: insert}, conn: conn, path: path, checkSpace: checkSpace}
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
	if batch.Compression != nil {
		if err := batch.packNewNetworks(ctx); err != nil {
			return err
		}
		if err := batch.indexRest(ctx); err != nil {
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
	saved, err := writeNetwork(ctx, b.tx, b.keys, 0, config, "")
	if err != nil {
		return 0, err
	}
	id := saved.ID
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

// Flush makes the messages so far searchable and checks the space that is
// left. With compression, only what stays outside blocks is indexed, once all
// blocks are written.
func (b *Batch) Flush(ctx context.Context) error {
	if b.Compression == nil {
		if err := b.rows.index(ctx); err != nil {
			return err
		}
		b.rows.firstText, b.rows.lastText = 0, 0
	}
	return b.measure(ctx)
}

// indexRest makes the messages outside blocks searchable.
func (b *Batch) indexRest(ctx context.Context) error {
	first, last := b.rows.firstText, b.rows.lastText
	if first == 0 {
		return b.measure(ctx)
	}
	for ; first <= last; first += indexStep {
		b.rows.firstText, b.rows.lastText = first, min(first+indexStep-1, last)
		if err := b.rows.index(ctx); err != nil {
			return err
		}
		if err := b.measure(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (b *Batch) measure(ctx context.Context) error {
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
