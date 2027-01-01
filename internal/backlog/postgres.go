package backlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Postgres struct {
	Socket   string
	Port     uint16
	Database string
	Role     string
}

func OpenQuasselPostgres(ctx context.Context, pg Postgres, selection Selection) (*Snapshot, error) {
	return postgresSnapshot(ctx, pg, quasselTables, func(tx *sql.Tx) (*Snapshot, error) {
		return inspectQuassel(ctx, tx, selection, 31)
	})
}

func postgresSnapshot(ctx context.Context, pg Postgres, tables []string, open func(*sql.Tx) (*Snapshot, error)) (*Snapshot, error) {
	if !filepath.IsAbs(pg.Socket) || pg.Port == 0 {
		return nil, errors.New("use a local PostgreSQL socket directory with an absolute path and a nonzero port")
	}
	if pg.Database == "" || strings.ContainsAny(pg.Database+pg.Role, "\n\r\x00") {
		return nil, errors.New("set a valid local database and role")
	}
	if pg.Role == "" {
		current, err := user.Current()
		if err != nil {
			return nil, err
		}
		pg.Role = current.Username
	}
	host := filepath.Clean(pg.Socket)
	socket := filepath.Join(host, ".s.PGSQL."+strconv.Itoa(int(pg.Port)))
	if info, err := os.Lstat(socket); err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("no local PostgreSQL socket at the selected directory and port")
	}
	connector, err := pq.NewConnectorConfig(pq.Config{
		Host: host, Port: pg.Port, Database: pg.Database, User: pg.Role,
		Passfile: filepath.Join(os.DevNull, "pgpass"), ConnectTimeout: 10 * time.Second, SSLMode: pq.SSLModeDisable,
		ApplicationName: "blabbrr import-quassel", Datestyle: "ISO, MDY", ClientEncoding: "UTF8",
		Options: "-c default_transaction_read_only=on -c search_path=pg_catalog,public -c timezone=UTC -c work_mem=8MB",
	})
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	var original *sql.Tx
	snapshot, err := inspect(ctx, db, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(tx *sql.Tx) (*Snapshot, error) {
		original = tx
		for _, table := range tables {
			var ok bool
			err := tx.QueryRowContext(ctx, `SELECT c.relkind='r' AND n.nspname='public' AND NOT c.relhassubclass
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON c.relnamespace=n.oid
 WHERE c.oid=pg_catalog.to_regclass($1)`, table).Scan(&ok)
			if err != nil || !ok {
				return nil, fmt.Errorf("expected a Quassel snapshot with an ordinary public.%s table", table)
			}
		}
		return open(tx)
	})
	if err != nil {
		return nil, err
	}
	begin := snapshot.more
	snapshot.more = func(ctx context.Context) (*sql.Tx, error) {
		var id string
		if err := original.QueryRowContext(ctx, "SELECT pg_export_snapshot()").Scan(&id); err != nil {
			return nil, fmt.Errorf("share the PostgreSQL snapshot: %w", err)
		}
		tx, err := begin(ctx)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "SET TRANSACTION SNAPSHOT "+pq.QuoteLiteral(id)); err != nil {
			return nil, errors.Join(fmt.Errorf("open the shared PostgreSQL snapshot: %w", err), tx.Rollback())
		}
		return tx, nil
	}
	return snapshot, nil
}
