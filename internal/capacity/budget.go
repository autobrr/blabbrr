package capacity

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/s0up4200/blabbrr/internal/guard"
)

var ErrSpace = errors.New("insufficient space for this operation")

type Limits struct {
	Storage int64 `json:"storage"`
	Uploads int64 `json:"uploads"`
	Reserve int64 `json:"reserve"`
}

type Report struct {
	Growth   *Growth `json:"growth,omitempty"`
	Limits   Limits  `json:"limits"`
	Files    int64   `json:"files"`
	Database int64   `json:"database"`
	Free     *int64  `json:"free"`
	Pending  int64   `json:"pending"`
}

func (r Report) State() string {
	if r.available() <= 0 {
		return "full"
	}
	near := func(value, limit int64) bool { return limit > 0 && value >= limit-limit/10 }
	if near(r.Files+r.Pending, r.Limits.Uploads) || near(r.Files+r.Pending+r.Database, r.Limits.Storage) ||
		r.Free != nil && *r.Free-r.Pending <= r.Limits.Reserve+r.Limits.Reserve/2 {
		return "low"
	}
	return "ok"
}

func (r Report) available() int64 {
	var left int64 = math.MaxInt64
	if r.Free != nil {
		left = *r.Free - r.Limits.Reserve
	}
	if r.Limits.Storage > 0 {
		left = min(left, r.Limits.Storage-r.Files-r.Database)
	}
	if r.Limits.Uploads > 0 {
		left = min(left, r.Limits.Uploads-r.Files)
	}
	return left - r.Pending
}

type Budget struct {
	dir              string
	bounds           Limits
	free             func(string) (*int64, error)
	mu               guard.Mutex
	uploads, pending int64
	changes          uint64
	countErr         error
	history          []usageSample
}

func Open(ctx context.Context, dir string, limits Limits) (*Budget, error) {
	if limits.Storage < 0 || limits.Uploads < 0 || limits.Reserve < 0 {
		return nil, errors.New("storage limits must be nonnegative")
	}
	b := &Budget{dir: dir, bounds: limits, free: Free}
	if err := b.Refresh(ctx); err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return b, nil
}

func (b *Budget) Refresh(ctx context.Context) error {
	b.mu.Lock()
	revision := b.changes
	if b.pending != 0 {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()
	size, err := countFiles(ctx, filepath.Join(b.dir, "uploads"))
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		b.countErr = fmt.Errorf("count uploaded files: %w", err)
		return b.countErr
	}
	if revision == b.changes {
		b.uploads = size
		b.countErr = nil
	}
	return nil
}

func countFiles(ctx context.Context, dir string) (int64, error) {
	var size int64
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), ".", func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		size += info.Size()
		return nil
	})

	return size, err
}

func (b *Budget) Report() (Report, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.usage()
	if err == nil && len(b.history) > 0 {
		r.Growth = b.history[0].growth(time.Now(), r)
	}
	return r, err
}

func (b *Budget) usage() (Report, error) {
	if b.countErr != nil {
		return Report{}, b.countErr
	}
	free, err := b.free(b.dir)
	if err != nil {
		return Report{}, err
	}
	if other, err := b.free(filepath.Join(b.dir, "uploads")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return Report{}, err
		}
	} else if other != nil && (free == nil || *other < *free) {
		free = other
	}
	r := Report{Limits: b.bounds, Files: b.uploads, Pending: b.pending, Free: free}
	for _, name := range []string{"snug.db", "snug.db-wal", "snug.db-shm"} {
		info, err := os.Stat(filepath.Join(b.dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Report{}, fmt.Errorf("read database usage: %w", err)
		}
		r.Database += info.Size()
	}
	return r, nil
}

func (b *Budget) Reserve(size int64) (func(int64), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.usage()
	if err != nil {
		return nil, err
	}
	if size < 0 || size > r.available() {
		return nil, ErrSpace
	}
	b.pending += size
	b.changes++
	return func(written int64) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.pending -= size
		b.uploads += written
		b.changes++
	}, nil
}

func Require(dir string, size int64) error {
	if size < 0 {
		return ErrSpace
	}
	free, err := Free(dir)
	if err != nil {
		return err
	}
	if free != nil && *free < size {
		return fmt.Errorf("%w: need at least %d bytes, have %d", ErrSpace, size, *free)
	}
	return nil
}
