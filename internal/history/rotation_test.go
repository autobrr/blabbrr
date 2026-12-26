package history

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestSearchIndexRotatesWithinABurstAndSurvivesExpiry(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE search_ranges SET last_id=2"); err != nil {
		t.Fatal(err)
	}
	var burst []Draft
	for n := range 5 {
		burst = append(burst, line(r.lounge, n, "iris", fmt.Sprintf("a comet %d", n)))
	}
	r.say(t, burst...)
	assertRanges := func(want ...int) {
		t.Helper()
		segments, err := searchRanges(ctx, r.store.writer, 1, newestPossibleID)
		if err != nil || len(segments) != 2 || segments[0].first != 1 || segments[1].first != 3 {
			t.Fatalf("ranges %v %v", segments, err)
		}
		if err := verifyIndexes(ctx, r.store.writer); err != nil {
			t.Fatal(err)
		}
		for i, segment := range segments {
			name := segment.name()
			var n int
			if err := r.store.writer.QueryRowContext(ctx, segment.sql(`SELECT count(*) FROM $index WHERE $index MATCH 'com'`)).Scan(&n); err != nil || n != want[i] {
				t.Fatalf("%s postings %d %v", name, n, err)
			}
		}
	}
	assertRanges(2, 3)
	for _, size := range []int{1, 2, 3, 4, 10} {
		var got []domain.MessageID
		req := SearchRequest{Text: "comet", Limit: size}
		for range 8 {
			page, err := r.reader.Search(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, ids(page.Hits)...)
			if page.Next == 0 {
				break
			}
			req.Before = page.Next
		}
		if !slices.Equal(got, []domain.MessageID{5, 4, 3, 2, 1}) {
			t.Fatalf("size %d: %v", size, got)
		}
	}
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 1}}, 0, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs %v %v", jobs, err)
	}
	batch, found, err := jobs[0].Next(ctx)
	if err != nil || !found {
		t.Fatalf("no batch: %v", err)
	}
	if _, count, err := r.store.PruneStep(ctx, batch, now); err != nil || count != 4 {
		t.Fatalf("removed %d: %v", count, err)
	}
	assertRanges(0, 1)
	if err := r.store.DeleteNetwork(ctx, 1); err != nil {
		t.Fatal(err)
	}
	r.deleteAll(t)
	assertRanges(0, 0)
}

func TestFailedSearchRotationRollsBackTheWholeBurst(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE search_ranges SET last_id=1; CREATE TABLE messages_fts_2(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Append(ctx, line(r.lounge, 1, "iris", "north"), line(r.lounge, 2, "iris", "south")); err == nil {
		t.Fatal("expected rotation to fail")
	}
	if head, err := r.reader.Head(ctx); err != nil || head != 0 {
		t.Fatalf("unexpected head %d %v", head, err)
	}
	var ranges int
	if err := r.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM search_ranges`).Scan(&ranges); err != nil || ranges != 1 {
		t.Fatalf("published %d ranges: %v", ranges, err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "DROP TABLE messages_fts_2"); err != nil {
		t.Fatal(err)
	}
	r.say(t, line(r.lounge, 1, "iris", "north"), line(r.lounge, 2, "iris", "south"))
}
