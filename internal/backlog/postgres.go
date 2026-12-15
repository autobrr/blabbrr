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
	return inspect(ctx, db, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(tx *sql.Tx) (*Snapshot, error) {
		for _, table := range quasselTables {
			var ok bool
			err := tx.QueryRowContext(ctx, `SELECT c.relkind='r' AND n.nspname='public' AND NOT c.relhassubclass
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON c.relnamespace=n.oid
 WHERE c.oid=pg_catalog.to_regclass($1)`, table).Scan(&ok)
			if err != nil || !ok {
				return nil, fmt.Errorf("expected a Quassel snapshot with an ordinary public.%s table", table)
			}
		}
		return inspectQuassel(ctx, tx, selection, 31)
	})
}
