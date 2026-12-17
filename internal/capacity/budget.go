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
	held     int64
	block    int64
}

func (r Report) State() string {
	if r.available() <= 0 {
		return "full"
	}
	near := func(value, limit int64) bool { return limit > 0 && value >= limit-limit/10 }
	if near(r.Files+r.Pending, r.Limits.Uploads) || near(r.Files+r.Pending+r.Database, r.Limits.Storage) ||
		r.Free != nil && *r.Free-r.held <= r.Limits.Reserve+r.Limits.Reserve/2 {
		return "low"
	}
	return "ok"
}

func (r Report) CanGrowHistory(size int64) bool {
	return size >= 0 && r.Free != nil && *r.Free-r.held-r.Limits.Reserve >= size &&
		(r.Limits.Storage == 0 || r.Limits.Storage-r.Files-r.Pending-r.Database >= size)
}

func (r Report) available() int64 {
	var left int64 = math.MaxInt64
	if r.Limits.Storage > 0 {
		left = min(left, r.Limits.Storage-r.Files-r.Database)
	}
	if r.Limits.Uploads > 0 {
		left = min(left, r.Limits.Uploads-r.Files)
	}
	left -= r.Pending
	if r.Free != nil {
		block := max(1, r.block)
		blocks := (*r.Free - r.Limits.Reserve - r.held) / block
		left = min(left, max(0, blocks-1)*block)
	}
	return left
}

type uploadProbe struct {
	done  chan struct{}
	state string
}

type Budget struct {
	probeMu          guard.Mutex
	probe            *uploadProbe
	dir              string
	database         string
	bounds           Limits
	free             func(string) (*int64, int64, error)
	mu               guard.Mutex
	active           map[*Reservation]*os.File
	uploads, pending int64
	changes          uint64
	countErr         error
	history          []usageSample
}

func ForDatabase(ctx context.Context, path string, limits Limits) (*Budget, error) {
	if limits.Storage < 0 || limits.Uploads < 0 || limits.Reserve < 0 {
		return nil, errors.New("storage limits must be nonnegative")
	}
	b := &Budget{dir: filepath.Dir(path), database: path, bounds: limits, free: diskSpace, active: make(map[*Reservation]*os.File)}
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

// UploadState bounds the wait for account replies. A filesystem call cannot
// be cancelled, so callers share a single probe until it actually returns.
func (b *Budget) UploadState() string {
	b.probeMu.Lock()
	p := b.probe
	if p == nil {
		p = &uploadProbe{done: make(chan struct{}), state: "unavailable"}
		b.probe = p
		go func() {
			if report, err := b.Report(); err == nil {
				p.state = report.State()
			}
			b.probeMu.Lock()
			b.probe = nil
			close(p.done)
			b.probeMu.Unlock()
		}()
	}
	b.probeMu.Unlock()
	select {
	case <-p.done:
		return p.state
	case <-time.After(250 * time.Millisecond):
		return "unavailable"
	}
}

func (b *Budget) usage() (Report, error) {
	if b.countErr != nil {
		return Report{}, b.countErr
	}
	var held int64
	for reservation, file := range b.active {
		held += reservation.outstanding(file)
	}
	free, block, err := b.free(b.dir)
	if err != nil {
		return Report{}, err
	}
	if other, unit, err := b.free(filepath.Join(b.dir, "uploads")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return Report{}, err
		}
	} else if other != nil {
		block = unit
		if free == nil || *other < *free {
			free = other
		}
	}
	r := Report{Limits: b.bounds, Files: b.uploads, Pending: b.pending, Free: free, block: block, held: held}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(b.database + suffix)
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

type Reservation struct {
	budget *Budget
	size   int64
	block  int64
}

func (r *Reservation) outstanding(file *os.File) int64 {
	if r.block == 0 {
		return 0
	}
	rounded := (r.size + r.block - 1) / r.block * r.block
	if file == nil {
		return rounded + r.block
	}
	return max(0, rounded-allocated(file))
}

func (b *Budget) Reserve(size int64) (*Reservation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.usage()
	if err != nil {
		return nil, err
	}
	if size <= 0 || size > r.available() {
		return nil, ErrSpace
	}
	reservation := &Reservation{budget: b, size: size, block: r.block}
	b.active[reservation] = nil
	b.pending += size
	b.changes++
	return reservation, nil
}

func (r *Reservation) Track(file *os.File) {
	b := r.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active[r] = file
}

func (r *Reservation) Finish(written int64) {
	b := r.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.active, r)
	b.pending -= r.size
	b.uploads += written
	b.changes++
}

func Free(dir string) (*int64, error) {
	free, _, err := diskSpace(dir)
	return free, err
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
