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

// spansPerChat limits how many spans an import leaves of one chat, because each
// deletion reads all of them.
const spansPerChat = 10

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

// movedSpans has only the moved messages. A line that the import adds between two
// of them has no known soju, so it counts like every other added one. Only
// between the oldest messages of a chat with too many spans it does not.
func movedSpans(ctx context.Context, tx *sql.Tx, span MessageSpan, since domain.UnixMilli) ([]MessageSpan, error) {
	rows, err := tx.QueryContext(ctx, `WITH moved AS (
 SELECT v.new_id AS id,m.buffer_id AS room,v.new_id-row_number() OVER (PARTITION BY m.buffer_id ORDER BY v.new_id) AS run
 FROM import_moves v JOIN message_log m ON m.id=v.new_id WHERE v.old_id>? AND v.old_id<=? AND m.ts>?
), runs AS (SELECT id,room,min(dense_rank() OVER (PARTITION BY room ORDER BY run DESC),?) AS newest FROM moved)
SELECT min(id)-1,max(id) FROM runs GROUP BY room,newest ORDER BY 1`, span.After, span.Through, since, spansPerChat)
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
