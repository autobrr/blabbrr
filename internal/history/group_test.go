package history

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestCompressedSearchSkipsGroupsAndRefreshesAfterArchiveChanges(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	const n = 8192
	drafts := archiveFixture(t, r.help, 0, n)
	drafts[0].Text = "FirstEntry mixed Ωζ 五 ÉX_abc DØ%abc İtem_abc İx%zzz Kie%123"
	drafts[1].Text = "ÉXzabc DØzabc Itemxabc İxxzzz Kiex123"
	r.say(t, drafts...)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source.db")
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", source); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "compacted.db")
	if _, err := CompactCopy(ctx, source, copyPath, func() error { return nil }, CompactOptions{Days: 7, All: true}); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.WithoutCancel(ctx))
	copied := rooms{store: s, reader: s.Reader()}
	summaries := func(want int) {
		t.Helper()
		var count int
		if err := s.writer.QueryRowContext(ctx, "SELECT count(*) FROM history_block_filters").Scan(&count); err != nil || count != want {
			t.Fatalf("expected %d grouped filters, got %d: %v", want, count, err)
		}
		var masks, missing bool
		err := s.writer.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM history_block_masks), EXISTS(SELECT 1 FROM history_blocks WHERE summary IS NULL)`).Scan(&masks, &missing)
		if err != nil || masks != (want > 0) || missing {
			t.Fatalf("group masks %t, missing block summaries %t after %d filters: %v", masks, missing, want, err)
		}
	}
	summaries(1)
	for _, term := range []string{"éx_abc", "dø%abc", "item_abc", "ix%zzz", "kie%123", `"item_abc"`} {
		req := SearchRequest{Text: term, Limit: 1}
		for _, store := range []rooms{r, copied} {
			if got := ids(archiveHits(t, store, req)); !reflect.DeepEqual(got, []domain.MessageID{1}) {
				t.Errorf("literal %q matched %v", term, got)
			}
		}
	}

	for _, term := range []string{"Ωζ", "FIRSTENTRY", "πЖ", "mixed 五", "五", "coMet", "from:ivy RareComet", "quasars", `"firstentry"`} {
		req := SearchRequest{Text: term, Limit: 15}
		if got, want := ids(archiveHits(t, copied, req)), ids(archiveHits(t, r, req)); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q %v, want %v", term, got, want)
		}
	}
	var saved []byte
	if err := s.writer.QueryRowContext(ctx, "SELECT summary FROM history_block_filters").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writer.ExecContext(ctx, "UPDATE history_block_filters SET summary=x'00'"); err != nil {
		t.Fatal(err)
	}
	if got := ids(archiveHits(t, copied, SearchRequest{Text: "FirstEntry", Limit: 1})); !reflect.DeepEqual(got, []domain.MessageID{1}) {
		t.Fatalf("damaged summary hid a hit: %v", got)
	}
	if err := verifyIndexes(ctx, s.writer); !errors.Is(err, errBlock) {
		t.Fatalf("verification missed a damaged filter: %v", err)
	}
	if _, err := s.writer.ExecContext(ctx, "UPDATE history_block_filters SET summary=?", saved); err != nil {
		t.Fatal(err)
	}
	more := archiveFixture(t, r.lounge, n, 256)
	more[0].Text = "a new quasars line"
	copied.say(t, more...)
	req := SearchRequest{Text: "quasars", Limit: 1}
	if got := ids(archiveHits(t, copied, req)); !reflect.DeepEqual(got, []domain.MessageID{n + 1}) {
		t.Fatalf("live hit %v", got)
	}
	sealForTest(t, copied, r.lounge, n+256)
	summaries(0)
	if got := ids(archiveHits(t, copied, req)); !reflect.DeepEqual(got, []domain.MessageID{n + 1}) {
		t.Fatalf("new compressed hit %v", got)
	}
	if err := indexGroups(ctx, s.writer); err != nil {
		t.Fatal(err)
	}
	summaries(1)
	now := time.Now()
	if err := s.SetRetention(ctx, RetentionChange{Buffer: r.help, Rule: &Retention{Count: n - 9}}, 0, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Reader().Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%d err=%v", len(jobs), err)
	}
	batch, ok, err := jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("batch=%v err=%v", ok, err)
	}
	if _, removed, err := s.PruneStep(ctx, batch, now); err != nil || removed != 9 {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	summaries(0)
	if got := ids(archiveHits(t, copied, SearchRequest{Text: "FirstEntry", Limit: 1})); len(got) != 0 {
		t.Fatalf("still found expired link %v", got)
	}
	if got := ids(archiveHits(t, copied, req)); !reflect.DeepEqual(got, []domain.MessageID{n + 1}) {
		t.Fatalf("unrelated link lost after expiry %v", got)
	}
	if err := verifyIndexes(ctx, s.writer); err != nil {
		t.Fatal(err)
	}
}
