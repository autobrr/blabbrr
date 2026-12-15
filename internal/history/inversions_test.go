package history

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestImportSavedTimeReversal(t *testing.T) {
	r := openRooms(t)
	later, earlier := line(r.help, 1, "one", "first"), line(r.help, 0, "two", "second")
	saved := []Draft{later}
	for range 257 {
		saved = append(saved, earlier)
	}
	r.say(t, saved...)
	r.say(t, line(r.lounge, 0, "two", "second"))
	base := filepath.Join(t.TempDir(), "base.db")
	if _, err := r.store.writer.ExecContext(t.Context(), "VACUUM INTO ?", base); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	input := archiveRows(258)
	for i := range input {
		input[i].Draft = earlier
	}
	opts := ImportOptions{Into: 1, Overlap: "match", Compress: true}
	p := previewArchive(t, base, testArchive(), input, opts)
	if p.Report.Matches != 257 || p.Report.Total.Added != 1 || p.Report.Renumbered != 258 {
		t.Fatalf("wrong duplicate count %+v", p.Report)
	}
	out, _ := writeArchive(t, p)
	after, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("import changed the SQLite snapshot")
	}
	again := previewArchive(t, out, testArchive(), input, opts)
	if again.Report.Total.Added != 0 || again.Report.Total.Processed != 258 {
		t.Fatalf("duplicate rows on repeat: %+v", again.Report)
	}
	input[0].Draft = later
	if _, err := PreviewImport(t.Context(), base, testArchive(), input, ImportOptions{Into: 1, Overlap: "match"}); err == nil || !strings.Contains(err.Error(), "out of source order") {
		t.Fatalf("accepted unordered source: %v", err)
	}
}

func TestImportDelayedMatchesAcrossBlocks(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	rows := archiveRows(320)
	drafts := make([]Draft, len(rows))
	for i, row := range rows {
		drafts[i] = row.Draft
		drafts[i].Buffer = r.help
		drafts[i].Text += " a line to compress"
	}
	drafts[256], drafts[257] = drafts[4], drafts[4]
	drafts[255].MsgID = "question"
	drafts[258].Reply = ReplyTarget{MsgID: "question"}
	kept := r.say(t, drafts...)
	if _, err := r.store.SetRead(ctx, r.help, domain.ReadChange{UpTo: kept[256].ID}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Bookmark(ctx, kept[257].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(t.TempDir(), "base.db")
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", base); err != nil {
		t.Fatal(err)
	}
	packed := filepath.Join(t.TempDir(), "packed.db")
	totals, err := CompactCopy(ctx, base, packed, func() error { return nil }, CompactOptions{Days: 7, All: true})
	if err != nil || totals.Blocks != 2 || totals.Messages != int64(len(rows)) {
		t.Fatalf("expected two blocks, got %+v: %v", totals, err)
	}
	input := archiveRows(6)
	input[0].Time--
	for i := 1; i <= 4; i++ {
		input[i].Draft = drafts[4]
	}
	input[5].Time = drafts[255].Time
	input[5].Text = "new line"
	a := testArchive()
	o := ImportOptions{Into: 1, Compress: true, Overlap: "match"}
	p := previewArchive(t, packed, a, input, o)
	if p.Report.Matches != 3 || p.Report.Total.Added != 3 || p.Report.Renumbered != int64(len(rows)) {
		t.Fatalf("preview: %+v", p.Report)
	}
	out, _ := writeArchive(t, p)
	s, err := Open(ctx, out)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	got, _, err := s.Reader().Since(ctx, 0, 500)
	if err != nil || len(got) != len(rows)+3 {
		t.Fatalf("merged history: %d %v", len(got), err)
	}
	if got[0].Text != input[0].Text || got[6].Text != drafts[4].Text || got[260].Text != "new line" {
		t.Fatal("new lines misplaced")
	}
	for i, row := range drafts {
		at := i + 1
		if i > 4 {
			at++
		}
		if i > 257 {
			at++
		}
		if got[at].Time != row.Time || got[at].Text != row.Text {
			t.Fatalf("saved line %d moved or changed", i)
		}
	}
	var read domain.MessageID
	if err := s.reader.QueryRowContext(ctx, "SELECT read_upto FROM buffers WHERE id=?", r.help).Scan(&read); err != nil {
		t.Fatal(err)
	}
	if read != got[258].ID || !got[259].Bookmarked || got[261].Reply == nil || got[261].Reply.To != got[257].ID {
		t.Fatalf("read marker %d, bookmark %t, reply %+v", read, got[259].Bookmarked, got[261].Reply)
	}
	again := previewArchive(t, out, a, input, o)
	if again.Report.Total.Processed != 6 || again.Report.Total.Added != 0 {
		t.Fatalf("repeated snapshot %+v", again.Report)
	}
	a.Owner++
	second := previewArchive(t, out, a, input, o)
	if second.Report.Matches != 6 || second.Report.Total.Added != 0 {
		t.Fatalf("new snapshot %+v", second.Report)
	}
	o.Overlap = "keep"
	keep := previewArchive(t, packed, a, input, o)
	if keep.Report.Matches != 3 || keep.Report.Total.Added != 6 {
		t.Fatalf("keep %+v", keep.Report)
	}
}
