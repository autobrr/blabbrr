package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type importFixture []ArchiveLine

func (f importFixture) ReadRoom(ctx context.Context, _ ArchiveRoom, accept func(ArchiveLine) error) error {
	for _, line := range f {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := accept(line); err != nil {
			return err
		}
	}
	return nil
}

func testArchive() Archive {
	return Archive{Format: "test", Owner: 42, Network: 98, Name: "Example", Nick: "one", Rooms: []ArchiveRoom{{ID: 6, Kind: domain.BufferChannel, Name: "#help", Muted: true}}}
}

func archiveRows(n int) importFixture {
	f := make(importFixture, n)
	for i := range f {
		f[i] = ArchiveLine{ID: 1<<54 + int64(i*2), Draft: Draft{Time: 1700000000000 + domain.UnixMilli(i), Kind: domain.KindMessage, Nick: "someone", Text: fmt.Sprintf("text in history %06d", i)}}
	}
	return f
}

func previewArchive(t *testing.T, base string, a Archive, f importFixture, o ImportOptions) *ImportPlan {
	t.Helper()
	plan, err := PreviewImport(t.Context(), base, a, f, o)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func writeArchive(t *testing.T, p *ImportPlan) (string, domain.NetworkID) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.db")
	n, err := p.Write(t.Context(), CopyOptions{Target: path})
	if err != nil {
		t.Fatal(err)
	}
	return path, n
}

func archiveView(t *testing.T, path string, count int) ([]domain.Message, domain.MessageID) {
	t.Helper()
	ctx := t.Context()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	var buffer domain.BufferID
	var read domain.MessageID
	var disabled int
	if err := s.reader.QueryRowContext(ctx, `SELECT b.id,b.read_upto,json_extract(n.config,'$.config.disabled')
 FROM buffers b JOIN networks n ON n.id=b.network_id WHERE b.name='#help'`).Scan(&buffer, &read, &disabled); err != nil {
		t.Fatal(err)
	}
	if disabled != 1 {
		t.Fatal("archive would connect")
	}
	page, err := s.Reader().Page(ctx, buffer, Latest(), count+1)
	if err != nil || len(page.Messages) != count {
		t.Fatalf("history after reopen: got %d, want %d (%v)", len(page.Messages), count, err)
	}
	return page.Messages, read
}

func TestImportEventPositions(t *testing.T) {
	f := archiveRows(6)
	f[0].Kind = domain.KindJoin
	f[2].Kind = domain.KindMode
	f[2].Time = f[1].Time
	f[4].Kind = domain.KindQuit
	f[5].Kind = domain.KindPart
	a := testArchive()
	a.Rooms[0].ReadThrough = &f[3].ID
	o := ImportOptions{Skip: domain.AllEvents}
	p := previewArchive(t, "", a, f, o)
	if p.Report.Total != (ImportCounts{Added: 2, Skipped: 4}) {
		t.Fatalf("unexpected totals: %+v", p.Report)
	}
	base, n := writeArchive(t, p)
	before, read := archiveView(t, base, 2)
	if read != before[1].ID || before[1].ID != 4 {
		t.Fatalf("wrong initial read: %d %#v", read, before)
	}
	o = ImportOptions{Into: n, Skip: domain.EventBit(domain.KindPart)}
	p = previewArchive(t, base, a, f, o)
	if p.Report.Total != (ImportCounts{Added: 3, Skipped: 1, Processed: 2}) || p.Report.Renumbered != 0 {
		t.Fatalf("wrong report: %+v", p.Report)
	}
	second, n := writeArchive(t, p)
	after, mark := archiveView(t, second, 5)
	if after[1].ID != before[0].ID || after[3].ID != before[1].ID || read != mark {
		t.Fatal("changed IDs or read position")
	}
	p = previewArchive(t, second, a, f, ImportOptions{Into: n})
	third, _ := writeArchive(t, p)
	all, mark := archiveView(t, third, 6)
	for i, m := range all {
		if m.Kind != f[i].Kind || m.Text != f[i].Text || int(m.ID) != i+1 {
			t.Fatalf("position %d: %+v", i, m)
		}
	}
	if mark != read {
		t.Fatal("read moved")
	}
	p = previewArchive(t, third, a, f, ImportOptions{Into: n})
	if p.Report.Total != (ImportCounts{Processed: 6}) {
		t.Fatalf("duplicates: %+v", p.Report)
	}
}

func TestRepeatPreviewDoesNotPromiseRemovedEventsStillExist(t *testing.T) {
	ctx := t.Context()
	a, source := testArchive(), archiveRows(2)
	source[0].Kind = domain.KindJoin
	base, n := writeArchive(t, previewArchive(t, "", a, source, ImportOptions{}))
	if err := withExclusiveStore(ctx, base, func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, "DELETE FROM message_log WHERE id=1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	plan := previewArchive(t, base, a, source, ImportOptions{Into: n})
	if plan.Report.Total != (ImportCounts{Processed: 2}) || plan.Report.ByKind[domain.KindJoin].Processed != 1 {
		t.Fatalf("previously processed lines are neither checked matches nor new rows: %+v", plan.Report)
	}
	second, _ := writeArchive(t, plan)
	remaining, _ := archiveView(t, second, 1)
	if remaining[0].Text != source[1].Text {
		t.Fatal("an import brought back a removed event")
	}
}

func TestImportInterruptedCopy(t *testing.T) {
	ctx := t.Context()
	f := archiveRows(5800)
	f[0].Reply.MsgID = "after-checkpoint"
	f[1].Reply.MsgID = "ambiguous"
	f[2].MsgID, f[2].Reply.MsgID = "same", "same"
	f[2048].MsgID = "after-checkpoint"
	f[2049].MsgID, f[2050].MsgID = "ambiguous", "ambiguous"
	a := testArchive()
	o := ImportOptions{Compress: true}
	p := previewArchive(t, "", a, f, o)
	path := filepath.Join(t.TempDir(), "partial.db")
	var checks int
	full := errors.New("no space for the next chunk")
	var committed int
	_, err := p.Write(ctx, CopyOptions{Target: path, CheckSpace: func(bytes int64) error {
		checks++
		if bytes < 32<<20 {
			t.Fatal("missing reserve")
		}
		if checks == 3 {
			return full
		}
		return nil
	}})
	if !errors.Is(err, full) {
		t.Fatalf("expected interruption, got %v", err)
	}
	err = withExclusiveStore(ctx, path, func(db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT committed FROM import_state").Scan(&committed)
	})
	if err != nil || committed != 2048 {
		t.Fatalf("checkpoint %d, %v", committed, err)
	}
	resume := CopyOptions{Target: path, Resume: true}
	if _, err := previewArchive(t, "", a, f, ImportOptions{}).Write(ctx, resume); err == nil {
		t.Fatal("resumed with changed options")
	}
	altered := slices.Clone(f)
	altered[0].ID--
	if _, err := previewArchive(t, "", a, altered, o).Write(ctx, resume); err == nil {
		t.Fatal("resumed with different source")
	}
	if _, err := previewArchive(t, "", a, f, o).Write(ctx, resume); err != nil {
		t.Fatal(err)
	}
	if err := Verify(ctx, path); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	var count, compressed, live int
	if err := s.reader.QueryRowContext(ctx, "SELECT count(*),count(block_id),count(received) FROM message_log").Scan(&count, &compressed, &live); err != nil {
		t.Fatal(err)
	}
	if count != len(f) || compressed < 3600 || compressed > len(f)-2048 || live != 0 {
		t.Fatalf("copy has %d/%d/%d", count, compressed, live)
	}
	first, err := s.Reader().Message(ctx, 1)
	if err != nil || first.Reply == nil || first.Reply.To != 2049 || first.Reply.Certainty != domain.ReplyTagged || first.Reply.Snippet != f[2048].Text {
		t.Fatalf("reply across checkpoints: %+v %v", first.Reply, err)
	}
	for _, id := range []domain.MessageID{2, 3} {
		if row, err := s.Reader().Message(ctx, id); err != nil || row.Reply != nil {
			t.Fatalf("resolved an ambiguous or self-referential tag on %d: %v", id, err)
		}
	}
	result, err := s.Reader().Search(ctx, SearchRequest{Text: "history 002048", Limit: 10})
	if err != nil || len(result.Hits) != 1 || result.Hits[0].Text != f[2048].Text {
		t.Fatalf("search after resume: %+v %v", result, err)
	}
}

func TestImportTaggedRepliesRequireUniqueTargets(t *testing.T) {
	a, rows := testArchive(), archiveRows(260)
	saved, added := rows[:256], rows[256:]
	saved[0].MsgID, saved[1].Reply.MsgID = "shared", "shared"
	saved[2].MsgID = "unique"
	base, n := writeArchive(t, previewArchive(t, "", a, saved, ImportOptions{Compress: true}))

	added[0].Reply.MsgID = "shared"
	added[1].MsgID = "shared"
	added[2].Reply.MsgID = "shared"
	added[3].Reply.MsgID = "unique"
	path, _ := writeArchive(t, previewArchive(t, base, a, added, ImportOptions{Into: n}))
	messages, _ := archiveView(t, path, len(rows))
	tail := messages[len(saved):]
	for _, i := range []int{0, 2} {
		if reply := tail[i].Reply; reply != nil {
			t.Errorf("ambiguous reply at %d linked to %d", tail[i].ID, reply.To)
		}
	}
	if messages[1].Reply == nil || messages[1].Reply.To != messages[0].ID || tail[3].Reply == nil || tail[3].Reply.To != messages[2].ID {
		t.Fatal("lost an existing link or a unique reply to saved history")
	}
}

func TestImportDisjointHistory(t *testing.T) {
	a, saved := testArchive(), archiveRows(2)
	saved[0].MsgID = "saved"
	saved[1].Reply.MsgID = "saved"
	a.Rooms[0].ReadThrough = &saved[0].ID
	base, n := writeArchive(t, previewArchive(t, "", a, saved, ImportOptions{}))
	archive := archiveRows(2)
	archive[0].Time -= 100
	archive[1].Time += 100
	for _, rows := range []importFixture{archive[:1], archive} {
		p := previewArchive(t, base, a, rows, ImportOptions{Into: n})
		if p.Report.Overlap != 0 || p.Report.Renumbered != 2 || p.Check() != nil {
			t.Errorf("disjoint import of %d rows: %+v", len(rows), p.Report)
			continue
		}
		path, _ := writeArchive(t, p)
		messages, read := archiveView(t, path, len(rows)+len(saved))
		if !slices.IsSortedFunc(messages, func(a, b domain.Message) int { return cmp.Compare(a.Time, b.Time) }) ||
			read != messages[1].ID || messages[2].Reply == nil || messages[2].Reply.To != messages[1].ID {
			t.Fatalf("lost order, read position or reply in disjoint import of %d rows", len(rows))
		}
	}
}

func TestImportNameOnlyAppliesToNewNetworks(t *testing.T) {
	a, rows := testArchive(), archiveRows(1)
	a.Name = strings.Repeat("x", 242)
	if _, err := PreviewImport(t.Context(), "", a, rows, ImportOptions{}); err == nil {
		t.Fatal("accepted a default archive name longer than 255 bytes")
	}
	base, n := writeArchive(t, previewArchive(t, "", a, rows, ImportOptions{Name: "Short"}))
	for _, opts := range []ImportOptions{{Into: n}, {IntoName: "Short"}} {
		p := previewArchive(t, base, a, rows, opts)
		if p.Name != "Short" || p.Network != n || p.Report.Total.Processed != 1 {
			t.Fatal("did not select the existing network")
		}
	}
}

func TestImportOverlappingHistory(t *testing.T) {
	ctx := t.Context()
	original := archiveRows(80)
	for i := range original {
		original[i].Time += 100
		original[i].Text += " " + strings.Repeat("saved ", 14)
	}
	original[3].MsgID = "saved3"
	original[10].Reply = ReplyTarget{MsgID: "saved3"}
	original[9].Highlight = true
	original[0].Self = true
	original[3].Style = []domain.Span{{Text: original[3].Text, Bold: true}}
	a := testArchive()
	a.Rooms[0].ReadThrough = &original[3].ID
	base, n := writeArchive(t, previewArchive(t, "", a, original, ImportOptions{Compress: true}))
	before, err := Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := before.Bookmark(ctx, 12, true); err != nil {
		t.Fatal(err)
	}
	if err := before.Close(ctx); err != nil {
		t.Fatal(err)
	}
	initial, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	f := archiveRows(4)
	f[1].Draft = original[1].Draft
	f[2].Draft = f[1].Draft
	f[3].Time = original[79].Time + 10
	f[3].Text = "newest import"
	a.Rooms[0].ReadThrough = nil
	p := previewArchive(t, base, a, f, ImportOptions{Into: n, Compress: true})
	if p.Report.Overlap != 2 || p.Report.Matches != 1 || p.Report.Renumbered != 80 || p.Report.Total.Added != 3 || p.Check() == nil {
		t.Fatalf("preview: %+v", p.Report)
	}
	if _, err := p.Write(ctx, CopyOptions{Target: filepath.Join(t.TempDir(), "implicit.db")}); err == nil || !strings.Contains(err.Error(), "--overlap") {
		t.Fatalf("expected a missing overlap policy error, got %v", err)
	}
	keep := previewArchive(t, base, a, f, ImportOptions{Into: n, Overlap: "keep"})
	if keep.Report.Total.Added != 4 {
		t.Fatal("wrong keep count")
	}
	p = previewArchive(t, base, a, f, ImportOptions{Into: n, Compress: true, Overlap: "match"})
	path, _ := writeArchive(t, p)
	data, err := os.ReadFile(base)
	if err != nil || !slices.Equal(initial, data) {
		t.Fatalf("changed original: %v", err)
	}
	messages, read := archiveView(t, path, 83)
	if messages[0].Text != f[0].Text || messages[2].Text != messages[3].Text || messages[82].Text != f[3].Text {
		t.Fatalf("wrong order: %s %s %s %s", messages[0].Text, messages[2].Text, messages[3].Text, messages[82].Text)
	}
	if read != messages[5].ID || !messages[1].Self || !messages[11].Highlight || !messages[13].Bookmarked || len(messages[5].Style) != 1 || messages[12].Reply == nil || messages[12].Reply.To != messages[5].ID {
		t.Fatalf("lost saved state: read=%d self=%v highlight=%v bookmark=%v style=%v reply=%v", read, messages[1].Self, messages[11].Highlight, messages[13].Bookmarked, messages[5].Style, messages[12].Reply)
	}
	again := previewArchive(t, path, a, f, ImportOptions{Into: n})
	if again.Report.Total.Processed != 4 || again.Report.Overlap != 0 {
		t.Fatalf("retry: %+v", again.Report)
	}
}

func TestImportSkippedEventStopsReadMarkerAfterClockReversal(t *testing.T) {
	a, rows := testArchive(), archiveRows(2)
	a.Rooms[0].ReadThrough = new(int64(20))
	rows[0].ID, rows[0].Kind = 30, domain.KindJoin
	rows[1].ID = 10
	base, id := writeArchive(t, previewArchive(t, "", a, rows, ImportOptions{Skip: domain.EventBit(domain.KindJoin)}))
	filled, _ := writeArchive(t, previewArchive(t, base, a, rows, ImportOptions{Into: id}))
	messages, read := archiveView(t, filled, 2)
	if messages[0].Kind != domain.KindJoin || read != 0 {
		t.Fatalf("refilled join at %d must stay unread, read through %d", messages[0].ID, read)
	}
}

func TestImportEventRefill(t *testing.T) {
	a := testArchive()
	f := archiveRows(4)
	for i := range f {
		f[i].Kind = domain.KindJoin
	}
	p := previewArchive(t, "", a, f, ImportOptions{Skip: domain.AllEvents})
	base, id := writeArchive(t, p)
	tail, n := writeArchive(t, previewArchive(t, base, a, f, ImportOptions{Into: id}))
	msgs, mark := archiveView(t, tail, 4)
	if mark != msgs[3].ID || n != id {
		t.Fatal("refilling a previously skipped room lost its read position")
	}

	older := archiveRows(3)
	for i := range older {
		older[i].Time -= 10000
	}
	a.Owner++
	second, n := writeArchive(t, previewArchive(t, base, a, older, ImportOptions{Into: id}))
	a.Owner--
	p = previewArchive(t, second, a, f, ImportOptions{Into: n})
	final, _ := writeArchive(t, p)
	msgs, mark = archiveView(t, final, 7)
	if mark != msgs[6].ID || msgs[2].Time >= msgs[3].Time {
		t.Fatal("filled old positions that would put the messages out of order")
	}
}
func TestImportResumeAfterVerification(t *testing.T) {
	a, f := testArchive(), archiveRows(15)
	path := filepath.Join(t.TempDir(), "stage.db")
	p := previewArchive(t, "", a, f, ImportOptions{Compress: true})
	if _, err := p.Write(t.Context(), CopyOptions{Target: path, CopyFiles: func() error { return context.Canceled }}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected interruption, got %v", err)
	}
	p = previewArchive(t, "", a, f, ImportOptions{Compress: true})
	if _, err := p.Write(t.Context(), CopyOptions{Target: path, Resume: true}); err != nil {
		t.Fatal(err)
	}
	msgs, mark := archiveView(t, path, len(f))
	if mark != msgs[len(f)-1].ID {
		t.Fatal("read cursor was not restored")
	}
}

func TestImportReservedEventsStayOrderedAfterASecondArchive(t *testing.T) {
	a := testArchive()
	lines := archiveRows(2)
	lines[1].Time += 100
	lines[1].Kind = domain.KindPart
	base, id := writeArchive(t, previewArchive(t, "", a, lines, ImportOptions{Skip: domain.AllEvents, Compress: true}))
	extra := archiveRows(1)
	extra[0].Text = "second source"
	extra[0].Time += 50
	a.Owner++
	next, _ := writeArchive(t, previewArchive(t, base, a, extra, ImportOptions{Into: id, Compress: true}))
	a.Owner--
	p := previewArchive(t, next, a, lines, ImportOptions{Into: id, Compress: true})
	if p.Report.Total.Added != 1 || p.Report.Total.Processed != 1 {
		t.Fatal(p.Report)
	}
	restored, _ := writeArchive(t, p)
	messages, read := archiveView(t, restored, 3)
	if messages[1].Text != "second source" || messages[2].Kind != domain.KindPart || messages[2].ID != read {
		t.Fatalf("refill used an obsolete position, times %d, %d, %d, read %d", messages[0].Time, messages[1].Time, messages[2].Time, read)
	}
}
