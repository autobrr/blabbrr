package history

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// WaitingLine is a message from the direct connection that is saved, but shows
// only once the last messages from soju are in place. Nick was yours when it came.
type WaitingLine struct {
	ID   int64
	Nick string
	Line string
}

func (s *Store) KeepWaitingLine(ctx context.Context, network domain.NetworkID, line WaitingLine) error {
	if _, err := s.writer.ExecContext(ctx, `INSERT INTO soju_move_lines(network_id,nick,line) VALUES(?,?,?)`, network, line.Nick, line.Line); err != nil {
		return fmt.Errorf("save a waiting message of network %d: %w", network, err)
	}
	return nil
}

// WaitingLines returns the first waiting messages of a network, in the order they came.
func (r *Reader) WaitingLines(ctx context.Context, network domain.NetworkID, limit int) ([]WaitingLine, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,nick,line FROM soju_move_lines WHERE network_id=? ORDER BY id LIMIT ?`, network, limit)
	if err != nil {
		return nil, fmt.Errorf("list the waiting messages of network %d: %w", network, err)
	}
	lines, err := collect(rows, func(row *sql.Rows) (line WaitingLine, err error) {
		err = row.Scan(&line.ID, &line.Nick, &line.Line)
		return line, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the waiting messages of network %d: %w", network, err)
	}
	return lines, nil
}

// DropWaitingLine removes a waiting message that no conversation takes.
// Append removes the others in the step that stores them.
func (s *Store) DropWaitingLine(ctx context.Context, id int64) error {
	return dropWaitingLine(ctx, s.writer, id)
}

func dropWaitingLine(ctx context.Context, db executor, id int64) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM soju_move_lines WHERE id=?`, id); err != nil {
		return fmt.Errorf("remove waiting message %d: %w", id, err)
	}
	return nil
}
