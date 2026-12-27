package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// deletionReach is how far before a mark a deletion still looks for messages of
// your own.
const deletionReach = 10 * clockDrift

// moveElsewhere keeps the notes about another soju on the messages that this
// import gives new IDs.
func (j *copyJob) moveElsewhere(ctx context.Context, tx *sql.Tx) error {
	var known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='soju_marks')`).Scan(&known); err != nil {
		return fmt.Errorf("check for soju marks: %w", err)
	}
	if !known {
		return nil
	}
	mark, err := sojuMark(ctx, tx, j.network)
	if errors.Is(err, ErrNotFound) || err == nil && len(mark.Chats.Elsewhere) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	before, err := appendHead(ctx, j.base)
	if err != nil {
		return err
	}
	var spans []MessageSpan
	away := false
	for _, span := range mark.Chats.Elsewhere {
		if span.Through == 0 {
			away, span.Through = true, before
		}
		moved, err := movedSpans(ctx, tx, span, mark.From()-deletionReach)
		if err != nil {
			return err
		}
		spans = append(append(spans, span), moved...)
	}
	if away {
		after, err := appendHead(ctx, tx)
		if err != nil {
			return err
		}
		spans = append(spans, MessageSpan{After: after})
	}
	mark.Chats.Elsewhere = spans
	return saveSojuMark(ctx, tx, j.network, mark)
}

func movedSpans(ctx context.Context, tx *sql.Tx, span MessageSpan, since domain.UnixMilli) ([]MessageSpan, error) {
	rows, err := tx.QueryContext(ctx, `SELECT min(v.new_id)-1,max(v.new_id) FROM import_moves v JOIN message_log m ON m.id=v.new_id
 WHERE v.old_id>? AND v.old_id<=? AND m.ts>? GROUP BY m.buffer_id ORDER BY 1`, span.After, span.Through, since)
	if err != nil {
		return nil, fmt.Errorf("find the messages that moved: %w", err)
	}
	moved, err := collect(rows, func(row *sql.Rows) (MessageSpan, error) {
		var span MessageSpan
		return span, row.Scan(&span.After, &span.Through)
	})
	if err != nil {
		return nil, fmt.Errorf("find the messages that moved: %w", err)
	}
	return moved, nil
}
