package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (s *Store) PrepareCompression(ctx context.Context) error {
	var ready bool
	if err := s.reader.QueryRowContext(ctx, "SELECT count(*)=3 FROM sqlite_schema WHERE type='index' AND name IN ('messages_hot','messages_hot_rooms','messages_archived')").Scan(&ready); err != nil {
		return fmt.Errorf("check compression indexes: %w", err)
	}
	if ready {
		return nil
	}
	var large bool
	if err := s.reader.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM message_log LIMIT 1 OFFSET ?)", messagesPerIndex).Scan(&large); err != nil {
		return fmt.Errorf("check initial compression size: %w", err)
	}
	if large {
		return errors.New("run storage compact and switch to the verified copy before enabling background compression on a large database")
	}
	return indexBlocks(ctx, s.writer)
}

func indexBlocks(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start compression indexing: %w", err)
	}
	defer rollback(tx)
	_, err = tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS messages_archived ON message_log (block_id) WHERE block_id IS NOT NULL;
 CREATE INDEX IF NOT EXISTS messages_hot ON message_log (id) WHERE block_id IS NULL;
 CREATE INDEX IF NOT EXISTS messages_hot_rooms ON message_log (buffer_id) WHERE block_id IS NULL;`)
	if err != nil {
		return fmt.Errorf("index recent history: %w", err)
	}
	return tx.Commit()
}

func (o CompactOptions) validate() error {
	if o.Days < 1 || o.Days > 36500 || o.Recent < 0 || o.Recent > 1000000 || (!o.All && o.AnnounceSource == nil) {
		return errors.New("invalid history compression settings")
	}
	return nil
}

func (r *Reader) CompressionJobs(ctx context.Context, options CompactOptions, now time.Time) ([]SealRequest, error) {
	if err := options.validate(); err != nil {
		return nil, err
	}
	state, err := r.Storage(ctx, options.AnnounceSource)
	if err != nil || state.Paused || state.PendingWALPages > maxPendingPages {
		return nil, err
	}
	jobs, err := options.jobs(ctx, r.db, state, now)
	for i := range jobs {
		jobs[i].waitForBlock = true
		if !options.All {
			jobs[i].requireAnnounce = options.AnnounceSource
		}
	}
	return jobs, err
}

func (r RoomRetention) announce() bool {
	return r.Type == "announce" || r.Type == "auto" && r.DetectedBy != ""
}

func (o CompactOptions) jobs(ctx context.Context, db *sql.DB, state Storage, now time.Time) ([]SealRequest, error) {
	var jobs []SealRequest
	cutoff := now.UTC().AddDate(0, 0, -o.Days)
	for _, room := range state.Rooms {
		if !o.All && !room.announce() {
			continue
		}
		request := SealRequest{Buffer: room.ID, Revision: state.Revision, Cutoff: cutoff}
		if err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM message_log
   WHERE buffer_id=?1 AND id>(SELECT sealed_through FROM buffers WHERE id=?1)
   ORDER BY id DESC LIMIT 1 OFFSET ?2),0)`, room.ID, o.Recent).Scan(&request.Through); err != nil {
			return nil, fmt.Errorf("read recent messages: %w", err)
		}
		if request.Through > 0 {
			jobs = append(jobs, request)
		}
	}
	return jobs, nil
}

const (
	maxPendingPages     = 4096
	maxTrafficDelay     = 3 * time.Second
	messageDelay        = 150 * time.Millisecond
	maintenanceInterval = 30 * time.Second
	readTolerance       = 4 * messageDelay
)

func (s *Store) deferMaintenance(now time.Time, messages int) {
	for after := s.maintainAfter.Load(); after != 0; after = s.maintainAfter.Load() {
		next := max(after, now.UnixMilli()) + int64(messages)*messageDelay.Milliseconds()
		if next > now.Add(maxTrafficDelay).UnixMilli() {
			next = now.Add(maxTrafficDelay).UnixMilli()
		}
		if next <= after || s.maintainAfter.CompareAndSwap(after, next) {
			return
		}
	}
}

func (s *Store) canReadIndexes() bool {
	return s.maintainAfter.Load() <= time.Now().Add(readTolerance).UnixMilli() && s.waitingPages.Load() <= maxPendingPages
}

func (s *Store) maintenanceReady() bool {
	return s.maintainAfter.Load() <= time.Now().UnixMilli() && s.waitingPages.Load() <= maxPendingPages
}

func (s *Store) MaintainWhileIdle(ctx context.Context, options *CompactOptions, idle func() bool, failed func(error)) error {
	if options != nil {
		if err := options.validate(); err != nil {
			return err
		}
	}
	if !s.maintainAfter.CompareAndSwap(0, 1) {
		return errors.New("history maintenance is already running")
	}
	defer s.maintainAfter.Store(0)
	tick := time.NewTimer(time.Minute)
	defer tick.Stop()
	var jobs []SealRequest
	var refresh, nextIndex time.Time
	nextUnderLoad := time.Now().Add(2 * time.Minute)
	indexes := indexMaintenance{store: s, idle: idle}
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-tick.C:
			recent := s.maintainAfter.Load() > now.Add(-maxTrafficDelay).UnixMilli()
			if !s.maintenanceReady() || recent && now.Before(nextUnderLoad) {
				tick.Reset(time.Second + messageDelay)
				continue
			}
			if !idle() {
				tick.Reset(time.Second)
				continue
			}
			nextUnderLoad = now.Add(maintenanceInterval)
			if !now.Before(nextIndex) {
				nextIndex = now.Add(time.Minute)
				worked, err := indexes.step(ctx)
				if err != nil && ctx.Err() == nil {
					failed(err)
				}
				if worked || err != nil {
					tick.Reset(time.Second)
					continue
				}
			}
			if options == nil {
				tick.Reset(time.Minute)
				continue
			}
			if len(jobs) == 0 || !now.Before(refresh) {
				var err error
				jobs, err = s.Reader().CompressionJobs(ctx, *options, now)
				if err != nil {
					if ctx.Err() == nil {
						failed(err)
					}
					tick.Reset(time.Minute)
					continue
				}
				refresh = now.Add(10 * time.Minute)
			}
			if len(jobs) == 0 {
				tick.Reset(time.Minute)
				continue
			}
			job := jobs[0]
			jobs = jobs[1:]
			started := time.Now()
			result, err := s.Seal(ctx, job)
			if err != nil {
				jobs = nil
				if !errors.Is(err, ErrSealChanged) && ctx.Err() == nil {
					failed(err)
				}
				tick.Reset(time.Minute)
				continue
			}
			if result.Next > 0 && result.Next < job.Through {
				jobs = append(jobs, job)
			}
			delay := max(250*time.Millisecond, 8*time.Since(started))
			if len(jobs) == 0 {
				delay = time.Minute
			}
			tick.Reset(delay)
		}
	}
}
