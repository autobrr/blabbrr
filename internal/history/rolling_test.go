package history

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestContinuousCompressionLeavesRecentMessagesAndFollowsChannelType(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.lounge, 0, 320)...)
	r.say(t, archiveFixture(t, r.help, 0, 320)...)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=? WHERE id!=1", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetChannelType(ctx, r.lounge, "chat"); err != nil {
		t.Fatal(err)
	}
	options := CompactOptions{Days: 7, Recent: 64, AnnounceSource: func(string, string) string { return "example" }}
	if err := r.store.PrepareCompression(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.CompressionJobs(ctx, options, time.Now())
	if err != nil || len(jobs) != 1 || jobs[0].Buffer != r.help {
		t.Fatalf("jobs %+v, %v", jobs, err)
	}
	job := jobs[0]
	if err := r.store.SetChannelType(ctx, r.help, "chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Seal(ctx, job); !errors.Is(err, ErrSealChanged) {
		t.Fatalf("stale job committed: %v", err)
	}
	if err := r.store.SetChannelType(ctx, r.help, "announce"); err != nil {
		t.Fatal(err)
	}
	jobs, err = r.reader.CompressionJobs(ctx, options, time.Now())
	if err != nil || len(jobs) != 1 {
		t.Fatalf("missing manual announce channel %v, %v", jobs, err)
	}
	got, err := r.store.Seal(ctx, jobs[0])
	if err != nil || got.Records != 256 || got.Next != 576 {
		t.Fatalf("compressed %+v: %v", got, err)
	}
	if result, err := r.store.Seal(ctx, jobs[0]); err != nil || result.Next != 0 {
		t.Fatalf("moved recent messages: %+v, %v", result, err)
	}
	if err := r.store.SetChannelType(ctx, r.lounge, "announce"); err != nil {
		t.Fatal(err)
	}
	totals, err := r.reader.CompressionJobs(ctx, options, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range totals {
		if result, err := r.store.Seal(ctx, item); err != nil || result.Next != 0 {
			t.Fatalf("compressed across age boundary: %+v %v", result, err)
		}
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	if got := archiveHits(t, r, SearchRequest{Text: "Example.Scene", Limit: 100}); len(got) != 640 {
		t.Fatalf("lost %d search results", 640-len(got))
	}
}

func TestWaitForALargerGroupWhenAQuietRoomAges(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	options := CompactOptions{Days: 7, Recent: 1, All: true}
	if err := r.store.PrepareCompression(ctx); err != nil {
		t.Fatal(err)
	}
	add := func(start, n int) {
		t.Helper()
		r.say(t, archiveFixture(t, r.lounge, start, n)...)
		if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	advance := func() domain.MessageID {
		t.Helper()
		jobs, err := r.reader.CompressionJobs(ctx, options, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, job := range jobs {
			result, err := r.store.Seal(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if result.Next != 0 {
				return result.Next
			}
		}
		return 0
	}
	add(0, 8)
	if id := advance(); id != 0 {
		t.Fatalf("advanced through an unfinished group to %d", id)
	}
	add(8, 249)
	if id := advance(); id != 256 {
		t.Fatalf("did not revisit the first eight lines: %d", id)
	}
}

func TestContinuousCompressionCanStopWhileWaiting(t *testing.T) {
	r := openRooms(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.store.MaintainWhileIdle(ctx, &CompactOptions{Days: 7, Recent: 2, All: true}, func() bool { return false }, func(err error) { t.Error(err) }); err != nil {
		t.Fatal(err)
	}
}

func testCompressionWithClock(t *testing.T, run func(*testing.T)) {
	t.Helper()
	if _, err := encodeBlock([]blockLine{{id: 1, text: "initialize the shared codec before advancing the clock"}}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, run)
}

func TestContinuousCompressionDefersToLiveTrafficAndRechecksSettings(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if err := r.store.PrepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, 512)...)
		if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
			t.Fatal(err)
		}
		options := CompactOptions{Days: 7, Recent: 0, AnnounceSource: func(string, string) string { return "match" }}
		var idle atomic.Bool
		var worker sync.WaitGroup
		worker.Go(func() {
			if err := r.store.MaintainWhileIdle(ctx, &options, idle.Load, func(err error) { t.Error(err) }); err != nil {
				t.Error(err)
			}
		})
		tick := func(after time.Duration, want int) {
			t.Helper()
			select {
			case <-time.After(after):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			synctest.Wait()
			var count int
			if err := r.store.reader.QueryRowContext(ctx, "SELECT count(*) FROM message_log WHERE block_id IS NOT NULL").Scan(&count); err != nil || count != want {
				t.Fatalf("expected %d, got %d: %v", want, count, err)
			}
		}
		synctest.Wait()
		tick(2*time.Minute, 0)
		idle.Store(true)
		tick(time.Second, 256)
		if err := r.store.SetChannelType(ctx, r.help, "chat"); err != nil {
			t.Fatal(err)
		}
		tick(3*time.Minute, 256)
		if err := r.store.SetChannelType(ctx, r.help, "announce"); err != nil {
			t.Fatal(err)
		}
		tick(2*time.Minute, 512)
		cancel()
		worker.Wait()
		if got := archiveHits(t, r, SearchRequest{Text: "Example.Scene", Limit: 50}); len(got) != 512 {
			t.Fatalf("search lost available records: %d", len(got))
		}
	})
}

func TestContinuousCompressionWaitsForAPauseBetweenBursts(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if err := r.store.PrepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, 320)...)
		if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
			t.Fatal(err)
		}
		var worker sync.WaitGroup
		worker.Go(func() {
			if err := r.store.MaintainWhileIdle(ctx, &CompactOptions{Days: 7, Recent: 1, All: true}, func() bool { return true }, func(err error) { t.Error(err) }); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		count := func(want int) {
			t.Helper()
			synctest.Wait()
			var count int
			if err := r.store.reader.QueryRowContext(ctx, "SELECT count(*) FROM message_log WHERE block_id IS NOT NULL").Scan(&count); err != nil || count != want {
				t.Fatalf("expected %d, got %d: %v", want, count, err)
			}
		}
		<-time.After(59 * time.Second)
		for range 4 {
			r.say(t, line(r.lounge, 0, "water", "still online"))
			<-time.After(time.Second)
			count(0)
		}
		<-time.After(4 * time.Second)
		count(256)
		cancel()
		worker.Wait()
	})
}

func TestPreparingCompressionPublishesAllIndexesTogether(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, "CREATE TABLE messages_hot (unrelated TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := r.store.PrepareCompression(ctx); err == nil {
		t.Fatal("did not detect a name collision")
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := r.store.reader.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='index' AND name IN ('messages_hot','messages_hot_rooms','messages_archived')`).Scan(&got); err != nil || got != want {
			t.Fatalf("found %d compression indexes, want %d: %v", got, want, err)
		}
	}
	count(0)
	if _, err := r.store.writer.ExecContext(ctx, "DROP TABLE messages_hot"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.store.PrepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		count(3)
	}
}

func TestAutomaticCompressionRequiresPreparationBeforeAHeavyIndexBuild(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<=?1)
 INSERT INTO message_log(buffer_id,ts,kind,nick,nick_folded,text,flags)
 SELECT ?2,i,'part','p','p','',0 FROM n`, messagesPerIndex, r.help); err != nil {
		t.Fatal(err)
	}
	if err := r.store.PrepareCompression(ctx); err == nil || !strings.Contains(err.Error(), "storage compact") {
		t.Fatalf("large history preparation %v", err)
	}
	appended := r.say(t, line(r.help, 1, "p", "still working"))
	if len(appended) != 1 || appended[0].ID != messagesPerIndex+2 {
		t.Fatal("unable to append with deferred compression")
	}
}

func TestCompressionProgressDuringSteadyTraffic(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx := t.Context()
		if err := r.store.PrepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, 1280)...)
		if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
			t.Fatal(err)
		}
		r.startMaintenance(t, &CompactOptions{Days: 7, Recent: 256, All: true})
		archived := func() int {
			t.Helper()
			synctest.Wait()
			var total int
			if err := r.store.reader.QueryRowContext(ctx, "SELECT count(*) FROM message_log WHERE block_id IS NOT NULL").Scan(&total); err != nil {
				t.Fatal(err)
			}
			return total
		}
		pair := []Draft{line(r.lounge, 0, "water", "still online"), line(r.lounge, 0, "sun", "yes")}
		<-time.After(57 * time.Second)
		for range 350 {
			r.say(t, pair...)
			<-time.After(200 * time.Millisecond)
		}
		if n := archived(); n != 0 {
			t.Fatalf("compressed %d messages during a burst", n)
		}
		for range 80 {
			r.say(t, pair...)
			<-time.After(500 * time.Millisecond)
			r.say(t, pair[0])
			r.say(t, pair[1])
			<-time.After(500 * time.Millisecond)
		}
		if n := archived(); n == 0 || n > 3*maxBlockRows {
			t.Fatalf("expected one to three blocks during light traffic, compressed %d messages", n)
		}
		<-time.After(70 * time.Second)
		if n := archived(); n != 1024 {
			t.Fatalf("after the pause, compressed %d of 1024 eligible messages", n)
		}
	})
}

func TestSearchCleanupProgressDuringSteadyTraffic(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		r := openRooms(t)
		ctx := t.Context()
		if err := r.store.PrepareCompression(ctx); err != nil {
			t.Fatal(err)
		}
		r.say(t, archiveFixture(t, r.help, 0, 4096)...)
		sealForTest(t, r, r.help, 4096)
		r.startMaintenance(t, nil)
		for range 300 {
			r.say(t, line(r.lounge, 0, "water", "still online"))
			<-time.After(time.Second)
		}
		synctest.Wait()
		var discarded, queued, groups int
		if err := r.store.reader.QueryRowContext(ctx, `SELECT
   (SELECT sum(discarded) FROM search_ranges),
   (SELECT count(*) FROM history_group_queue),
   (SELECT count(*) FROM history_block_filters)`).Scan(&discarded, &queued, &groups); err != nil {
			t.Fatal(err)
		}
		if discarded != 0 || queued != 0 || groups != 1 {
			t.Fatalf("discarded entries %d, jobs %d, published groups %d", discarded, queued, groups)
		}
		if got := archiveHits(t, r, SearchRequest{Text: "id=4095", Limit: 3}); len(got) != 1 {
			t.Fatalf("found %d copies of the archived message", len(got))
		}
	})
}

func (r rooms) startMaintenance(t *testing.T, options *CompactOptions) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var worker sync.WaitGroup
	worker.Go(func() {
		if err := r.store.MaintainWhileIdle(ctx, options, func() bool { return true }, func(err error) { t.Error(err) }); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() { cancel(); worker.Wait() })
	synctest.Wait()
}
