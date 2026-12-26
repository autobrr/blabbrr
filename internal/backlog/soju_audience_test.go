package backlog_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

type rewritten struct {
	history.ArchiveSource
	change func(*history.ArchiveLine)
}

func (r rewritten) ReadRoom(ctx context.Context, room history.ArchiveRoom, yield func(history.ArchiveLine) error) error {
	return r.ArchiveSource.ReadRoom(ctx, room, func(line history.ArchiveLine) error {
		r.change(&line)
		return yield(line)
	})
}

func TestSojuKeepsTheAudienceOfMessagesToTheOps(t *testing.T) {
	ctx := t.Context()
	src, err := backlog.OpenSoju(ctx, backlogtest.SQLite(t, sojuSchema+`
 DELETE FROM Message;
 INSERT INTO Message VALUES
 (1,2,'2024-03-31T01:00:00.001Z','@msgid=a :sender!me@localhost PRIVMSG @#Chat :' || char(2) || 'hi' || char(2) || ' there'),
 (2,2,'2024-03-31T01:00:00.001Z','@msgid=b :sender!me@localhost PRIVMSG #Chat :' || char(2) || 'hi' || char(2) || ' there'),
 (3,2,'2024-03-31T01:00:00.002Z',':sender!me@localhost NOTICE @+#Chat :psst tester'),
 (4,2,'2024-03-31T01:00:00.003Z',':sender!me@localhost PRIVMSG @#Chat :' || char(1) || 'ACTION waves' || char(1)),
 (5,2,'2024-03-31T01:00:00.004Z',':sender!me@localhost TOPIC #Chat :@#Chat: hi');`), backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	want := []string{"@#Chat: hi there", "hi there", "@+#Chat: psst tester", "@#Chat: waves", "@#Chat: hi"}
	write := func(base string, source history.ArchiveSource, options history.ImportOptions) (string, *history.ImportPlan) {
		t.Helper()
		plan, err := history.PreviewImport(ctx, base, src.Archive, source, options)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "copy.db")
		id, err := plan.Write(ctx, history.CopyOptions{Target: target})
		if err != nil {
			t.Fatal(err)
		}
		plan.Network = id
		return target, plan
	}
	read := func(path string) (messages []domain.Message) {
		t.Helper()
		store, err := history.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close(ctx)
		messages, _, err = store.Reader().Since(ctx, 0, 20)
		if err != nil {
			t.Fatal(err)
		}
		return messages
	}
	texts := func(messages []domain.Message) (texts []string) {
		for _, message := range messages {
			texts = append(texts, message.Text)
		}
		return texts
	}

	path, _ := write("", src, history.ImportOptions{})
	messages := read(path)
	if got := texts(messages); !slices.Equal(got, want) {
		t.Fatalf("the archive reads %q, want %q", got, want)
	}
	if !slices.Equal(messages[0].Style, []domain.Span{{Text: "@#Chat: "}, {Text: "hi", Bold: true}, {Text: " there"}}) || messages[0].Highlight || !messages[2].Highlight {
		t.Errorf("the messages to the ops arrived as %+v", messages)
	}

	live := rewritten{src, func(line *history.ArchiveLine) { line.ID += 10 }}
	path, plan := write("", live, history.ImportOptions{})
	matched, again := write(path, src, history.ImportOptions{Into: plan.Network, Overlap: "match"})
	if again.Report.Total != (history.ImportCounts{Existing: 5}) || !slices.Equal(texts(read(matched)), want) {
		t.Errorf("the saved copies matched as %+v", again.Report.Total)
	}

	older := rewritten{src, func(line *history.ArchiveLine) {
		if label := line.Origin.Aside; label != "" {
			line.Text, line.Origin.Aside = line.Text[len(label+": "):], ""
			if len(line.Style) > 0 {
				line.Style = line.Style[1:]
			}
		}
	}}
	path, plan = write("", older, history.ImportOptions{})
	recognized, err := history.PreviewImport(ctx, path, src.Archive, src, history.ImportOptions{Into: plan.Network})
	if err != nil || recognized.Report.Total != (history.ImportCounts{Processed: 5}) {
		t.Errorf("an archive that an older version imported counts as %+v: %v", recognized, err)
	}
}
