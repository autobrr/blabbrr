//go:build postgres

package backlog_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestQuasselPostgres(t *testing.T) {
	dir, err := os.MkdirTemp("", "blabbrr-pg-")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(dir, "'\r\n\\") || len(dir) > 78 {
		t.Fatal("use a short temporary directory for the local socket")
	}
	db := filepath.Join(dir, "data")
	run := func(query, tool string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, tool, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LC_ALL=C", "PGHOST=" + dir, "PGPORT=18794", "PGDATABASE=postgres"}
		cmd.Stdin = strings.NewReader(query)
		buf, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", tool, err, buf)
		}
		return strings.TrimSpace(string(buf))
	}
	run("", "initdb", "-D", db, "-E", "UTF8", "--locale=C", "--auth-local=peer", "--auth-host=reject", "--no-sync")
	settings := "listen_addresses=''\nunix_socket_directories='" + dir + "'\nunix_socket_permissions=0700\nport=18794\nshared_buffers='16MB'\nmax_connections=12\nmax_wal_senders=0\ntimezone='Europe/Oslo'\n"
	if err := os.WriteFile(filepath.Join(db, "postgresql.auto.conf"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	run("", "pg_ctl", "-D", db, "-l", filepath.Join(dir, "server.log"), "-w", "start")
	defer func() {
		run("", "pg_ctl", "-D", db, "-m", "fast", "-w", "stop")
		if _, err := os.Lstat(filepath.Join(db, "postmaster.pid")); !os.IsNotExist(err) {
			t.Fatal("postgres still running")
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}()
	sql := func(s string) string {
		t.Helper()
		return run(s, "psql", "-X", "-A", "-q", "-t", "-v", "ON_ERROR_STOP=1", "-f", "-")
	}
	t.Log("PostgreSQL", sql("SHOW server_version;"))
	schema := strings.NewReplacer("'32'", "'31'", "messageid INTEGER", "messageid BIGINT", "time INTEGER", "time BIGINT", "lastseenmsgid INTEGER", "lastseenmsgid BIGINT", "senderid INTEGER", "senderid BIGINT").Replace(quasselTables)
	sql(schema + `
 ALTER TABLE backlog ALTER COLUMN time TYPE timestamp without time zone USING TIMESTAMP 'epoch' + time*interval '1 millisecond';
 UPDATE backlog SET message=chr(2)||message||chr(2) WHERE messageid=9007199254741000;
 DROP INDEX backlog_buffer_time_idx;
 CREATE INDEX backlog_bufferid_idx ON backlog(bufferid,messageid DESC);
 `)
	checkQuasselPostgresAccount(t, dir, sql)
	pg := backlog.Postgres{Socket: dir, Port: 18794, Database: "postgres"}
	open := func(ctx context.Context, s backlog.Selection) (*backlog.Snapshot, error) {
		return backlog.OpenQuasselPostgres(ctx, pg, s)
	}
	checkQuassel(t, open)
	ctx := t.Context()
	s := backlog.Selection{User: 3, Network: 1}
	src, err := open(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	preview := func(source *backlog.Snapshot) string {
		p, err := history.PreviewImport(ctx, "", source.Archive, source, history.ImportOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return p.Signature()
	}
	before := preview(src)
	sql("UPDATE backlog SET message='changed' WHERE messageid=11;")
	if preview(src) != before {
		t.Fatal("later changes leaked into a consistent read")
	}
	fresh, err := open(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if preview(fresh) == before {
		t.Fatal("a restart would accept a different snapshot")
	}
	sql(`INSERT INTO backlog SELECT 9007199254741200+i*31, TIMESTAMP 'epoch' + 1711850410000 * INTERVAL '1 millisecond',3,1,0,1,'+','same' FROM generate_series(1,9934) AS x(i);
 INSERT INTO backlog VALUES (9007199254741099,TIMESTAMP 'epoch' + 1711850390000 * INTERVAL '1 millisecond',2,1,0,1,'','arrives late');`)
	large, err := open(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	defer large.Close()
	checkQuasselKeyset(t, large)
}

func checkQuasselPostgresAccount(t *testing.T, dir string, sql func(string) string) {
	t.Helper()
	sql("CREATE DATABASE account;")
	const late = "INSERT INTO backlog VALUES(13,1711850001500,2,1,0,1,'','late');"
	for _, extra := range []string{"", late} {
		sql("\\connect account\nDROP SCHEMA public CASCADE; CREATE SCHEMA public;\n" + backlogtest.QuasselAccount(true) + extra + `
 ALTER TABLE backlog ALTER COLUMN time TYPE timestamp without time zone USING TIMESTAMP 'epoch' + time*interval '1 millisecond';`)
		restored, err := backlog.OpenQuasselPostgresAccount(t.Context(), backlog.Postgres{Socket: dir, Port: 18794, Database: "account"}, "soup")
		if err != nil {
			t.Fatal(err)
		}
		local, err := backlog.OpenQuasselAccount(t.Context(), backlogtest.SQLite(t, backlogtest.QuasselAccount(false)+extra), "soup")
		if err != nil {
			t.Fatal(err)
		}
		if restored.User != local.User || !reflect.DeepEqual(restored.Networks, local.Networks) {
			t.Fatalf("PostgreSQL account = %+v, want %+v", restored, local)
		}
		sql("\\connect account\nDELETE FROM backlog WHERE messageid=3;")
		restoredHistory, got := accountHistory(t, restored)
		localHistory, want := accountHistory(t, local)
		if restoredHistory.Rows != localHistory.Rows || restoredHistory.Bytes != localHistory.Bytes || !reflect.DeepEqual(restoredHistory.Rooms, localHistory.Rooms) || !reflect.DeepEqual(restoredHistory.Nicks, localHistory.Nicks) {
			t.Fatalf("PostgreSQL history = %+v, want %+v", restoredHistory, localHistory)
		}
		if len(got) == 0 || !reflect.DeepEqual(got, want) {
			t.Fatalf("PostgreSQL lines = %+v, want %+v", got, want)
		}
		if err := errors.Join(restored.Close(), local.Close()); err != nil {
			t.Fatal(err)
		}
	}
}
