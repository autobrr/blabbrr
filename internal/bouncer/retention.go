package bouncer

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	maxPreviews         = 16
	previewLifetime     = 10 * time.Minute
	maintenanceInterval = time.Minute
	expiryBudget        = 5 * time.Millisecond
)

type RetentionPreview struct {
	history.RetentionPreview
	Confirmation string `json:"confirmation"`
}

type pendingRetention struct {
	token    string
	revision int64
	change   history.RetentionChange
	until    time.Time
}

func (b *Bouncer) PreviewRetention(ctx context.Context, change history.RetentionChange) (RetentionPreview, error) {
	select {
	case b.previewSlot <- struct{}{}:
		defer func() { <-b.previewSlot }()
	case <-ctx.Done():
		return RetentionPreview{}, ctx.Err()
	}
	if change.Rule != nil {
		copyRule := *change.Rule
		change.Rule = &copyRule
	}
	impact, err := b.reader.PreviewRetention(ctx, change, time.Now())
	if err != nil {
		return RetentionPreview{}, err
	}
	item := pendingRetention{token: rand.Text(), revision: impact.Revision, change: change, until: time.Now().Add(previewLifetime)}
	b.mu.Lock()
	if len(b.retention) == maxPreviews {
		b.retention = slices.Delete(b.retention, 0, 1)
	}
	b.retention = append(b.retention, item)
	b.mu.Unlock()
	return RetentionPreview{RetentionPreview: impact, Confirmation: item.token}, nil
}

func (b *Bouncer) confirmation(token string) (pendingRetention, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, preview := range b.retention {
		if preview.token == token {
			b.retention = slices.Delete(b.retention, i, i+1)
			if time.Now().Before(preview.until) {
				return preview, nil
			}
			break
		}
	}
	return pendingRetention{}, history.ErrStaleRetention
}

func (b *Bouncer) ConfirmRetention(ctx context.Context, token string) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		preview, err := b.confirmation(token)
		if err != nil {
			return struct{}{}, err
		}
		if err := b.store.SetRetention(ctx, preview.change, preview.revision, time.Now()); err != nil {
			return struct{}{}, err
		}
		select {
		case b.maintenanceWake <- struct{}{}:
		default:
		}
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) SetChannelType(ctx context.Context, buffer domain.BufferID, kind string) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, b.store.SetChannelType(ctx, buffer, kind)
	})
	return err
}

func (b *Bouncer) Maintain(ctx context.Context) error {
	if err := b.settled(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	tick := time.NewTimer(0)
	defer tick.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return nil
		case <-b.maintenanceWake:
		case <-tick.C:
		}
		if err := b.removeDeleted(ctx); err != nil && ctx.Err() == nil {
			b.log.Warn().Err(err).Msg("removing deleted conversations paused")
		}
		err := b.expire(ctx, time.Now())
		if errors.Is(err, history.ErrStaleRetention) {
			tick.Reset(0)
			continue
		}
		if err != nil && ctx.Err() == nil {
			b.log.Warn().Err(err).Msg("history expiry paused")
		}
		tick.Reset(maintenanceInterval)
	}
	return nil
}

func (b *Bouncer) expire(ctx context.Context, now time.Time) error {
	jobs, err := b.reader.Due(ctx, now)
	if err != nil {
		return err
	}
	if len(jobs) > 0 {
		if _, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
			var failed []error
			b.eachCatchUp(func(c *catchUp) { failed = append(failed, c.beforeExpiry(ctx)) })
			return struct{}{}, errors.Join(failed...)
		}); err != nil {
			return err
		}
	}
	queue := jobs
	pause := time.NewTimer(0)
	defer pause.Stop()
	for len(queue) > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-b.maintenanceWake:
			return history.ErrStaleRetention
		case <-pause.C:
		}
		if len(b.ops) > 0 {
			pause.Reset(10 * expiryBudget)
			continue
		}
		job := queue[0]
		queue = queue[1:]
		batch, found, err := job.Next(ctx)
		if err != nil {
			return err
		}
		if !found {
			pause.Reset(0)
			continue
		}
		took, err := perform(ctx, b, func(ctx context.Context) (time.Duration, error) {
			start := time.Now()
			if running, err := b.running(batch.Network); err == nil {
				if after, some := running.catchUp.spares(); some {
					batch.Spare(after)
				}
			}
			expired, removed, err := b.store.PruneStep(ctx, batch, start)
			if err == nil && removed != 0 {
				if running, err := b.running(expired.Network); err == nil {
					running.catchUp.expired(expired.Name, expired.Soju)
				}
				b.publishRoom(ctx, expired.Buffer)
			}
			return time.Since(start), err
		})
		if err != nil {
			return err
		}
		queue = append(queue, job)
		pause.Reset(max(expiryBudget, 4*took))
	}
	_, err = perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, b.store.FinishExpiry(ctx, jobs, now)
	})
	return err
}
