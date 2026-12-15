package backlog_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const quasselTables = `
 CREATE TABLE coreinfo(key TEXT PRIMARY KEY, value TEXT);
 CREATE TABLE quasseluser(userid INTEGER PRIMARY KEY,username TEXT, password TEXT);
 CREATE TABLE network(networkid INTEGER PRIMARY KEY,userid INTEGER,networkname TEXT, perform TEXT);
 CREATE TABLE buffer(bufferid INTEGER PRIMARY KEY, userid INTEGER, networkid INTEGER, buffername TEXT,buffertype INTEGER,lastseenmsgid INTEGER, markerlinemsgid INTEGER,joined INTEGER,key TEXT);
 CREATE TABLE sender(senderid INTEGER PRIMARY KEY,sender TEXT);
 CREATE TABLE backlog(messageid INTEGER PRIMARY KEY,time INTEGER,bufferid INTEGER,type INTEGER,flags INTEGER,senderid INTEGER,senderprefixes TEXT,message TEXT);
 CREATE INDEX backlog_buffer_time_idx ON backlog(bufferid,time);
 INSERT INTO coreinfo VALUES('schemaversion','32');
 INSERT INTO quasseluser VALUES(3,'one','private'),(4,'other','private');
 INSERT INTO network VALUES(1,3,'Lantern','never run'),(2,4,'Lantern','never run'),(3,3,'Harbor','never run');
 INSERT INTO buffer VALUES
 (1,3,1,'',1,0,9,0,'unused'),
 (2,3,1,'#room',2,9007199254741002,0,0,'unused'),
 (3,3,1,'friend',4,0,0,1,'unused'),
 (4,3,1,'group',8,0,0,0,'unused'),
 (5,4,2,'#room',2,0,0,0,'unused'),
 (6,3,3,'#room',2,0,0,0,'unused'),
 (7,4,1,'#wrong',2,0,0,0,'unused');
 INSERT INTO sender VALUES(1,'alpha!id@some.where'),(2,'me!a@b'),(3,'');
 INSERT INTO backlog VALUES
 (10,1711850399999,1,1024,0,3,'','server message'),
 (11,1711850400000,3,2,0,1,'+','notice'),
 (12,1711850401000,4,1,0,1,'','group'),
 (13,1711850400000,5,1,2,1,'','wrong user'),
 (14,1711850400000,6,1,0,1,'','wrong network'),
 (15,1711850400000,7,1,2,1,'','bad owner'),
 (16,1711850400000,8,1,0,1,'','missing buffer'),
 (9007199254741002,1711850399999,2,1,2,1,'+@','again'),
 (9007199254741000,1711850399999,2,1,1,2,'~','hello'),
 (9007199254741010,1711850399999,2,1,2,1,'+@','again'),
 (9007199254741012,1711850400000,2,4,0,1,'','waves'),
 (9007199254741015,1711850401000,2,32,1,2,'','#room'),
 (9007199254741018,1711850401000,2,64,0,1,'','leaves'),
 (9007199254741030,1711850401000,2,128,0,1,'','bye'),
 (9007199254741040,1711850401000,2,256,0,1,'','nick reason'),
 (9007199254741050,1711850401000,2,8,0,1,'','new'),
 (9007199254741052,1711850401000,2,16,0,1,'','#room +k private-key'),
 (9007199254741054,1711850401000,2,16384,0,3,'','alpha has changed topic for #room to: "topic"'),
 (9007199254741056,1711850401000,2,32768,0,3,'','a!u@host#:#b!s@host#:#netsplit'),
 (9007199254741057,1711850401000,2,65536,0,3,'','a!u@host#:#b!s@host#:#netsplit'),
 (9007199254741058,1711850401000,2,8192,0,1,'','unsupported'),
 (9007199254741059,1711850401000,2,1,0,1,'',NULL),
 (9007199254741060,1711850401000,2,1,0,99,'','missing sender'),
 (9007199254741061,1711850401000,2,4096,0,1,'','error');
`

func TestQuasselSQLite(t *testing.T) {
	file := backlogtest.SQLite(t, quasselTables+"UPDATE backlog SET message=char(2)||message||char(2) WHERE messageid=9007199254741000;")
	before := fileDigest(t, file)
	checkQuassel(t, func(ctx context.Context, s backlog.Selection) (*backlog.Snapshot, error) {
		return backlog.OpenQuassel(ctx, file, s)
	})
	if fileDigest(t, file) != before {
		t.Fatal("the input changed")
	}
}

func checkQuassel(t *testing.T, open func(context.Context, backlog.Selection) (*backlog.Snapshot, error)) {
	t.Helper()
	ctx := t.Context()
	for _, s := range []backlog.Selection{{}, {User: 3}, {User: 4, Network: 1}, {User: 3, Network: 2}} {
		if src, err := open(ctx, s); err == nil {
			_ = src.Close()
			t.Fatal("wrong owner", s)
		} else if _, ok := errors.AsType[*backlog.SelectionError](err); !ok {
			t.Fatal(err)
		}
	}
	src, err := open(ctx, backlog.Selection{User: 3, Network: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	a := src.Archive
	if a.Name != "Lantern" || a.Owner != 3 || a.Network != 1 || a.Unassigned != 2 || len(a.Rooms) != 4 ||
		a.Rooms[0].Name != domain.ServerBufferName || a.Rooms[0].Kind != domain.BufferServer ||
		a.Rooms[1].Name != "#room" || a.Rooms[1].Kind != domain.BufferChannel || a.Rooms[1].ReadThrough == nil || *a.Rooms[1].ReadThrough != 9007199254741002 ||
		a.Rooms[2].Kind != domain.BufferQuery || a.Rooms[3].Kind != "" {
		t.Fatalf("unexpected archive %#v", a)
	}
	var rows []history.ArchiveLine
	if err := src.ReadRoom(ctx, a.Rooms[1], func(line history.ArchiveLine) error { rows = append(rows, line); return nil }); err != nil {
		t.Fatal(err)
	}
	kinds := []domain.MessageKind{"message", "message", "message", "action", "join", "part", "quit", "kick", "nick", "mode", "topic", "join", "quit", "", "", "", "error"}
	if len(rows) != len(kinds) {
		t.Fatal(len(rows))
	}
	for i, r := range rows {
		if r.Kind != kinds[i] || strings.Contains(r.Text, "private-key") || strings.Contains(r.Nick, "!") {
			t.Errorf("row %d wrong kind, key or sender", i)
		}
	}
	if topic := rows[10]; topic.Nick != "" || topic.Text != `alpha has changed topic for #room to: "topic"` {
		t.Errorf("topic announcement changed: %+v", topic)
	}
	if rows[0].ID != 9007199254741000 || rows[0].Time != 1711850399999 || rows[0].Nick != "me" || rows[0].Role != domain.RoleOwner || !rows[0].Self || len(rows[0].Style) != 1 || rows[0].Text != "hello" ||
		rows[1].Nick != "alpha" || !rows[1].Highlight || rows[1].Role != domain.RoleOp || rows[1].Text != rows[2].Text || rows[3].Time != 1711850400000 || rows[11].Nick != "a, b" {
		t.Fatal("message metadata, ties or time changed")
	}
	if err := src.ReadRoom(ctx, history.ArchiveRoom{ID: 5}, func(history.ArchiveLine) error { t.Fatal("cross-account history"); return nil }); err != nil {
		t.Fatal(err)
	}
	interrupted := errors.New("stop")
	if err := src.ReadRoom(ctx, a.Rooms[1], func(history.ArchiveLine) error { return interrupted }); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	testQuasselImport(t, src)
	checkQuasselModes(t, src)
}

func checkQuasselModes(t *testing.T, src *backlog.Snapshot) {
	t.Helper()
	ctx := t.Context()
	a := src.Archive
	a.Rooms = a.Rooms[1:2]
	for _, tc := range []struct {
		mode string
		want history.ImportCounts
	}{
		{"+k private-key", history.ImportCounts{Existing: 1}},
		{"+k other-key", history.ImportCounts{Added: 1}},
	} {
		line := savedMode{ID: 1, Time: 1711850401000, Nick: "alpha", Kind: domain.KindMode, Text: tc.mode}
		seed, err := history.PreviewImport(ctx, "", a, line, history.ImportOptions{})
		if err != nil {
			t.Fatal(err)
		}
		db := filepath.Join(t.TempDir(), "saved.db")
		network, err := seed.Write(ctx, history.CopyOptions{Target: db})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := history.PreviewImport(ctx, db, a, src, history.ImportOptions{Into: network, Overlap: "match"})
		if err != nil {
			t.Fatal(err)
		}
		if got := plan.Report.ByKind[domain.KindMode]; got != tc.want {
			t.Errorf("MODE overlap before masking = %+v, want %+v", got, tc.want)
		}
	}
}

func testQuasselImport(t *testing.T, src *backlog.Snapshot) {
	t.Helper()
	ctx := t.Context()
	preview := func(path string, into domain.NetworkID, filters ...string) *history.ImportPlan {
		skip, err := domain.ParseEvents(filters)
		if err != nil {
			t.Fatal(err)
		}
		p, err := history.PreviewImport(ctx, path, src.Archive, src, history.ImportOptions{Into: into, Skip: skip, Compress: true})
		if err != nil {
			t.Fatal(err)
		}
		if p.Report.Scanned != 20 || p.Report.Total.Unsupported != 4 {
			t.Fatal(p.Report)
		}
		return p
	}
	all := preview("", 0)
	for k, n := range map[string]int64{"join": 2, "quit": 2, "part": 1, "nick": 1, "mode": 1, "topic": 1, "kick": 1, "activity": 9} {
		report := preview("", 0, k).Report
		if report.Total.Skipped != n || report.Total.Added != 16-n || report.Estimate >= all.Report.Estimate {
			t.Fatal(k, report)
		}
	}
	p := preview("", 0, "join,quit", "part")
	if p.Report.Total.Skipped != 5 || p.Report.Total.Added != 11 || p.Report.ByKind[domain.KindAction].Added != 1 {
		t.Fatal(p.Report)
	}
	dest := filepath.Join(t.TempDir(), "copy.db")
	id, err := p.Write(ctx, history.CopyOptions{Target: dest})
	if err != nil {
		t.Fatal(err)
	}
	fill := preview(dest, id)
	if fill.Report.Total.Added != 5 || fill.Report.Total.Processed != 11 || fill.Report.Renumbered != 0 {
		t.Fatal(fill.Report)
	}
	done := filepath.Join(t.TempDir(), "more.db")
	_, err = fill.Write(ctx, history.CopyOptions{Target: done})
	if err != nil {
		t.Fatal(err)
	}
	again := preview(done, id)
	if again.Report.Total.Processed != 16 || again.Report.Total.Added != 0 || again.Report.Unassigned != 2 {
		t.Fatal(again.Report)
	}
	blob, err := os.ReadFile(done)
	if err != nil || strings.Contains(string(blob), "private-key") || strings.Contains(string(blob), "never run") {
		t.Fatal("an excluded value was copied", err)
	}
}

func TestQuasselLayoutAndSnapshot(t *testing.T) {
	for i, schema := range []string{
		strings.Replace(quasselTables, "'32'", "'31'", 1),
		strings.Replace(quasselTables, "time INTEGER", "time TEXT", 1),
		strings.Replace(quasselTables, "senderprefixes TEXT", "unused TEXT", 1),
	} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			file := backlogtest.SQLite(t, schema)
			if src, err := backlog.OpenQuassel(t.Context(), file, backlog.Selection{User: 3, Network: 1}); err == nil {
				_ = src.Close()
				t.Fatal("unsupported layout")
			}
		})
	}
}

func TestQuasselRejectNetworkAddresses(t *testing.T) {
	for _, s := range []string{"", "localhost", "127.0.0.1", "postgres://user@host/db", "@abstract", "relative"} {
		_, err := backlog.OpenQuasselPostgres(t.Context(), backlog.Postgres{Socket: s, Database: "quassel", Port: 5432}, backlog.Selection{})
		if err == nil || !strings.Contains(err.Error(), "socket") {
			t.Fatalf("not rejected locally for %q: %v", s, err)
		}
	}
}

func TestQuasselIDGapsAndClockReversal(t *testing.T) {
	ctx := t.Context()
	file := backlogtest.SQLite(t, quasselTables+`
 WITH RECURSIVE sequence(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM sequence WHERE i<9934)
 INSERT INTO backlog SELECT 9007199254741200+i*31,1711850410000,3,1,0,1,'+','same' FROM sequence;
 INSERT INTO backlog VALUES (9007199254741099,1711850390000,2,1,0,1,'','arrives late');
 `)
	src, err := backlog.OpenQuassel(ctx, file, backlog.Selection{User: 3, Network: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	checkQuasselKeyset(t, src)
}

func checkQuasselKeyset(t *testing.T, src *backlog.Snapshot) {
	t.Helper()
	ctx := t.Context()
	var count int
	var prev history.ArchiveLine
	err := src.ReadRoom(ctx, src.Archive.Rooms[2], func(l history.ArchiveLine) error {
		if count > 0 && (l.ID != 9007199254741200+int64(count)*31 || l.ID <= prev.ID || l.Text != "same") {
			t.Fatalf("cursor lost row %d, got %d after %d, at %d, kind %s", count, l.ID, prev.ID, l.Time, l.Kind)
		}
		prev = l
		count++
		return nil
	})
	if err != nil || count != 9935 {
		t.Fatal(count, err)
	}
	plan, err := history.PreviewImport(ctx, "", src.Archive, src, history.ImportOptions{Compress: true})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	id, err := plan.Write(ctx, history.CopyOptions{Target: path})
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	rooms, err := store.Reader().Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rooms {
		if r.Name == "#room" && r.Network == id {
			if r.ReadUpTo != 0 {
				t.Fatal("marking an older ID as read would mark the late, unread line read", r.ReadUpTo)
			}
			return
		}
	}
	t.Fatal("missing room")
}
