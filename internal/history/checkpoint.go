package history

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	checkpointDelay      = time.Second
	checkpointThreshold  = 220
	checkpointRetryLimit = 15 * time.Second
)

func (s *Store) wrote(count int) {
	s.changes.Add(int64(count + 3))
	select {
	case s.dirty <- struct{}{}:
	default:
	}
}

func (s *Store) Checkpoint(ctx context.Context, failed func(error)) (err error) {
	db, err := openCheckpointer(s.writerDSN)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	timer := time.NewTimer(checkpointDelay)
	timer.Stop()
	defer timer.Stop()
	var due <-chan time.Time
	var retry time.Duration
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return nil
		case <-s.dirty:
			changes := s.changes.Load()
			if retry > 0 && (s.waitingPages.Load() == 0 || changes < 4*checkpointThreshold) {
				continue
			}
			if changes < checkpointThreshold {
				if due == nil {
					timer.Reset(checkpointDelay)
					due = timer.C
				}
				continue
			}
		case <-due:
		}
		due = nil
		if s.changes.Swap(0) == 0 && retry == 0 {
			continue
		}
		var busy, frames, applied int
		if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &applied); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			failed(fmt.Errorf("checkpoint history: %w", err))
		} else {
			s.waitingPages.Store(int64(max(0, frames-applied)))
			if busy == 0 && applied == frames {
				retry = 0
				continue
			}
		}
		retry = min(checkpointRetryLimit, max(checkpointDelay, 2*retry))
		timer.Reset(retry)
		due = timer.C
	}
	return nil
}
