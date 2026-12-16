package history_test

import (
	"bytes"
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

func archiveDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func TestLoungeHistoryMatchesSojuAndLiveOnce(t *testing.T) {
	ctx := t.Context()
	base := filepath.Join(t.TempDir(), "live.db")
	store, err := history.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	config := domain.NetworkConfig{Name: "Lantern", Nick: "tester", TLS: true, Address: "lantern.test:6697", Account: "owner", Channels: []domain.ChannelConfig{{Name: "#Chat", Muted: true}}, Secrets: domain.NetworkSecrets{AccountPassword: "fixture-only", ChannelKeys: map[string]string{"#Chat": "local-key"}}}
	n, err := store.SaveNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	room, _, err := store.EnsureBuffer(ctx, n.ID, "#Chat", domain.BufferChannel, true)
	if err != nil {
		t.Fatal(err)
	}
	live, err := store.Append(ctx, history.Draft{Buffer: room.ID, Kind: domain.KindMessage, Time: 1711846800004, Nick: "River", Text: "live", MsgID: "m"},
		history.Draft{Buffer: room.ID, Kind: domain.KindMessage, Time: 1711846800002, Nick: "sender", Text: "same"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, history.Draft{Buffer: room.ID, Kind: domain.KindMessage, Time: 1711846800005, Nick: "Another", Text: "reply", Reply: history.ReplyTarget{ID: live[0].ID}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Bookmark(ctx, live[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetRead(ctx, room.ID, domain.ReadChange{UpTo: live[0].ID}); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Networks(ctx)
	if err != nil || len(saved) != 1 || saved[0].Config.Secrets.AccountPassword != config.Secrets.AccountPassword || saved[0].Config.Secrets.ChannelKeys["#Chat"] != "local-key" {
		t.Fatal("missing initial saved settings")
	}
	key := store.KeyFilePath()
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	original := archiveDigest(t, base)
	soju, err := backlog.OpenSoju(ctx, backlogtest.SQLite(t, `
 CREATE TABLE User (id INTEGER PRIMARY KEY, username TEXT, nick TEXT);
 CREATE TABLE Network (id INTEGER PRIMARY KEY, user INTEGER, name TEXT,nick TEXT);
 CREATE TABLE MessageTarget (id INTEGER PRIMARY KEY,network INTEGER,target TEXT,muted INTEGER);
 CREATE TABLE Message (id INTEGER PRIMARY KEY,target INTEGER,time TEXT,raw TEXT);
 CREATE TABLE ReadReceipt (network INTEGER,target TEXT,timestamp TEXT);
 INSERT INTO User VALUES(7,'tester',NULL);
 INSERT INTO Network VALUES(110,7,'Lantern',NULL);
 INSERT INTO MessageTarget VALUES(2,110,'#chat',0);
 INSERT INTO Message VALUES
 (1,2,'2024-03-31T01:00:00.002Z',':sender PRIVMSG #chat :same'),
 (2,2,'2024-03-31T01:00:00.002Z',':sender PRIVMSG #chat :same'),
 (3,2,'2024-03-31T01:00:00.004Z','@msgid=m :river PRIVMSG #chat :live');`), backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer soju.Close()
	file := backlogtest.SQLite(t, `CREATE TABLE messages(id INTEGER PRIMARY KEY,network TEXT,channel TEXT,time INTEGER,type TEXT,msg TEXT,msgid TEXT);
 INSERT INTO messages VALUES
 (1,'l','#chat',1711846800004,'message','{"from":{"nick":"river"},"text":"live"}','m'),
 (2,'l','#chat',1711846800001,'message','{"from":{"nick":"river"},"text":"early"}',NULL),
 (3,'l','#chat',1711846800002,'message','{"from":{"nick":"sender"},"text":"same"}',NULL),
 (4,'l','#chat',1711846800002,'message','{"from":{"nick":"sender"},"text":"same"}',NULL),
 (5,'l','#chat',1711846800002,'message','{"from":{"nick":"sender"},"text":"same"}',NULL),
 (6,'l','#chat',1711846800000,'join','{"from":{"nick":"river"}}',NULL);`)
	src, err := backlog.OpenLounge(ctx, file, "l")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	path := base
	copyFrom := func(source *backlog.Snapshot, skip domain.Events, want history.ImportCounts) {
		t.Helper()
		p, err := history.PreviewImport(ctx, path, source.Archive, source, history.ImportOptions{Into: n.ID, Overlap: "match", Compress: true, Skip: skip})
		if err != nil {
			t.Fatal(err)
		}
		if p.Report.Total != want {
			t.Fatalf("%s got %+v want %+v", source.Archive.Format, p.Report.Total, want)
		}
		path = filepath.Join(t.TempDir(), "copy.db")
		if id, err := p.Write(ctx, history.CopyOptions{Target: path}); err != nil || id != n.ID {
			t.Fatalf("copy to %d: %v", id, err)
		}
		if err := history.Verify(ctx, path); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(history.KeyFile(path, "")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the archive copy included the key file: %v", err)
		}
		content, err := os.ReadFile(path)
		if err != nil || bytes.Contains(content, []byte(config.Secrets.AccountPassword)) || bytes.Contains(content, []byte(config.Secrets.ChannelKeys["#Chat"])) {
			t.Fatalf("expected a readable archive with encrypted credentials: %v", err)
		}
	}
	copyFrom(soju, 0, history.ImportCounts{Added: 1, Existing: 2})
	copyFrom(src, domain.AllEvents, history.ImportCounts{Added: 2, Existing: 3, Skipped: 1})
	copyFrom(soju, 0, history.ImportCounts{Processed: 3})
	copyFrom(src, 0, history.ImportCounts{Added: 1, Processed: 5})
	copyFrom(src, 0, history.ImportCounts{Processed: 6})
	if archiveDigest(t, base) != original {
		t.Fatal("live input changed")
	}
	if unmounted, err := history.Open(ctx, path); !errors.Is(err, history.ErrKeyMissing) {
		if unmounted != nil {
			_ = unmounted.Close(ctx)
		}
		t.Fatalf("opening the copy without its key returned %v", err)
	}
	result, err := history.OpenWith(ctx, path, history.Options{KeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close(ctx)
	networks, err := result.Networks(ctx)
	if err != nil || !reflect.DeepEqual(networks, saved) {
		t.Fatal("connection or channel settings changed")
	}
	page, err := result.Reader().Page(ctx, room.ID, history.Latest(), 30)
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, m := range page.Messages {
		text = append(text, m.Text)
	}
	if !slices.Equal(text, []string{"", "early", "same", "same", "live", "same", "reply"}) {
		t.Fatalf("merged history %q", text)
	}
	target, reply := page.Messages[4], page.Messages[6]
	if !target.Bookmarked || reply.Reply == nil || reply.Reply.To != target.ID {
		t.Fatal("lost bookmark or reply")
	}
	buffers, err := result.Reader().Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range buffers {
		if b.ID == room.ID {
			if b.ReadUpTo != target.ID || !b.Muted {
				t.Fatal("changed read position or mute")
			}
			return
		}
	}
	t.Fatal("missing original channel")
}
