package bouncer

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
)

type CleanupPreview struct {
	history.CleanupImpact
	Confirmation string `json:"confirmation"`
}

type CleanupStatus struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Removed int64  `json:"removed"`
	Total   int64  `json:"total"`
}

type manualCleanup struct {
	worker   sync.WaitGroup
	mu       guard.Mutex
	token    string
	revision int64
	until    time.Time
	plan     *history.CleanupPlan
	status   CleanupStatus
	cancel   context.CancelFunc
}

func (b *Bouncer) CleanupStatus() CleanupStatus {
	b.cleanup.mu.Lock()
	defer b.cleanup.mu.Unlock()
	return b.cleanup.status
}

func (b *Bouncer) PreviewCleanup(ctx context.Context, request history.CleanupRequest) (CleanupPreview, error) {
	select {
	case b.previewSlot <- struct{}{}:
		defer func() { <-b.previewSlot }()
	case <-ctx.Done():
		return CleanupPreview{}, ctx.Err()
	}
	job := &b.cleanup
	job.mu.Lock()
	busy := job.cancel != nil
	job.mu.Unlock()
	if busy {
		return CleanupPreview{}, history.ErrStaleCleanup
	}
	plan, err := b.reader.PreviewCleanup(ctx, request)
	if err != nil {
		return CleanupPreview{}, err
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.cancel != nil {
		return CleanupPreview{}, history.ErrStaleCleanup
	}
	job.token = ""
	job.plan = nil
	if plan.Impact.Total > 0 {
		job.plan = plan
		job.token = rand.Text()
		job.until = time.Now().Add(previewLifetime)
		job.revision = request.Revision
	}
	return CleanupPreview{CleanupImpact: plan.Impact, Confirmation: job.token}, nil
}

func (b *Bouncer) ConfirmCleanup(ctx context.Context, token string) (CleanupStatus, error) {
	if token == "" {
		return CleanupStatus{}, history.ErrCleanup
	}
	return perform(ctx, b, func(run context.Context) (CleanupStatus, error) {
		if err := ctx.Err(); err != nil {
			return CleanupStatus{}, err
		}
		job := &b.cleanup
		job.mu.Lock()
		defer job.mu.Unlock()
		if job.plan == nil || job.token != token || job.cancel != nil {
			return CleanupStatus{}, history.ErrStaleCleanup
		}
		plan := job.plan
		job.token, job.plan = "", nil
		if job.revision != b.logging.Revision || !time.Now().Before(job.until) {
			return CleanupStatus{}, history.ErrStaleCleanup
		}
		work, cancel := context.WithCancel(run)
		job.status = CleanupStatus{ID: rand.Text(), State: "running", Total: plan.Impact.Total}
		job.cancel = cancel
		job.worker.Go(func() {
			defer cancel()
			err := b.cleanEvents(run, work, plan)
			job.mu.Lock()
			defer job.mu.Unlock()
			job.cancel = nil
			switch {
			case err == nil:
				job.status.State = "done"
			case errors.Is(err, history.ErrStaleCleanup):
				job.status.State = "stale"
			case work.Err() != nil:
				job.status.State = "stopped"
			default:
				job.status.State = "failed"
				b.log.Warn().Err(err).Msg("event cleanup stopped")
			}
		})
		return job.status, nil
	})
}

func (b *Bouncer) StopCleanup(id string) (CleanupStatus, error) {
	job := &b.cleanup
	job.mu.Lock()
	defer job.mu.Unlock()
	if id == "" || id != job.status.ID || job.cancel == nil {
		return CleanupStatus{}, history.ErrStaleCleanup
	}
	job.status.State = "stopping"
	job.cancel()
	return job.status, nil
}

func (b *Bouncer) cleanEvents(run, ctx context.Context, plan *history.CleanupPlan) error {
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pause.C:
		}
		if len(b.ops) > 0 {
			pause.Reset(10 * expiryBudget)
			continue
		}
		batch, ok, err := plan.Next(ctx)
		if err != nil || !ok {
			return err
		}
		took, err := perform(run, b, func(_ context.Context) (time.Duration, error) {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			start := time.Now()
			buffer, count, err := b.store.CleanEvents(ctx, batch)
			if err == nil {
				b.cleanup.mu.Lock()
				b.cleanup.status.Removed += int64(count)
				b.cleanup.mu.Unlock()
				if count != 0 {
					b.hub.Publish(domain.BufferChanged{Buffer: buffer})
				}
			}
			return time.Since(start), err
		})
		if err != nil {
			return err
		}
		pause.Reset(max(20*time.Millisecond, 8*took))
	}
}
