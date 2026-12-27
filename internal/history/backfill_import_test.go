package history_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const importedMoment int64 = 1711846800

func importedLine(room domain.BufferID, second int, text string) history.Draft {
	return history.Draft{Buffer: room, Kind: domain.KindMessage, Time: domain.UnixMilli((importedMoment + int64(second)) * 1000), Nick: "ivy", Text: text}
}

func sojuArchive(ctx context.Context, t *testing.T) (*backlog.Snapshot, error) {
	return backlog.OpenSoju(ctx, backlogtest.SQLite(t, `
 CREATE TABLE User (id INTEGER PRIMARY KEY, username TEXT, nick TEXT);
 CREATE TABLE Network (id INTEGER PRIMARY KEY, user INTEGER, name TEXT,nick TEXT);
 CREATE TABLE MessageTarget (id INTEGER PRIMARY KEY,network INTEGER,target TEXT,muted INTEGER);
 CREATE TABLE Message (id INTEGER PRIMARY KEY,target INTEGER,time TEXT,raw TEXT);
 CREATE TABLE ReadReceipt (network INTEGER,target TEXT,timestamp TEXT);
 INSERT INTO User VALUES(7,'tester',NULL);
 INSERT INTO Network VALUES(110,7,'Lantern',NULL);
 INSERT INTO MessageTarget VALUES(2,110,'#chat',0);
 INSERT INTO Message VALUES
 (1,2,'2024-03-31T01:00:00.000Z',':ivy PRIVMSG #chat :oldest'),
 (2,2,'2024-03-31T01:00:01.000Z',':ivy PRIVMSG #chat :old one'),
 (3,2,'2024-03-31T01:00:02.000Z',':ivy PRIVMSG #chat :old two'),
 (4,2,'2024-03-31T01:00:03.000Z',':ivy PRIVMSG #chat :live');`), backlog.Selection{User: 7, Network: 110})
}

func loungeArchive(ctx context.Context, t *testing.T) (*backlog.Snapshot, error) {
	var statement strings.Builder
	statement.WriteString(`CREATE TABLE messages(id INTEGER PRIMARY KEY,network TEXT,channel TEXT,time INTEGER,type TEXT,msg TEXT,msgid TEXT);`)
	for i, text := range []string{"oldest", "old one", "old two", "live"} {
		fmt.Fprintf(&statement, `INSERT INTO messages VALUES(%d,'l','#chat',%d,'message','{"from":{"nick":"ivy"},"text":%q}',NULL);`, i+1, (importedMoment+int64(i))*1000, text)
	}
	return backlog.OpenLounge(ctx, backlogtest.SQLite(t, statement.String()), "l")
}

func quasselArchive(ctx context.Context, t *testing.T) (*backlog.Snapshot, error) {
	return backlog.OpenQuassel(ctx, backlogtest.SQLite(t, `
 CREATE TABLE coreinfo(key TEXT PRIMARY KEY, value TEXT);
 CREATE TABLE quasseluser(userid INTEGER PRIMARY KEY,username TEXT, password TEXT);
 CREATE TABLE network(networkid INTEGER PRIMARY KEY,userid INTEGER,networkname TEXT, perform TEXT);
 CREATE TABLE buffer(bufferid INTEGER PRIMARY KEY, userid INTEGER, networkid INTEGER, buffername TEXT,buffertype INTEGER,lastseenmsgid INTEGER, markerlinemsgid INTEGER,joined INTEGER,key TEXT);
 CREATE TABLE sender(senderid INTEGER PRIMARY KEY,sender TEXT);
 CREATE TABLE backlog(messageid INTEGER PRIMARY KEY,time INTEGER,bufferid INTEGER,type INTEGER,flags INTEGER,senderid INTEGER,senderprefixes TEXT,message TEXT);
 CREATE INDEX backlog_buffer_time_idx ON backlog(bufferid,time);
 INSERT INTO coreinfo VALUES('schemaversion','32');
 INSERT INTO quasseluser VALUES(3,'one','private');
 INSERT INTO network VALUES(1,3,'Lantern','never run');
 INSERT INTO buffer VALUES(2,3,1,'#chat',2,0,0,0,'unused');
 INSERT INTO sender VALUES(1,'ivy!id@some.where');
 INSERT INTO backlog VALUES
 (1,1711846800000,2,1,0,1,'','oldest'),
 (2,1711846801000,2,1,0,1,'','old one'),
 (3,1711846802000,2,1,0,1,'','old two'),
 (4,1711846803000,2,1,0,1,'','live');`), backlog.Selection{User: 3, Network: 1})
}

func TestArchivesMergeIntoANetworkWithOldMessages(t *testing.T) {
	for name, open := range map[string]func(context.Context, *testing.T) (*backlog.Snapshot, error){
		"soju": sojuArchive, "lounge": loungeArchive, "quassel": quasselArchive,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "blabbrr.db")
			store, err := history.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			key := store.KeyFilePath()
			offline := func(work func()) {
				t.Helper()
				if err := store.Close(ctx); err != nil {
					t.Fatal(err)
				}
				work()
				if store, err = history.Open(ctx, path); err != nil {
					t.Fatal(err)
				}
			}
			network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "Lantern", Nick: "tester", Address: "lantern.test:6697"})
			if err != nil {
				t.Fatal(err)
			}
			room, _, err := store.EnsureBuffer(ctx, network.ID, "#chat", domain.BufferChannel, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Append(ctx, importedLine(room.ID, 3, "live")); err != nil {
				t.Fatal(err)
			}
			if err := store.StageBackfill(ctx, network.ID, history.BackfillPage{
				Buffer: room.ID, Through: "end", Lines: []history.Draft{importedLine(room.ID, 1, "old one"), importedLine(room.ID, 2, "old two")},
			}); err != nil {
				t.Fatal(err)
			}
			archive, err := open(ctx, t)
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			options := history.ImportOptions{Into: network.ID, Overlap: "match"}
			refused := func() {
				if _, err := history.PreviewImport(ctx, path, archive.Archive, archive, options); !errors.Is(err, history.ErrBackfillRunning) {
					t.Fatalf("an import during a backfill answered %v", err)
				}
			}
			offline(refused)
			state, err := store.Reader().Backfill(ctx, network.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.StageBackfill(ctx, network.ID, history.BackfillPage{Buffer: room.ID, After: state.Fetched[room.ID], Through: "end"}); err != nil {
				t.Fatal(err)
			}
			if err := store.SettleBackfill(ctx, network.ID); err != nil {
				t.Fatal(err)
			}
			offline(refused)
			if step, err := store.PlaceBackfill(ctx, network.ID); err != nil || !step.Done {
				t.Fatalf("placing gave %+v: %v", step, err)
			}
			before, err := store.Reader().Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Close(ctx); err != nil {
				t.Fatal(err)
			}
			plan, err := history.PreviewImport(ctx, path, archive.Archive, archive, options)
			if err != nil {
				t.Fatal(err)
			}
			if want := (history.ImportCounts{Added: 1, Existing: 3}); plan.Report.Total != want {
				t.Fatalf("the preview counts %+v, want %+v", plan.Report.Total, want)
			}
			target := filepath.Join(t.TempDir(), "copy.db")
			if _, err := plan.Write(ctx, history.CopyOptions{Target: target}); err != nil {
				t.Fatal(err)
			}
			if err := history.Verify(ctx, target); err != nil {
				t.Fatal(err)
			}
			merged, err := history.OpenWith(ctx, target, history.Options{KeyFile: key})
			if err != nil {
				t.Fatal(err)
			}
			defer merged.Close(context.WithoutCancel(ctx))
			added, err := merged.Append(ctx, importedLine(room.ID, 9, "later"))
			if err != nil || added[0].ID <= before {
				t.Fatalf("the next message has %+v after %d: %v", added, before, err)
			}
			if state, err := merged.Reader().Backfill(ctx, network.ID); err != nil || state.Stage != history.BackfillDone || state.Placed != 2 {
				t.Fatalf("the finished backfill is now %+v: %v", state, err)
			}
			page, err := merged.Reader().Page(ctx, room.ID, history.Latest(), 50)
			if err != nil {
				t.Fatal(err)
			}
			var texts []string
			for _, m := range page.Messages {
				texts = append(texts, m.Text)
			}
			if want := []string{"oldest", "old one", "old two", "live", "later"}; !slices.Equal(texts, want) {
				t.Fatalf("the chat reads %q, want %q", texts, want)
			}
		})
	}
}
