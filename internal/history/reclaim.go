package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	reclaimThreshold = 4096
	maxRebuildRows   = 8192
	maxRebuildBytes  = 1 << 20
)

func (m *indexMaintenance) reclaimSearch(ctx context.Context) (bool, error) {
	s := m.store
	var r searchRange
	err := s.reader.QueryRowContext(ctx, "SELECT first_id,last_id FROM search_ranges WHERE discarded>=? ORDER BY first_id<=?,first_id LIMIT 1", reclaimThreshold, m.lastRange).Scan(&r.first, &r.last)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read pending search cleanup: %w", err)
	}
	if !s.maintenanceReady() {
		return false, nil
	}
	m.lastRange = int64(r.first)
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("start search cleanup: %w", err)
	}
	defer rollback(tx)
	if !s.maintenanceReady() {
		return false, nil
	}
	var remaining int
	var size int64
	if err := tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(length(cast(text AS BLOB))),0)
 FROM (SELECT text FROM `+r.view()+` LIMIT ?)`, maxRebuildRows+reclaimThreshold).Scan(&remaining, &size); err != nil {
		return false, fmt.Errorf("check remaining search entries: %w", err)
	}
	if !s.maintenanceReady() {
		return false, nil
	}
	pending := 0
	if remaining > maxRebuildRows || size > maxRebuildBytes {
		nextCheck := max(reclaimThreshold/4, remaining-maxRebuildRows)
		pending = reclaimThreshold - nextCheck
	} else {
		if _, err := tx.ExecContext(ctx, r.sql("INSERT INTO $index($index) VALUES('rebuild')")); err != nil {
			return false, fmt.Errorf("rebuild sparse search index: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE search_ranges SET discarded=? WHERE first_id=?", pending, r.first); err != nil {
		return false, fmt.Errorf("record search cleanup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit search cleanup: %w", err)
	}
	s.wrote(1)
	return true, nil
}
