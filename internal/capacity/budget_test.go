package capacity

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestReserveLeavesSpaceForStagingAndWholeFileBlocks(t *testing.T) {
	const block = 4096
	b, err := ForDatabase(t.Context(), filepath.Join(t.TempDir(), "blabbrr.db"), Limits{Reserve: 64 << 20, Uploads: 2})
	if err != nil {
		t.Fatal(err)
	}
	free := b.bounds.Reserve + block
	b.free = func(string) (*int64, int64, error) { return &free, block, nil }
	if _, err := b.Reserve(1); !errors.Is(err, ErrSpace) {
		t.Fatal("one free block cannot fit a file and directory", err)
	}
	free += block
	first, err := b.Reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Reserve(1); !errors.Is(err, ErrSpace) {
		t.Error("two uploads claimed the same free blocks", err)
	}
	first.Finish(1)
	if _, err := b.Reserve(1); err != nil {
		t.Fatal("block rounding reduced the logical quota", err)
	}
}

func TestBudgetProtectsLiveHistoryAndAccountsForConcurrentUploads(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "uploads"), 0o700); err != nil {
		t.Fatal(err)
	}
	for f, n := range map[string]int{"blabbrr.db": 20, "blabbrr.db-wal": 8, "blabbrr.db-shm": 2, "uploads/a": 10} {
		if err := os.WriteFile(filepath.Join(dir, f), make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "blabbrr.db"), filepath.Join(dir, "uploads", "external")); err != nil {
		t.Fatal(err)
	}
	b, err := ForDatabase(t.Context(), filepath.Join(dir, "blabbrr.db"), Limits{Storage: 100, Uploads: 80, Reserve: 10})
	if err != nil {
		t.Fatal(err)
	}
	free := int64(1000)
	b.free = func(string) (*int64, int64, error) { return &free, 1, nil }
	usage := func(want string, files, pending int64) {
		t.Helper()
		r, err := b.Report()
		if err != nil || r.State() != want || r.Files != files || r.Pending != pending || r.Database != 30 {
			t.Fatalf("want %s, got %+v %v", want, r, err)
		}
	}
	usage("ok", 10, 0)
	a, err := b.Reserve(50)
	if err != nil {
		t.Fatal(err)
	}
	usage("low", 10, 50)
	if _, err := b.Reserve(11); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	current, err := b.Reserve(10)
	if err != nil {
		t.Fatal(err)
	}
	usage("full", 10, 60)
	if err := b.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.Finish(0)
	current.Finish(7)
	usage("ok", 17, 0)
	free = 15
	usage("low", 17, 0)
	if _, err := b.Reserve(6); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	free = 9
	usage("full", 17, 0)
	if err := os.Remove(filepath.Join(dir, "uploads", "a")); err != nil {
		t.Fatal(err)
	}
	if err := b.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	usage("full", 0, 0)
	smallDisk := int64(14)
	b.free = func(path string) (*int64, int64, error) {
		if filepath.Base(path) == "uploads" {
			return &smallDisk, 4096, nil
		}
		return new(int64(800)), 1, nil
	}
	if _, err := b.Reserve(5); !errors.Is(err, ErrSpace) {
		t.Fatalf("separate uploads volume: %v", err)
	}
	if _, err := ForDatabase(t.Context(), filepath.Join(dir, "blabbrr.db"), Limits{Storage: -1}); err == nil {
		t.Fatal("negative budget was accepted")
	}
}

func TestUploadLimitIsAtomic(t *testing.T) {
	b, err := ForDatabase(t.Context(), filepath.Join(t.TempDir(), "blabbrr.db"), Limits{Uploads: 120})
	if err != nil {
		t.Fatal(err)
	}
	var saved atomic.Int64
	var wg sync.WaitGroup
	release := make(chan struct{})
	for range 64 {
		wg.Go(func() {
			reservation, err := b.Reserve(20)
			if errors.Is(err, ErrSpace) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			<-release
			reservation.Finish(20)
			saved.Add(20)
		})
	}
	close(release)
	wg.Wait()
	r, err := b.Report()
	if err != nil || r.State() != "full" || r.Files != 120 || r.Pending != 0 || saved.Load() != 120 {
		t.Fatalf("bad total %d report %+v %v", saved.Load(), r, err)
	}
}

func TestBudgetCountsTheConfiguredUploadsRoot(t *testing.T) {
	dir := t.TempDir()
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "attachment"), make([]byte, 80), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(files, filepath.Join(dir, "uploads")); err != nil {
		t.Fatal(err)
	}
	b, err := ForDatabase(t.Context(), filepath.Join(dir, "blabbrr.db"), Limits{Uploads: 90})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Reserve(11); !errors.Is(err, ErrSpace) {
		t.Fatalf("missing 80 bytes on the upload volume, got %v", err)
	}
}

func TestGrowthUsesTheFirstBudgetThatWouldFill(t *testing.T) {
	const unit = 1 << 20
	dir := t.TempDir()
	b, err := ForDatabase(t.Context(), filepath.Join(dir, "blabbrr.db"), Limits{Storage: 100 * unit, Uploads: 10 * unit, Reserve: 4 * unit})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	free := int64(1000 * unit)
	b.free = func(string) (*int64, int64, error) { return &free, 4096, nil }
	for hour := range 7 {
		if hour > 0 {
			reservation, err := b.Reserve(unit)
			if err != nil {
				t.Fatal(err)
			}
			reservation.Finish(unit)
		}
		r, err := b.Sample(start.Add(time.Duration(hour) * time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if hour < 6 && r.Growth != nil {
			t.Fatalf("forecast too early: %+v", r.Growth)
		}
		if hour == 6 && (r.Growth == nil || r.Growth.RemainingHours != 4 || r.Growth.Bytes != 6*unit || r.Growth.Hours != 6) {
			t.Fatalf("growth: %+v", r.Growth)
		}
	}
	free = 5 * unit
	r, err := b.Sample(start.Add(6 * time.Hour))
	if err != nil || r.Growth == nil || r.Growth.RemainingHours != 1 {
		t.Fatalf("disk pressure: %+v %v", r.Growth, err)
	}
	for _, at := range []time.Time{start, start.Add(96 * time.Hour)} {
		r, err := b.Sample(at)
		if err != nil || r.Growth != nil {
			t.Fatalf("clock jump: %+v %v", r.Growth, err)
		}
	}
}

func TestBudgetStaysClosedUntilUploadsCanBeCounted(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	path := filepath.Join(dir, "uploads")
	fail := func() {
		t.Helper()
		if err := os.WriteFile(path, []byte("not a folder"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fail()
	b, err := ForDatabase(ctx, filepath.Join(dir, "blabbrr.db"), Limits{Storage: 4096})
	if err != nil {
		t.Fatalf("storage accounting prevented startup: %v", err)
	}
	for range 2 {
		if _, err := b.Report(); err == nil {
			t.Fatal("reported stale usage")
		}
		if _, err := b.Reserve(1); err == nil {
			t.Fatal("admitted an upload without a count")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := b.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		reservation, err := b.Reserve(8)
		if err != nil {
			t.Fatal(err)
		}
		reservation.Finish(4)
		fail()
		if err := b.Refresh(ctx); err == nil {
			t.Fatal("missed unreadable uploads")
		}
	}
}

func TestHistoryGrowthReservesOnlyOutstandingDiskWrites(t *testing.T) {
	free := int64(100 << 20)
	usage := Report{Limits: Limits{Reserve: 64 << 20}, Free: &free}
	if !usage.CanGrowHistory(32 << 20) {
		t.Fatal("rejected free space")
	}
	usage.Pending = 15 << 20
	usage.held = 5 << 20
	if usage.CanGrowHistory(32 << 20) {
		t.Fatal("ignored unallocated blocks of an upload")
	}
	usage.held = 4 << 20
	if !usage.CanGrowHistory(32 << 20) {
		t.Fatal("counted an allocated upload twice")
	}
	usage.Limits.Storage = 36 << 20
	if usage.CanGrowHistory(32 << 20) {
		t.Fatal("ignored pending upload in shared storage budget")
	}
	usage.Pending = 0
	usage.Limits.Storage = 0
	usage.Free = nil
	if usage.CanGrowHistory(32 << 20) {
		t.Fatal("trusted unknown disk space")
	}
	usage.Free = &free
	usage.Database = 85 << 20
	usage.Limits.Storage = 90 << 20
	if usage.CanGrowHistory(32 << 20) {
		t.Fatal("ignored shared storage budget")
	}
}

func TestUploadStateDoesNotWaitForStalledStorage(t *testing.T) {
	b, err := ForDatabase(t.Context(), filepath.Join(t.TempDir(), "blabbrr.db"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int32
		resume := make(chan struct{})
		b.free = func(path string) (*int64, int64, error) {
			if filepath.Base(path) == "uploads" && probes.Add(1) == 1 {
				select {
				case <-resume:
				case <-time.After(2 * time.Second):
				}
			}
			return nil, 0, nil
		}
		start := time.Now()
		for range 2 {
			if got := b.UploadState(); got != "unavailable" {
				t.Errorf("stalled mount returned %q after %v", got, time.Since(start))
			}
		}
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Errorf("two account checks took %v", elapsed)
		}
		close(resume)
		synctest.Wait()
		if state := b.UploadState(); state != "ok" || probes.Load() != 2 {
			t.Errorf("after recovery got %s, %d probes", state, probes.Load())
		}
	})
}
