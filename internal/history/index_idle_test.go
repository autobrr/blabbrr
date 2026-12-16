package history

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestQuietServerRebuildsTheCompressedIndexAfterTheLastBlockChanges(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		const old = 8192
		if _, err := r.store.prepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, old)...)
		sealForTest(t, r, r.help, old)
		var worker sync.WaitGroup
		worker.Go(func() {
			if err := r.store.MaintainWhileIdle(ctx, nil, func() bool { return true }, func(err error) { t.Error(err) }); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		check := func(expected int, needle string) {
			t.Helper()
			var count int
			if err := r.store.reader.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history_block_masks)").Scan(&count); err != nil || count != expected {
				t.Fatalf("expected search directory %d, got %d: %v", expected, count, err)
			}
			if got := archiveHits(t, r, SearchRequest{Text: needle, Limit: 3}); len(got) != 1 {
				t.Fatalf("missing match for %s", needle)
			}
		}
		tick := func() {
			t.Helper()
			select {
			case <-time.After(4 * time.Minute):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			synctest.Wait()
		}
		check(0, "id=8191")
		tick()
		check(1, "id=8191")
		more := archiveFixture(t, r.help, old, 128)
		more[0].Text = "new.group.marker"
		r.say(t, more...)
		sealForTest(t, r, r.help, old+128)
		check(0, "new.group.marker")
		tick()
		check(1, "new.group.marker")
		cancel()
		worker.Wait()
		if err := verifyIndexes(t.Context(), r.store.writer); err != nil {
			t.Fatal(err)
		}
	})
}
func TestChangedBlocksRejectStaleSearchDirectories(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx := t.Context()
		const initial = 8192
		if _, err := r.store.prepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, initial)...)
		sealForTest(t, r, r.help, initial)
		accept := func() bool { return true }
		indexes := indexMaintenance{store: r.store, idle: accept}
		_, err := indexes.refreshGroup(ctx)
		if err != nil || indexes.eligible == 0 {
			t.Fatalf("missing build candidate: %d %v", indexes.eligible, err)
		}
		marker := "AddedBetweenReadingAndPublishing"
		called := false
		indexes.idle = func() bool {
			called = true
			extra := archiveFixture(t, r.help, initial, 100)
			extra[0].Text = marker
			r.say(t, extra...)
			sealForTest(t, r, r.help, initial+100)
			return true
		}
		_, err = indexes.refreshGroup(ctx)
		indexes.idle = accept
		if !called || err != nil {
			t.Fatalf("failed to change during a build: %v %v", called, err)
		}
		verify := func(ready bool) {
			t.Helper()
			var count, pending int
			if err := r.store.reader.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM history_block_filters),(SELECT count(*) FROM history_group_queue)").Scan(&count, &pending); err != nil || ready != (count == 1) || ready != (pending == 0) {
				t.Fatalf("ready=%v rows=%d pending=%d err=%v", ready, count, pending, err)
			}
			if got := archiveHits(t, r, SearchRequest{Text: marker, Limit: 1}); len(got) != 1 {
				t.Fatalf("lost current match: %v", got)
			}
			if err := verifyIndexes(ctx, r.store.writer); err != nil {
				t.Fatal(err)
			}
		}
		verify(false)
		_, err = indexes.refreshGroup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		verify(false)
		if _, err := indexes.refreshGroup(ctx); err != nil {
			t.Fatal(err)
		}
		verify(true)
	})
}

func TestCompressedSearchWorkerYieldsBeforeDecodingMoreMessages(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx := t.Context()
		const initial = 512
		r.say(t, archiveFixture(t, r.help, 0, initial)...)
		sealForTest(t, r, r.help, initial)
		var id int64
		var data []byte
		if err := r.store.reader.QueryRowContext(ctx, "SELECT id,data FROM history_blocks ORDER BY id DESC LIMIT 1").Scan(&id, &data); err != nil {
			t.Fatal(err)
		}
		replace := func(payload []byte) {
			t.Helper()
			if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_blocks SET data=? WHERE id=?", payload, id); err != nil {
				t.Fatal(err)
			}
		}
		replace([]byte("unreadable"))
		index := indexMaintenance{store: r.store, idle: func() bool { return true }}
		step := func() error {
			t.Helper()
			_, err := index.refreshGroup(ctx)
			return err
		}
		if err := step(); err != nil {
			t.Fatal(err)
		}
		r.store.waitingPages.Store(4097)
		if err := step(); err != nil {
			t.Fatalf("read a block while a checkpoint was waiting: %v", err)
		}
		r.store.waitingPages.Store(0)
		if err := step(); !errors.Is(err, errBlock) {
			t.Fatalf("expected the deferred block to be checked, got %v", err)
		}
		replace(data)
		for range 2 {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		var pending int
		if err := r.store.reader.QueryRowContext(ctx, "SELECT count(*) FROM history_group_queue").Scan(&pending); err != nil || pending != 0 {
			t.Fatalf("pending=%d err=%v", pending, err)
		}
		if err := verifyIndexes(ctx, r.store.writer); err != nil {
			t.Fatal(err)
		}
	})
}
