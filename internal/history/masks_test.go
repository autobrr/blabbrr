package history

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestCompressedSearchRetainsMatchesWhenGroupMasksChange(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	const n = 8192
	drafts := archiveFixture(t, r.help, 0, n)
	drafts[0].Text = "Amber_heron aabbcc7717fe9fbb"
	drafts[n-8].Text = "Écho HERON Ώ βæ水"
	r.say(t, drafts...)
	terms := []string{"aabbcc7717fe9fbb", "HERON", "Amber_heron", "Écho", `"HERON"`, "from:ivy RareComet", "missingwinterchime", "007", "βæ水", "Ωß"}
	expect := make(map[string][]domain.Message)
	for _, q := range terms {
		expect[q] = archiveHits(t, r, SearchRequest{Text: q, Limit: 31})
	}
	sealForTest(t, r, r.help, n)
	if err := indexGroups(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		for _, q := range terms {
			for _, scope := range []domain.BufferID{0, r.help} {
				if got := archiveHits(t, r, SearchRequest{Text: q, Scope: scope, Limit: 31}); !reflect.DeepEqual(got, expect[q]) {
					t.Fatalf("scope %d, query %q: found %v, want %v", scope, q, ids(got), ids(expect[q]))
				}
			}
		}
	}
	count := func(want bool) {
		t.Helper()
		var present bool
		if err := r.store.writer.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history_block_masks)").Scan(&present); err != nil || present != want {
			t.Fatalf("expected masks %t, found %t: %v", want, present, err)
		}
	}
	count(true)
	check()
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE history_block_masks SET bits=x'00'",
		"DELETE FROM history_block_masks",
		"UPDATE history_block_filters SET catalog=x'00'",
		"UPDATE history_block_filters SET summary=x'00'",
	} {
		if _, err := r.store.writer.ExecContext(ctx, sql); err != nil {
			t.Fatal(err)
		}
		check()
		if err := verifyIndexes(ctx, r.store.writer); !errors.Is(err, errBlock) {
			t.Fatalf("missed damaged search masks after %s: %v", sql, err)
		}
		if err := indexGroups(ctx, r.store.writer); err != nil {
			t.Fatal(err)
		}
	}
	added := archiveFixture(t, r.lounge, n, 256)
	added[55].Text = "aabbcc7717fe9fbb"
	r.say(t, added...)
	sealForTest(t, r, r.lounge, n+256)
	count(false)
	got := ids(archiveHits(t, r, SearchRequest{Text: "aabbcc7717fe9fbb", Limit: 1}))
	if !slices.Equal(got, []domain.MessageID{n + 56, 1}) {
		t.Fatalf("searched with stale masks %v", got)
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestGroupFiltersSeparateAdjacentTriples(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	drafts := archiveFixture(t, r.help, 0, 320)
	drafts[0].Text = "Example x264 266 ÉX_abc"
	r.say(t, drafts...)
	sealForTest(t, r, r.help, 320)
	summary, _, _, err := groupFilter(ctx, r.store.writer, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if groupMayMatch(summary, []string{"x266"}) {
		t.Fatal("overlapping triples forced a search of the whole group")
	}
	for _, q := range []string{"x264", "266", "éx_abc", "264 266", "é", "a"} {
		if !groupMayMatch(summary, []string{q}) {
			t.Errorf("dropped %q", q)
		}
	}
}
