package history

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func checkSearchIndex(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `INSERT INTO messages_fts(messages_fts,rank) VALUES('integrity-check',1)`)
	return err
}

func TestRebuildingSearchLeavesMembershipEventsOut(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	join := line(r.lounge, 0, "ivy", "party join")
	join.Kind = domain.KindJoin
	stored := r.say(t, join, line(r.lounge, 1, "ivy", "partly cloudy"), join)
	if err := checkSearchIndex(ctx, r.store.writer); err != nil {
		t.Fatalf("integrity before rebuild: %v", err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `INSERT INTO messages_fts(messages_fts) VALUES('rebuild')`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := r.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'par'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("rebuilt postings %d %v", count, err)
	}
	if err := checkSearchIndex(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	for i, m := range stored {
		got, err := r.reader.Message(ctx, m.ID)
		if err != nil || got.Kind != m.Kind || got.Text != m.Text {
			t.Fatalf("lost message %d: %+v %v", i, got, err)
		}
	}
}

func openPreviousHistory(t *testing.T) (string, *sql.DB) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `CREATE TABLE migrations(filename TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range names {
		if file > "migrations/023_search_writes.sql" {
			break
		}
		if err := applyMigration(ctx, db, file); err != nil {
			t.Fatal(err)
		}
	}
	return path, db
}

func TestFormatUpgradeWaitsForPreviousServerToStop(t *testing.T) {
	ctx := t.Context()
	file, old := openPreviousHistory(t)
	if _, err := old.ExecContext(ctx, `INSERT INTO networks(id,name,config) VALUES(1,'local','{}');
 INSERT INTO buffers(id,network_id,name,folded,kind) VALUES(1,1,'#lobby','#lobby','channel');`); err != nil {
		t.Fatal(err)
	}
	insert, err := old.PrepareContext(ctx, `INSERT INTO messages(buffer_id,ts,kind,nick,nick_folded,text,flags)
 VALUES(1,?,'join','sky','sky','',0)`)
	if err != nil {
		t.Fatal(err)
	}
	defer insert.Close()
	if _, err := insert.ExecContext(ctx, 1); err != nil {
		t.Fatal(err)
	}
	next, err := Open(ctx, file)
	if err == nil {
		_ = next.Close(ctx)
		t.Error("a second process upgraded an active older server")
	}
	if !errors.Is(err, ErrInUse) {
		t.Errorf("want history in use, got %v", err)
	}
	if _, err := insert.ExecContext(ctx, 2); err != nil {
		t.Fatalf("older server could not save the next arrival: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	next, err = Open(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close(ctx)
	if head, err := next.Reader().Head(ctx); err != nil || head != 2 {
		t.Fatalf("upgraded head %v, error %v", head, err)
	}

	other, err := Open(ctx, file)
	if err != nil {
		t.Fatalf("open a second connection after the upgrade: %v", err)
	}
	defer other.Close(ctx)
}

func TestUpgradeFiltersExistingIndexWithoutRebuildingTheLog(t *testing.T) {
	ctx := t.Context()
	_, db := openPreviousHistory(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO networks(id,name,config) VALUES(1,'local','{}');
 INSERT INTO buffers(id,network_id,name,folded,kind) VALUES(1,1,'#lobby','#lobby','channel');
 INSERT INTO messages(buffer_id,ts,kind,nick,nick_folded,text,flags)
 VALUES(1,42,'join','sky','sky','lobby',0),(1,43,'message','sky','sky','welcome to the lobby',8);
 INSERT INTO messages_fts(rowid,text) SELECT id,text FROM messages WHERE flags & 8 !=0;
 UPDATE sqlite_sequence SET seq=1000 WHERE name='messages';`); err != nil {
		t.Fatal(err)
	}
	if err := checkSearchIndex(ctx, db); err == nil {
		t.Fatal("needed the pre-upgrade mismatch")
	}
	pages := func(name string) int {
		t.Helper()
		var page int
		if err := db.QueryRowContext(ctx, "SELECT rootpage FROM sqlite_master WHERE name=?", name).Scan(&page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	logPage, indexPage := pages("messages"), pages("messages_fts_data")
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if logPage != pages("message_log") || indexPage != pages("messages_fts_data") {
		t.Fatal("upgrade moved the log or its postings")
	}
	if err := checkSearchIndex(ctx, db); err != nil {
		t.Fatal(err)
	}
	if head, err := appendHead(ctx, db); err != nil || head != 1000 {
		t.Fatalf("lost append watermark: %d %v", head, err)
	}
	if _, err := db.ExecContext(ctx, `SELECT count(*) FROM migrations WHERE filename = '001_init.sql'`); err == nil {
		t.Fatal("older binaries would open a new store")
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version=65535"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("expected a newer format error, got %v", err)
	}
}
