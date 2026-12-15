package backlog_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const loungeSchema = `CREATE TABLE messages(id INTEGER PRIMARY KEY AUTOINCREMENT,network TEXT,channel TEXT,time INTEGER,type TEXT,msg TEXT,msgid TEXT);
 CREATE INDEX network_channel_time ON messages(network,channel,time);`

func TestLoungeHistoryMessages(t *testing.T) {
	ctx := t.Context()
	file := backlogtest.SQLite(t, loungeSchema+`INSERT INTO messages VALUES
 (5,'one','#CHAT',12,'action','{"from":{"nick":"Echo","mode":"+"},"text":"waves","self":true,"msgid":"old"}',NULL),
 (7,'one','#chat',10,'message','{"from":{"nick":"River"},"text":"hello","highlight":true,"msgid":"fallback"}','new'),
 (9,'one','#chat',13,'mode','{"text":"+k disposable"}',NULL),
 (12,'one','#chat',14,'away','{}',NULL),
 (13,'one','#chat',15,'message','bad',NULL),
 (14,'one','echo',12,'notice','{"text":"server notice"}',NULL),
 (15,'one','echo',12,'message','{"from":{"nick":"Echo"},"text":"private chat"}',NULL),
 (16,'one','server',11,'notice','{"text":"other notice"}',NULL),
 (17,'one',NULL,12,'message','{}',NULL),
 (18,'other','#chat',12,'message','{"text":"wrong network"}',NULL),
 (19,'one','#chat',NULL,'message','{}',NULL),
 (9050000005,'one','#CHAT',10,'notice','{"text":"channel notice"}',NULL);`)
	before := fileDigest(t, file)
	src, err := backlog.OpenLounge(ctx, file, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	a := src.Archive
	if a.Unassigned != 1 || a.OtherNetworks != 1 || len(a.Rooms) != 3 || a.UUID != "one" {
		t.Fatalf("inventory %+v", a)
	}
	var rows []history.ArchiveLine
	for _, room := range a.Rooms {
		rows = rows[:0]
		if err := src.ReadRoom(ctx, room, func(line history.ArchiveLine) error { rows = append(rows, line); return nil }); err != nil {
			t.Fatal(err)
		}
		switch room.Kind {
		case domain.BufferServer:
			if len(rows) != 2 || rows[0].Text != "other notice" || rows[1].Text != "server notice" {
				t.Fatal("server notice routing")
			}
		case domain.BufferQuery:
			if len(rows) != 1 || rows[0].Text != "private chat" {
				t.Fatal("private message routing")
			}
		case domain.BufferChannel:
			var kinds []domain.MessageKind
			for _, line := range rows {
				kinds = append(kinds, line.Kind)
			}
			if !slices.Equal(kinds, []domain.MessageKind{"", "message", "notice", "action", "mode", "", ""}) {
				t.Fatalf("channel %q", kinds)
			}
			if rows[1].MsgID != "new" || !rows[1].Highlight || rows[2].ID != 9050000005 || rows[3].MsgID != "old" || !rows[3].Self || rows[3].Role != domain.RoleVoice || rows[4].Text != "+k [hidden]" {
				t.Fatal("changed IDs, marks or redaction")
			}
		default:
			t.Fatalf("unexpected room %v", room)
		}
	}
	stop := errors.New("stop")
	if err := src.ReadRoom(ctx, a.Rooms[0], func(history.ArchiveLine) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("stop %v", err)
	}
	p, err := history.PreviewImport(ctx, "", a, src, history.ImportOptions{})
	if err != nil || p.Report.Scanned != 10 || p.Report.Total != (history.ImportCounts{Added: 7, Unsupported: 3}) || fileDigest(t, file) != before {
		t.Fatalf("preview %v %v", p, err)
	}
}
