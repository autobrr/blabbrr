package backlog_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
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
			if line.ID == 9200000013 && (line.Kind != domain.KindTopic || !slices.Equal(line.Style, []domain.Span{{Text: "Important", Bold: true}})) {
				t.Error("lost the formatted topic")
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

type savedMode history.ArchiveLine

func (m savedMode) ReadRoom(_ context.Context, _ history.ArchiveRoom, yield func(history.ArchiveLine) error) error {
	return yield(history.ArchiveLine(m))
}

func TestSojuMatchesModeBeforeRedaction(t *testing.T) {
	ctx := t.Context()
	const schema = sojuSchema + `
 DELETE FROM Message;
 DELETE FROM MessageTarget WHERE id<>2;
 INSERT INTO Message VALUES
 (1,2,'2024-03-31T01:00:00.000Z','@msgid=m :oper MODE #chat +k fixture-a'),
 (2,2,'2024-03-31T01:00:00.000Z','@msgid=m :oper MODE #chat +k fixture-b');`
	open := func(schema string) *backlog.Snapshot {
		t.Helper()
		s, err := backlog.OpenSoju(ctx, backlogtest.SQLite(t, schema), backlog.Selection{User: 7, Network: 110})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	src := open(schema)
	saved := savedMode{ID: 1, Time: 1711846800000, Kind: domain.KindMode, Nick: "oper", Text: "+k fixture-a", MsgID: "m"}
	seed, err := history.PreviewImport(ctx, "", src.Archive, saved, history.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(t.TempDir(), "saved.db")
	n, err := seed.Write(ctx, history.CopyOptions{Target: base})
	if err != nil {
		t.Fatal(err)
	}
	opts := history.ImportOptions{Into: n, Overlap: "match"}
	plan, err := history.PreviewImport(ctx, base, src.Archive, src, opts)
	if err != nil || plan.Report.Total != (history.ImportCounts{Existing: 1, Added: 1}) {
		t.Fatalf("expected one match and one distinct key change: %v", err)
	}
	target := filepath.Join(t.TempDir(), "copy.db")
	if _, err := plan.Write(ctx, history.CopyOptions{Target: target}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || bytes.Contains(data, []byte("fixture-b")) {
		t.Fatal("the copy must hide imported channel keys")
	}
	again, err := history.PreviewImport(ctx, target, src.Archive, src, opts)
	if err != nil || again.Report.Total.Processed != 2 {
		t.Fatalf("reimport did not recognize the same snapshot: %v", err)
	}
	changed := open(strings.NewReplacer("fixture-a", "fixture-c", "fixture-b", "fixture-d").Replace(schema))
	next, err := history.PreviewImport(ctx, target, changed.Archive, changed, opts)
	if err != nil || next.Report.Total != (history.ImportCounts{Added: 2}) {
		t.Fatalf("a distinct key change was mistaken for a prior import: %v", err)
	}
}

func TestSojuQueryMentionsAndOutOfOrderReplies(t *testing.T) {
	ctx := t.Context()
	file := backlogtest.SQLite(t, sojuSchema+`
 DELETE FROM Message;
 INSERT INTO Message VALUES
 (1,4,'2024-03-31T01:00:00.001Z','@msgid=orig :tester PRIVMSG friend :original'),
 (2,4,'2024-03-31T01:00:00.000Z','@+reply=orig :friend PRIVMSG tester :hello'),
 (3,4,'2024-03-31T01:00:00.002Z','@+reply=other :tester PRIVMSG friend :sent'),
 (4,2,'2024-03-31T01:00:00.003Z','@msgid=other :friend PRIVMSG #chat :hello'),
 (5,2,'2024-03-31T01:00:00.004Z','@msgid=orig :friend PRIVMSG #chat :hi tester');`)
	src, err := backlog.OpenSoju(ctx, file, backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	p, err := history.PreviewImport(ctx, "", src.Archive, src, history.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	if _, err := p.Write(ctx, history.CopyOptions{Target: path}); err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	mentions, err := store.Reader().Mentions(ctx, 0, 10)
	if err != nil || len(mentions) != 2 || mentions[0].Text != "hello" || mentions[1].Text != "hi tester" {
		t.Errorf("expected the incoming query and channel mention, got %d (%v)", len(mentions), err)
	}
	rows, _, err := store.Reader().Since(ctx, 0, 10)
	if err != nil || len(rows) != 5 || rows[2].Reply == nil || rows[2].Reply.To != rows[3].ID || rows[2].Reply.Snippet != "original" || rows[4].Reply != nil {
		t.Fatalf("expected the reply to its later target in the same room: %v", err)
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

func TestSojuBeforeMutedConversations(t *testing.T) {
	file := backlogtest.SQLite(t, sojuSchema+"ALTER TABLE MessageTarget DROP COLUMN muted;")
	src, err := backlog.OpenSoju(t.Context(), file, backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	rooms := src.Archive.Rooms
	if len(rooms) != 2 || rooms[0].Name != "#chat" || rooms[0].Muted || rooms[0].ReadBefore == nil || rooms[1].Muted {
		t.Fatalf("expected both chats unmuted with the channel read marker intact, got %+v", rooms)
	}
}

func TestReadsTheDatabaseOfEachSojuRelease(t *testing.T) {
	for _, version := range []string{"v0.6.0", "v0.8.2", "v0.11.1"} {
		t.Run(version, func(t *testing.T) {
			server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(server.Close)
			soju := backlogtest.StartSoju(t, version, "db", server.Addr(), backlogtest.SojuTalk{})
			await := func(what string, done func() bool) {
				t.Helper()
				for expired, tick := time.After(10*time.Second), time.Tick(20*time.Millisecond); !done(); {
					select {
					case <-expired:
						t.Fatalf("soju did not %s", what)
					case <-tick:
					}
				}
			}
			await("join the channel", func() bool { return slices.Contains(server.Members("#lounge"), "silt") })
			server.Say("zephyr", "silt", "morning")
			await("save the message", func() bool { return len(soju.Said(t, "zephyr")) == 1 })

			snapshot, err := backlog.OpenSoju(t.Context(), soju.Backup(t), backlog.Selection{})
			if err != nil {
				t.Fatal(err)
			}
			defer snapshot.Close()
			var said []string
			for _, room := range snapshot.Archive.Rooms {
				if room.Name != "zephyr" || room.Muted {
					continue
				}
				if err := snapshot.ReadRoom(t.Context(), room, func(line history.ArchiveLine) error {
					said = append(said, line.Nick+": "+line.Text)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(said, []string{"zephyr: morning"}) {
				t.Errorf("read %q", said)
			}
		})
	}
}
