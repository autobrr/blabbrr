package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestCheckpointDoesNotBlockBehindAReaderOrLoseTheTail(t *testing.T) {
	r := openRooms(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := r.store.Checkpoint(ctx, func(err error) { t.Error(err) }); err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	defer func() {
		stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("checkpoint worker did not stop")
		}
	}()
	original := r.say(t, line(r.lounge, 0, "ivy", "first entry"))[0]
	snapshot, err := r.reader.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(snapshot)
	first, err := appendHead(ctx, snapshot)
	if err != nil || first != original.ID {
		t.Fatalf("snapshot: %d %v", first, err)
	}
	var lines []Draft
	for n := range 320 {
		lines = append(lines, line(r.lounge, n, "elm", fmt.Sprintf("later entry %d", n)))
	}
	later := r.say(t, lines...)
	waitForPages := func(pending bool) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			stats, err := r.reader.Storage(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if (stats.PendingWALPages > 0) == pending {
				return
			}
			select {
			case <-timer.C:
				t.Fatalf("waiting for pinned pages to become %v, got %d", pending, stats.PendingWALPages)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-tick.C:
			}
		}
	}
	waitForPages(true)
	if head, err := appendHead(ctx, snapshot); err != nil || head != original.ID {
		t.Fatalf("reader changed: %d %v", head, err)
	}
	if err := snapshot.Commit(); err != nil {
		t.Fatal(err)
	}
	waitForPages(false)
	page, err := r.reader.Page(ctx, r.lounge, Latest(), 1)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].ID != later[len(later)-1].ID {
		t.Fatalf("lost committed tail: %v %v", page, err)
	}
	var fallback int
	if err := r.store.writer.QueryRowContext(ctx, "PRAGMA wal_autocheckpoint").Scan(&fallback); err != nil || fallback <= 0 {
		t.Fatalf("no automatic fallback: %d %v", fallback, err)
	}
	if head, err := r.reader.Head(ctx); err != nil || head != domain.MessageID(len(lines)+1) {
		t.Fatalf("tail %d %v", head, err)
	}
}

func TestHistorySyncAppliesToEveryWriterConnection(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "history ? #.db")
	if s, err := OpenWithSync(ctx, file, "off"); err == nil {
		if closeErr := s.Close(ctx); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("unsafe mode accepted")
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid mode opened history: %v", err)
	}
	for _, test := range []struct {
		mode string
		want int
	}{{"full", 2}, {"normal", 1}, {"FULL", 2}, {"", 1}} {
		s, err := OpenWithSync(ctx, file, test.mode)
		if err != nil {
			t.Fatal(err)
		}
		s.writer.SetMaxIdleConns(0)
		for range 2 {
			var sync int
			if err := s.writer.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); err != nil || sync != test.want {
				t.Fatalf("mode %q got %d: %v", test.mode, sync, err)
			}
		}
		if _, err := s.Reader().Head(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckpointCatchesUpWhenTrafficResumesBeforeTheRetryTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := openRooms(t)
		ctx, cancel := context.WithCancel(t.Context())
		var worker sync.WaitGroup
		defer worker.Wait()
		defer cancel()
		worker.Go(func() {
			if err := r.store.Checkpoint(ctx, func(err error) { t.Error(err) }); err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		})
		r.say(t, line(r.lounge, 0, "sky", "first"))
		pin, err := r.reader.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer rollback(pin)
		if _, err := appendHead(ctx, pin); err != nil {
			t.Fatal(err)
		}
		pending := func(count int) int64 {
			t.Helper()
			drafts := make([]Draft, count)
			for i := range drafts {
				drafts[i] = line(r.lounge, i, "ivy", fmt.Sprintf("burst number %d", i))
			}
			r.say(t, drafts...)
			synctest.Wait()
			stats, err := r.reader.Storage(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			return stats.PendingWALPages
		}
		if pending(320) == 0 {
			t.Fatal("reader did not hold the checkpoint")
		}
		if err := pin.Commit(); err != nil {
			t.Fatal(err)
		}
		if pages := pending(1024); pages != 0 {
			t.Fatalf("still waiting on %d pages after the reader left and another 1024 lines arrived", pages)
		}
	})
}
