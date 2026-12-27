package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const expiryBatchSize = 16
const maxClockGap = 48 * time.Hour

var ErrClockGap = errors.New("history: automatic expiry paused after a clock change or extended downtime")

type Expiry struct {
	reader   *Reader
	network  domain.NetworkID
	revision int64
	planned  int64
	until    domain.MessageID
	limits   retentionLimits
	after    domain.MessageID
	byTime   timeScan
}

type timeScan struct {
	until domain.MessageID
	ts    domain.UnixMilli
	after domain.MessageID
}

type ExpiryBatch struct {
	Network  domain.NetworkID
	revision int64
	planned  int64
	limits   retentionLimits
	ids      []domain.MessageID
	until    domain.UnixMilli
}

// Spare leaves the messages after a time for a later round.
func (b *ExpiryBatch) Spare(after domain.UnixMilli) { b.until = after }

func (r *Reader) Due(ctx context.Context, now time.Time) ([]Expiry, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("read due history: %w", err)
	}
	defer rollback(tx)
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM history_settings WHERE retention!='{}') OR
 EXISTS(SELECT 1 FROM networks WHERE retention IS NOT NULL) OR
 EXISTS(SELECT 1 FROM buffers WHERE retention IS NOT NULL)`).Scan(&active); err != nil {
		return nil, fmt.Errorf("check retention: %w", err)
	}
	if !active {
		return nil, nil
	}
	settings, err := storage(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	var last, legacy domain.MessageID
	if err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT max(id) FROM message_log),0), legacy_head FROM history_settings`).Scan(&last, &legacy); err != nil {
		return nil, fmt.Errorf("read expiry boundary: %w", err)
	}
	var work []Expiry
	bounds := make(map[int64]domain.MessageID)
	for _, room := range settings.Rooms {
		if room.Effective.Forever() {
			continue
		}
		if clockGap(settings.LastCheck, now) {
			return nil, ErrClockGap
		}
		rule := room.Effective
		if domain.MessageID(rule.Count) >= last {
			rule.Count = 0
		}
		limits, err := thresholds(ctx, tx, rule, room.ID, now, last)
		if err != nil {
			return nil, err
		}
		through, after := limits.through, legacy
		if limits.earlier {
			after = 0
		}
		if limits.cutoff != 0 {
			upper, ok := bounds[limits.cutoff]
			if !ok {
				upper, err = ageBoundary(ctx, tx, limits.cutoff, last)
				if err != nil {
					return nil, err
				}
				bounds[limits.cutoff] = upper
			}
			through = max(through, upper)
		}
		job := Expiry{reader: r, network: room.Network, revision: settings.Revision, planned: now.Unix(), until: through, after: after, limits: limits}
		if limits.earlier && limits.cutoff > 0 {
			job.byTime = timeScan{until: last, ts: math.MinInt64}
		}
		work = append(work, job)
	}
	return work, nil
}

func ageBoundary(ctx context.Context, db queryer, cutoff int64, last domain.MessageID) (domain.MessageID, error) {
	var until domain.MessageID
	err := db.QueryRowContext(ctx, `WITH due AS (SELECT max(first_id) AS start FROM receipt_windows WHERE started<=?1)
 SELECT CASE WHEN start IS NULL THEN 0
 ELSE coalesce((SELECT min(first_id)-1 FROM receipt_windows WHERE first_id>start),?2) END FROM due`, cutoff, last).Scan(&until)
	if err != nil {
		return 0, fmt.Errorf("find the last eligible receipt window: %w", err)
	}
	return until, nil
}

func (job *Expiry) Next(ctx context.Context) (ExpiryBatch, bool, error) {
	ids, err := job.nextByID(ctx)
	if err == nil && len(ids) == 0 {
		ids, err = job.nextByTime(ctx)
	}
	if err != nil {
		return ExpiryBatch{}, false, fmt.Errorf("find messages due to expire: %w", err)
	}
	if len(ids) == 0 {
		return ExpiryBatch{}, false, nil
	}
	return ExpiryBatch{Network: job.network, revision: job.revision, planned: job.planned, limits: job.limits, ids: ids, until: math.MaxInt64}, true, nil
}

func (job *Expiry) nextByID(ctx context.Context) ([]domain.MessageID, error) {
	if job.after >= job.until {
		return nil, nil
	}
	args := append(job.limits.args(), job.after, job.until, expiryBatchSize)
	rows, err := job.reader.db.QueryContext(ctx, `SELECT id FROM message_log WHERE buffer_id=?1 AND `+pastLimit+` AND `+canExpire+`
 AND id>?6 AND id<=?7 ORDER BY id LIMIT ?8`, args...)
	if err != nil {
		return nil, err
	}
	ids, err := collect(rows, func(row *sql.Rows) (domain.MessageID, error) {
		var id domain.MessageID
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return nil, err
	}
	if len(ids) < expiryBatchSize {
		job.after = job.until
	} else {
		job.after = ids[len(ids)-1]
	}
	return ids, nil
}

func (job *Expiry) nextByTime(ctx context.Context) ([]domain.MessageID, error) {
	scan := job.byTime
	if job.until >= scan.until {
		return nil, nil
	}
	args := append(job.limits.args(), job.until, scan.until, expiryBatchSize, scan.ts, scan.after)
	rows, err := job.reader.db.QueryContext(ctx, `SELECT id,ts FROM message_log INDEXED BY messages_buffer_time WHERE buffer_id=?1 AND `+pastLimit+` AND `+canExpire+`
 AND id>?6 AND id<=?7 AND ts<(?3+1)*1000 AND (ts,id)>(?9,?10) ORDER BY ts,id LIMIT ?8`, args...)
	if err != nil {
		return nil, err
	}
	ids, err := collect(rows, func(row *sql.Rows) (domain.MessageID, error) {
		err := row.Scan(&scan.after, &scan.ts)
		return scan.after, err
	})
	if err != nil {
		return nil, err
	}
	if len(ids) < expiryBatchSize {
		scan.until = 0
	}
	job.byTime = scan
	slices.Sort(ids)
	return ids, nil
}

func (s *Store) PruneStep(ctx context.Context, batch ExpiryBatch, now time.Time) (Deletion, int, error) {
	if len(batch.ids) == 0 || len(batch.ids) > expiryBatchSize {
		return Deletion{}, 0, ErrRetention
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Deletion{}, 0, fmt.Errorf("begin expiry: %w", err)
	}
	defer rollback(tx)
	var revision, last int64
	if err := tx.QueryRowContext(ctx, "SELECT revision,last_check FROM history_settings").Scan(&revision, &last); err != nil {
		return Deletion{}, 0, fmt.Errorf("read retention version: %w", err)
	}
	if revision != batch.revision {
		return Deletion{}, 0, ErrStaleRetention
	}
	if clockGap(last, now) || clockGap(batch.planned, now) {
		return Deletion{}, 0, ErrClockGap
	}
	if gone, err := deleting(ctx, tx, batch.limits.buffer); gone || err != nil {
		return Deletion{}, 0, err
	}
	ids, err := json.Marshal(batch.ids)
	if err != nil {
		return Deletion{}, 0, fmt.Errorf("encode expiry batch: %w", err)
	}
	args := append(batch.limits.args(), string(ids), batch.until)
	const where = ` WHERE buffer_id=?1 AND ` + pastLimit + ` AND ` + canExpire + ` AND id IN (SELECT value FROM json_each(?6)) AND ts<=?7`
	if err := removePostings(ctx, tx, batch.ids[0], batch.ids[len(batch.ids)-1], where, args...); err != nil {
		return Deletion{}, 0, fmt.Errorf("remove expired messages from search: %w", err)
	}
	expired, err := expireFromSoju(ctx, tx, batch.limits.buffer, where, args)
	if err != nil {
		return Deletion{}, 0, err
	}
	rows, err := tx.QueryContext(ctx, `DELETE FROM message_log`+where+removedHistory, args...)
	if err != nil {
		return Deletion{}, 0, fmt.Errorf("expire messages: %w", err)
	}
	buffer, removed, err := s.finishRemoval(ctx, tx, batch.limits.buffer, rows, 0)
	return Deletion{Buffer: buffer, Soju: expired}, removed, err
}

const removedHistory = ` RETURNING id,coalesce(block_id,0)`

func (s *Store) finishRemoval(ctx context.Context, tx *sql.Tx, room domain.BufferID, rows *sql.Rows, expected int) (domain.Buffer, int, error) {
	affected := map[int64][]domain.MessageID{}
	var newest domain.MessageID
	removed, err := collect(rows, func(row *sql.Rows) (domain.MessageID, error) {
		var id domain.MessageID
		var block int64
		err := row.Scan(&id, &block)
		if block != 0 {
			affected[block] = append(affected[block], id)
		}
		newest = max(newest, id)
		return id, err
	})
	if err != nil {
		return domain.Buffer{}, 0, fmt.Errorf("read expired ids: %w", err)
	}
	if expected > 0 && len(removed) != expected {
		return domain.Buffer{}, 0, ErrStaleCleanup
	}
	for block, ids := range affected {
		if err := forgetBlockLines(ctx, tx, block, ids); err != nil {
			return domain.Buffer{}, 0, err
		}
	}
	if len(removed) == 0 {
		return domain.Buffer{}, 0, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE buffers SET history_version=history_version+1,read_version=read_version+1,
 expired_through=max(expired_through,?) WHERE id=?`, newest, room); err != nil {
		return domain.Buffer{}, 0, fmt.Errorf("advance history version: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE history_settings SET expired=expired+? WHERE id=1`, len(removed)); err != nil {
		return domain.Buffer{}, 0, fmt.Errorf("update expiry totals: %w", err)
	}
	buffer, err := loadBuffer(ctx, tx, room)
	if err != nil {
		return domain.Buffer{}, 0, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Buffer{}, 0, fmt.Errorf("commit expiry: %w", err)
	}
	s.wrote(len(removed))
	return buffer, len(removed), nil
}

func (s *Store) FinishExpiry(ctx context.Context, jobs []Expiry, now time.Time) error {
	var revision int64
	if len(jobs) == 0 {
		var last int64
		if err := s.writer.QueryRowContext(ctx, "SELECT revision,last_check FROM history_settings").Scan(&revision, &last); err != nil {
			return fmt.Errorf("check idle retention clock: %w", err)
		}
		if last == 0 || clockGap(last, now) {
			return nil
		}
	} else {
		revision = jobs[0].revision
	}
	_, err := s.writer.ExecContext(ctx, `UPDATE history_settings SET last_check=?1 WHERE revision=?2 AND last_check<=?1-1800`, now.Unix(), revision)
	if err != nil {
		return fmt.Errorf("record expiry check: %w", err)
	}
	return nil
}
