package backlog_test

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const sojuSchema = `
 CREATE TABLE User (id INTEGER PRIMARY KEY, username TEXT, nick TEXT);
 CREATE TABLE Network (id INTEGER PRIMARY KEY, user INTEGER, name TEXT,nick TEXT);
 CREATE TABLE MessageTarget (id INTEGER PRIMARY KEY,network INTEGER,target TEXT,muted INTEGER);
 CREATE TABLE Message (id INTEGER PRIMARY KEY,target INTEGER,time TEXT,raw TEXT);
 CREATE INDEX MessageIndex ON Message(target,time);
 CREATE TABLE ReadReceipt (network INTEGER,target TEXT,timestamp TEXT);
 INSERT INTO User VALUES(6,'one',NULL),(7,'two','tester');
 INSERT INTO Network VALUES(100,6,'Lantern',NULL),(110,7,'Lantern',NULL),(120,7,'Other',NULL);
 INSERT INTO MessageTarget VALUES(1,100,'#chat',0),(2,110,'#chat',1),(3,120,'#chat',0),(4,110,'friend',0);
 INSERT INTO ReadReceipt VALUES (110,'#chat','2024-03-31T00:59:59.999Z');
 INSERT INTO Message VALUES
 (12,1,'2024-03-31T00:59:59.999Z',':wrong PRIVMSG #chat :wrong user'),
 (13,3,'2024-03-31T00:59:59.999Z',':wrong PRIVMSG #chat :other network'),
 (9223372036854775700,2,'2024-03-31T00:59:59.999Z',':sender!me@localhost PRIVMSG #chat :same'),
 (9050000005,2,'2024-03-31T00:59:59.999Z',':sender!me@localhost PRIVMSG #chat :same'),
 (9000000000,2,'2024-03-31T00:59:59.998Z',':new JOIN #chat'),
 (9100000000,2,'2024-03-31T01:00:00.000Z',':sender!me@localhost PRIVMSG #chat :' || char(1) || 'ACTION waves at tester' || char(1)),
 (9200000000,2,'2024-03-31T01:00:00.001Z','@msgid=example :tester!me@localhost NOTICE #chat :a ' || char(2) || 'test' || char(2)),
 (9200000001,2,'2024-03-31T01:00:00.001Z',':sender TOPIC #chat :changed'),
 (9200000002,2,'2024-03-31T01:00:00.001Z',':new MODE #chat +v sender'),
 (9200000003,2,'2024-03-31T01:00:00.001Z',':sender NICK guest'),
 (9200000004,2,'2024-03-31T01:00:00.001Z',':guest KICK #chat new :bye'),
 (9200000005,2,'2024-03-31T01:00:00.001Z',':guest PART #chat :leaving'),
 (9200000006,2,'2024-03-31T01:00:00.001Z',':new QUIT :split'),
 (9200000007,2,'2024-03-31T01:00:00.001Z',':sender ACCOUNT other'),
 (9200000008,2,'2024-03-31T01:00:00.002Z',':sender PRIVMSG'),
 (9200000009,4,'2024-03-31T01:00:01.000Z',':friend PRIVMSG tester :hey');`

func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func TestSojuSelectionAndMessageSemantics(t *testing.T) {
	ctx := t.Context()
	file := backlogtest.SQLite(t, sojuSchema)
	before := fileDigest(t, file)
	for _, selection := range []backlog.Selection{{}, {User: 7}, {User: 7, Network: 100}, {User: 6, Network: 110}} {
		if s, err := backlog.OpenSoju(ctx, file, selection); err == nil {
			_ = s.Close()
			t.Fatal("implicit or cross-user mapping", selection)
		} else if choices, ok := errors.AsType[*backlog.SelectionError](err); !ok || len(choices.Options) == 0 {
			t.Fatalf("no choices %v", err)
		}
	}
	src, err := backlog.OpenSoju(ctx, file, backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	a := src.Archive
	if a.Nick != "tester" || len(a.Rooms) != 2 || !a.Rooms[0].Muted || a.Rooms[0].ReadBefore == nil || *a.Rooms[0].ReadBefore != 1711846799999 || a.Rooms[1].Kind != domain.BufferQuery {
		t.Fatalf("bad network details %+v", a)
	}
	var rows []history.ArchiveLine
	var kinds []domain.MessageKind
	err = src.ReadRoom(ctx, a.Rooms[0], func(line history.ArchiveLine) error {
		kinds = append(kinds, line.Kind)
		rows = append(rows, line)
		return nil
	})
	want := []domain.MessageKind{"join", "message", "message", "action", "notice", "topic", "mode", "nick", "kick", "part", "quit", "", ""}
	if err != nil || !slices.Equal(kinds, want) {
		t.Fatalf("events %q %v", kinds, err)
	}
	if rows[1].ID != 9050000005 || rows[2].ID != 9223372036854775700 || !reflect.DeepEqual(rows[1].Draft, rows[2].Draft) {
		t.Fatal("lost ties or high IDs")
	}
	if !rows[3].Highlight || rows[3].Text != "waves at tester" || rows[3].Nick != "sender" || rows[3].Time != 1711846800000 || rows[4].Text != "a test" || len(rows[4].Style) == 0 || !rows[4].Self || rows[4].MsgID != "example" {
		t.Fatalf("incorrect formatting or flags %+v", rows[3:5])
	}
	if rows[8].Text != "new bye" || rows[9].Text != "leaving" {
		t.Fatal("lost event details")
	}
	stop := errors.New("stop")
	if err := src.ReadRoom(ctx, a.Rooms[0], func(history.ArchiveLine) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("ignored cancellation %v", err)
	}
	err = src.ReadRoom(ctx, history.ArchiveRoom{ID: 1}, func(history.ArchiveLine) error { t.Fatal("other user"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if fileDigest(t, file) != before {
		t.Fatal("input changed")
	}
}

func TestRejectsNonSnapshotsAndViews(t *testing.T) {
	path := backlogtest.SQLite(t, sojuSchema)
	if err := os.WriteFile(path+"-wal", []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, filepath.Join(t.TempDir(), "missing.db"), backlogtest.SQLite(t, "CREATE TABLE User(id)"), backlogtest.SQLite(t, sojuSchema+"DROP TABLE Message;CREATE VIEW Message AS SELECT * FROM User;")} {
		if s, err := backlog.OpenSoju(t.Context(), file, backlog.Selection{User: 7, Network: 110}); err == nil {
			_ = s.Close()
			t.Fatal("accepted a non-snapshot")
		}
	}
}

func TestSojuModeAndTopic(t *testing.T) {
	ctx := t.Context()
	file := backlogtest.SQLite(t, sojuSchema+`
 INSERT INTO Message VALUES
 (9200000010,2,'2024-03-31T01:00:02.000Z',':oper MODE #chat +ok helper private-key'),
 (9200000011,2,'2024-03-31T01:00:02.000Z',':oper MODE #chat -k private-key'),
 (9200000012,2,'2024-03-31T01:00:02.000Z',':oper MODE #chat +v visitor'),
 (9200000013,2,'2024-03-31T01:00:03.000Z',':oper TOPIC #chat :' || char(2) || 'Important' || char(2));`)
	src, err := backlog.OpenSoju(ctx, file, backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var got []string
	err = src.ReadRoom(ctx, src.Archive.Rooms[0], func(line history.ArchiveLine) error {
		if line.ID >= 9200000010 && line.ID <= 9200000013 {
			got = append(got, line.Text)
			if line.Kind == domain.KindTopic && len(line.Style) == 0 {
				t.Error("lost topic formatting")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"+ok [hidden]", "-k [hidden]", "+v visitor", "Important"}) {
		t.Error("lost mode text or retained a channel key")
	}
}

func TestSojuPreviewAndRefill(t *testing.T) {
	ctx := t.Context()
	file := backlogtest.SQLite(t, sojuSchema)
	src, err := backlog.OpenSoju(ctx, file, backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	preview := func(path string, into domain.NetworkID, filters ...string) *history.ImportPlan {
		t.Helper()
		skip, err := domain.ParseEvents(filters)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := history.PreviewImport(ctx, path, src.Archive, src, history.ImportOptions{Into: into, Skip: skip, Compress: true})
		if err != nil {
			t.Fatal(err)
		}
		if plan.Report.Scanned != 14 || plan.Report.Total.Unsupported != 2 {
			t.Fatalf("missing rows %+v", plan.Report)
		}
		return plan
	}
	all := preview("", 0)
	if all.Report.Total.Added != 12 || all.Report.Total.Skipped != 0 {
		t.Fatal(all.Report)
	}
	for _, kind := range []string{"join", "part", "quit", "mode", "topic", "nick", "kick"} {
		report := preview("", 0, kind).Report
		if report.Total.Added != 11 || report.Total.Skipped != 1 || report.ByKind[domain.MessageKind(kind)].Skipped != 1 || report.Estimate >= all.Report.Estimate {
			t.Fatalf("excluding %s: %+v", kind, report)
		}
	}
	if r := preview("", 0, "join,quit", "part").Report; r.Total.Skipped != 3 {
		t.Fatal(r.Total)
	}
	p := preview("", 0, "activity")
	r := p.Report
	if r.Total.Added != 5 || r.ByKind[domain.KindAction].Added != 1 || r.ByKind[domain.KindNotice].Added != 1 || r.ByKind[domain.KindMessage].Added != 3 {
		t.Fatal(r)
	}
	clean := filepath.Join(t.TempDir(), "clean.db")
	id, err := p.Write(ctx, history.CopyOptions{Target: clean})
	if err != nil {
		t.Fatal(err)
	}
	fill := preview(clean, id)
	if fill.Report.Total.Processed != 5 || fill.Report.Total.Added != 7 || fill.Report.Renumbered != 0 {
		t.Fatal(fill.Report)
	}
	dest := filepath.Join(t.TempDir(), "complete.db")
	if _, err := fill.Write(ctx, history.CopyOptions{Target: dest}); err != nil {
		t.Fatal(err)
	}
	if again := preview(dest, id); again.Report.Total.Processed != 12 || again.Report.Total.Added != 0 {
		t.Fatal(again.Report)
	}
}
