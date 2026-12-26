package backlog_test

import (
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestSojuSaysWhenAnAudienceIsUnknown(t *testing.T) {
	ctx := t.Context()
	src, err := backlog.OpenSoju(ctx, backlogtest.SQLite(t, sojuSchema+`
 DELETE FROM Message;
 INSERT INTO Message VALUES
 (1,2,'2024-03-31T01:00:00.000Z','@time=2024-03-31T01:00:00.000Z :sender PRIVMSG #Chat :from a text log'),
 (2,2,'2024-03-31T01:00:01.000Z',':sender!me@localhost PRIVMSG #Chat :with a host'),
 (3,2,'2024-03-31T01:00:02.001Z',':sender PRIVMSG #Chat :with an exact time'),
 (4,2,'2024-03-31T01:00:03.000Z','@msgid=a :sender PRIVMSG #Chat :with an ID'),
 (5,2,'2024-03-31T01:00:04.000Z',':sender PRIVMSG @#Chat :for the ops');`), backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	plan, err := history.PreviewImport(ctx, "", src.Archive, src, history.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "copy.db")
	network, err := plan.Write(ctx, history.CopyOptions{Target: target})
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	messages, _, err := store.Reader().Since(ctx, 0, 20)
	if err != nil || len(messages) != 5 {
		t.Fatalf("the archive reads %+v, %v", messages, err)
	}
	for i, message := range messages {
		if message.AudienceUnknown != (i == 0) {
			t.Errorf("%q arrived as %+v", message.Text, message)
		}
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	older := rewritten{src, func(line *history.ArchiveLine) { line.AudienceUnknown = false }}
	recognized, err := history.PreviewImport(ctx, target, src.Archive, older, history.ImportOptions{Into: network})
	if err != nil || recognized.Report.Total != (history.ImportCounts{Processed: 5}) {
		t.Errorf("an archive that an older version imported counts as %+v: %v", recognized, err)
	}
}
