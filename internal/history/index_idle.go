package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type indexMaintenance struct {
	store        *Store
	idle         func() bool
	next         int
	lastRange    int64
	lastRevision int64
	eligible     int64
}

func (m *indexMaintenance) step(ctx context.Context) (bool, error) {
	jobs := [...]func(context.Context) (bool, error){m.reclaimSearch, m.refreshGroup}
	for range jobs {
		job := jobs[m.next]
		m.next = (m.next + 1) % len(jobs)
		if worked, err := job(ctx); worked || err != nil {
			return worked, err
		}
	}
	return false, nil
}

func (m *indexMaintenance) refreshGroup(ctx context.Context) (bool, error) {
	s := m.store
	var stripe, revision, latest int64
	err := s.reader.QueryRowContext(ctx, `SELECT stripe,revision,(SELECT max(revision) FROM history_group_queue)
 FROM history_group_queue ORDER BY revision>?,revision<=?,revision LIMIT 1`, m.eligible, m.lastRevision).Scan(&stripe, &revision, &latest)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read compressed search queue: %w", err)
	}
	ready := revision <= m.eligible
	m.eligible = latest
	if !ready {
		return false, nil
	}
	m.lastRevision = revision
	read, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := s.reader.BeginTx(read, nil)
	if err != nil {
		return false, fmt.Errorf("start compressed search update: %w", err)
	}
	defer rollback(tx)
	summary, masks, n, err := groupFilter(read, tx, stripe, s.maintenanceReady)
	if errors.Is(err, errIndexDeferred) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("finish compressed search read: %w", err)
	}
	if !s.maintenanceReady() || !m.idle() {
		return true, nil
	}
	if n < minGroupMessages {
		summary = nil
	}
	write, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	if err := saveGroup(write, s.writer, stripe, summary, masks, revision); err != nil {
		return false, fmt.Errorf("publish compressed search update: %w", err)
	}
	s.wrote(1)
	return true, nil
}
