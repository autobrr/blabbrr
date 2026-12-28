package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	reservedIDs     = 1 << 28
	largestExactID  = 1<<53 - 1
	lastReservation = largestExactID / 2
)

var ErrNothingReserved = errors.New("history: this network has no message IDs reserved for old messages")

type idRange struct {
	first, last domain.MessageID
}

func reserveIDs(ctx context.Context, tx executor, network domain.NetworkID) error {
	head, err := appendHead(ctx, tx)
	if err != nil {
		return err
	}
	reserved := idRange{first: head + 1, last: head + reservedIDs}
	if reserved.last > lastReservation {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO reserved_ids(network_id,first_id,last_id,lowest_id) VALUES(?,?,?,?)`,
		network, reserved.first, reserved.last, reserved.last+1); err != nil {
		return fmt.Errorf("reserve message IDs for network %d: %w", network, err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq=? WHERE name='message_log'`, reserved.last)
	if err != nil {
		return fmt.Errorf("move past the reserved message IDs: %w", err)
	}
	if moved, err := result.RowsAffected(); err != nil || moved != 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_sequence(name,seq) VALUES('message_log',?)`, reserved.last); err != nil {
		return fmt.Errorf("start after the reserved message IDs: %w", err)
	}
	return nil
}

func reservedAfter(ctx context.Context, db queryer, after domain.MessageID) ([]idRange, error) {
	rows, err := db.QueryContext(ctx, `SELECT first_id,last_id FROM reserved_ids WHERE last_id>? ORDER BY first_id`, after)
	if err != nil {
		return nil, fmt.Errorf("read reserved message IDs: %w", err)
	}
	ranges, err := collect(rows, func(row *sql.Rows) (idRange, error) {
		var r idRange
		return r, row.Scan(&r.first, &r.last)
	})
	if err != nil {
		return nil, fmt.Errorf("read reserved message IDs: %w", err)
	}
	return ranges, nil
}

func knowsReservedIDs(ctx context.Context, db queryer) (known bool, err error) {
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='reserved_ids')`).Scan(&known); err != nil {
		return false, fmt.Errorf("check for reserved message IDs: %w", err)
	}
	return known, nil
}

func releaseUnusedIDs(ctx context.Context, tx *sql.Tx, network domain.NetworkID) error {
	if known, err := knowsReservedIDs(ctx, tx); err != nil || !known {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reserved_ids WHERE network_id=? AND stage=? AND lowest_id>last_id`, network, BackfillUnused); err != nil {
		return fmt.Errorf("release the reserved message IDs of network %d: %w", network, err)
	}
	return nil
}
