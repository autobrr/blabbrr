package history

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestQuietServerReclaimsOldSearchEntries(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		const old = 8192
		if _, err := r.store.prepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, old)...)
		r.say(t, line(r.lounge, 0, "ivy", "keep this CometMarker while reclaiming the index"))
		sealForTest(t, r, r.help, old)
		before := indexSpace(t, r)
		var ready atomic.Bool
		var worker sync.WaitGroup
		worker.Go(func() {
			if err := r.store.MaintainWhileIdle(ctx, &CompactOptions{Days: 7, Recent: 2048, All: true}, ready.Load, func(err error) { t.Error(err) }); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		select {
		case <-time.After(2 * time.Minute):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		synctest.Wait()
		if indexSpace(t, r) != before {
			t.Fatal("reclaimed space without a quiet window")
		}
		ready.Store(true)
		select {
		case <-time.After(2 * time.Minute):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		synctest.Wait()
		cancel()
		worker.Wait()
		after := indexSpace(t, r)
		if after > before/4 {
			t.Fatalf("search entries kept %d of %d bytes for one live line", after, before)
		}
		if err := verifyIndexes(t.Context(), r.store.writer); err != nil {
			t.Fatal(err)
		}
		r.say(t, line(r.lounge, 0, "ivy", "second CometMarker"))
		if got := ids(archiveHits(t, r, SearchRequest{Text: "CometMarker", Limit: 1})); len(got) != 2 || got[0] != old+2 || got[1] != old+1 {
			t.Fatal(got)
		}
		if got := archiveHits(t, r, SearchRequest{Text: "RareComet", Limit: 20}); len(got) != (old+40)/41 {
			t.Fatalf("lost archived hits: %d", len(got))
		}
	})
}

func TestSearchCleanupCanRetryWithoutCompressionAndStillFindProtectedMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		const old = 4096
		if _, err := r.store.writer.ExecContext(ctx, "UPDATE search_ranges SET last_id=?", old+1); err != nil {
			t.Fatal(err)
		}
		lines := archiveFixture(t, r.lounge, 0, old+2)
		lines[8].Highlight = true
		lines[8].Text = "Protected Moonbeam"
		lines[old+1].Text = "Recent Moonbeam"
		r.say(t, lines...)
		now := time.Now()
		if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 1}}, 0, now); err != nil {
			t.Fatal(err)
		}
		jobs, err := r.reader.Due(ctx, now)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("expected expiry job: %v %v", jobs, err)
		}
		removed := 0
		for {
			batch, ok, err := jobs[0].Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			_, n, err := r.store.PruneStep(ctx, batch, now)
			if err != nil {
				t.Fatal(err)
			}
			removed += n
		}
		if removed != old {
			t.Fatalf("expired %d", removed)
		}
		verify := func() {
			t.Helper()
			if err := verifyIndexes(t.Context(), r.store.writer); err != nil {
				t.Fatal(err)
			}
			if got := ids(archiveHits(t, r, SearchRequest{Text: "Moonbeam", Limit: 1})); len(got) != 2 || got[0] != old+2 || got[1] != 9 {
				t.Fatalf("expected recent and protected hits: %v", got)
			}
		}
		original := indexSpace(t, r)
		if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER reject_cleanup BEFORE UPDATE ON search_ranges BEGIN SELECT raise(ABORT,'cannot commit'); END`); err != nil {
			t.Fatal(err)
		}
		var worker sync.WaitGroup
		var failures atomic.Int32
		worker.Go(func() {
			if err := r.store.MaintainWhileIdle(ctx, nil, func() bool { return true }, func(err error) {
				if !strings.Contains(err.Error(), "cannot commit") {
					t.Error(err)
				}
				failures.Add(1)
			}); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		select {
		case <-time.After(65 * time.Second):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		synctest.Wait()
		if failures.Load() != 1 || original != indexSpace(t, r) {
			t.Fatalf("failed cleanup changed storage: %d attempts, %d before and %d after", failures.Load(), original, indexSpace(t, r))
		}
		verify()
		if _, err := r.store.writer.ExecContext(ctx, "DROP TRIGGER reject_cleanup"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-time.After(65 * time.Second):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		synctest.Wait()
		cancel()
		worker.Wait()
		verify()
		if failures.Load() != 1 || indexSpace(t, r) > original/4 {
			t.Fatalf("reclaim did not recover: %d failures, %d before and %d after", failures.Load(), original, indexSpace(t, r))
		}
	})
}
func TestSearchCleanupRevisitsAFormerlyBusyRange(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx := t.Context()
		const initial = 4096
		const following = 9216
		if _, err := r.store.prepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, initial+following)...)
		indexes := indexMaintenance{store: r.store}
		step := func() {
			t.Helper()
			ok, err := indexes.reclaimSearch(ctx)
			if err != nil || !ok {
				t.Fatalf("no index checked: %v", err)
			}
		}
		sealForTest(t, r, r.help, initial)
		before := indexSpace(t, r)
		step()
		if got := indexSpace(t, r); got != before {
			t.Fatalf("rewrote a busy index: %d != %d", got, before)
		}
		sealForTest(t, r, r.help, initial+7168)
		step()
		if got := indexSpace(t, r); got >= before/2 {
			t.Fatalf("retained %d of %d after aging out most rows", got, before)
		}
		if err := verifyIndexes(ctx, r.store.writer); err != nil {
			t.Fatal(err)
		}
		if got := archiveHits(t, r, SearchRequest{Text: "RareComet", Limit: 50}); len(got) != (initial+following+40)/41 {
			t.Fatalf("lost search results: %d", len(got))
		}
	})
}

func indexSpace(t *testing.T, r rooms) int64 {
	t.Helper()
	var pages int64
	if err := r.store.reader.QueryRowContext(t.Context(), "SELECT pgsize FROM dbstat WHERE aggregate=TRUE AND name='messages_fts_data'").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	return pages
}

func TestOneBlockedIndexCannotDelayOtherSearchMaintenance(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		exec := func(query string) {
			t.Helper()
			if _, err := r.store.writer.ExecContext(ctx, query); err != nil {
				t.Fatal(err)
			}
		}
		exec("UPDATE search_ranges SET last_id=2")
		r.say(t, archiveFixture(t, r.help, 0, 4)...)
		exec(`UPDATE search_ranges SET discarded=4096;
  INSERT INTO history_group_queue(stripe) VALUES(0),(1);
  CREATE TRIGGER hold_live BEFORE UPDATE ON search_ranges WHEN OLD.first_id=1
  BEGIN SELECT raise(ABORT,'busy live index'); END;
  CREATE TRIGGER hold_compressed BEFORE DELETE ON history_group_queue WHEN OLD.stripe=0
  BEGIN SELECT raise(ABORT,'busy compressed index'); END;`)
		var worker sync.WaitGroup
		var live, compressed atomic.Bool
		worker.Go(func() {
			if err := r.store.MaintainWhileIdle(ctx, nil, func() bool { return true }, func(err error) {
				switch {
				case strings.Contains(err.Error(), "busy live index"):
					live.Store(true)
				case strings.Contains(err.Error(), "busy compressed index"):
					compressed.Store(true)
				default:
					t.Error(err)
				}
			}); err != nil {
				t.Error(err)
			}
		})
		defer func() { cancel(); worker.Wait() }()
		advance := func(remaining int) {
			t.Helper()
			synctest.Wait()
			select {
			case <-time.After(7 * time.Minute):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			synctest.Wait()
			var ranges, groups int
			if err := r.store.reader.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM search_ranges WHERE discarded>=4096),
     (SELECT count(*) FROM history_group_queue)`).Scan(&ranges, &groups); err != nil {
				t.Fatal(err)
			}
			if ranges != remaining || groups != remaining {
				t.Fatalf("want %d left in each queue, have %d live and %d compressed", remaining, ranges, groups)
			}
			if err := verifyIndexes(ctx, r.store.writer); err != nil {
				t.Fatal(err)
			}
		}
		advance(1)
		if !live.Load() || !compressed.Load() {
			t.Fatal("did not attempt both blocked indexes")
		}
		exec("DROP TRIGGER hold_live; DROP TRIGGER hold_compressed")
		advance(0)
	})
}
