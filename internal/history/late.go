package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const confirmWithin = 10 * 60_000

// Confirm notes the time and ID that the server gave a message that was saved
// without an answer. The message keeps its own time, because the ones after it
// were saved with earlier times than the server's.
func (s *Store) Confirm(ctx context.Context, id domain.MessageID, at domain.UnixMilli, msgid string) (domain.Message, error) {
	confirmed, err := s.writer.ExecContext(ctx, `UPDATE message_log SET echoed_ts=?1,echoed_after=(SELECT seq FROM sqlite_sequence WHERE name='message_log'),msgid=coalesce(?2,msgid),flags=flags&~?3 WHERE id=?4 AND flags&?3!=0 AND block_id IS NULL`,
		at, nullable(msgid), flagUnconfirmed, id)
	if err != nil {
		return domain.Message{}, fmt.Errorf("confirm message %d: %w", id, err)
	}
	if rows, err := confirmed.RowsAffected(); err != nil || rows == 0 {
		return domain.Message{}, errors.Join(ErrNotFound, err)
	}
	return s.Reader().Message(ctx, id)
}

// Refuse marks a message that the server did not take, so nothing confirms it later.
func (s *Store) Refuse(ctx context.Context, id domain.MessageID) error {
	if _, err := s.writer.ExecContext(ctx, `UPDATE message_log SET flags=flags&~?1|?2 WHERE id=?3 AND flags&?1!=0`, flagUnconfirmed, flagRefused, id); err != nil {
		return fmt.Errorf("mark message %d as refused: %w", id, err)
	}
	return nil
}

// Unconfirmed finds the oldest message that was saved without an answer and
// says the same as the draft, shortly before or after it.
func (r *Reader) Unconfirmed(ctx context.Context, draft Draft) (domain.MessageID, error) {
	var id domain.MessageID
	err := r.db.QueryRowContext(ctx, `SELECT m.id FROM message_log m WHERE m.buffer_id=? AND m.ts BETWEEN ? AND ? AND m.flags&?!=0 AND m.block_id IS NULL
 AND `+messageKind+`=? AND m.text=? ORDER BY m.id LIMIT 1`,
		draft.Buffer, draft.Time-confirmWithin, draft.Time+confirmWithin, flagUnconfirmed, string(draft.Kind), draft.Text).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("find an unconfirmed message: %w", err)
	}
	return id, nil
}

// LastHeard returns when the last message of someone else that came through
// soju and is saved in a conversation was sent, or 0.
func (r *Reader) LastHeard(ctx context.Context, room domain.BufferID) (domain.UnixMilli, error) {
	var at domain.UnixMilli
	if err := r.db.QueryRowContext(ctx, `SELECT coalesce((SELECT ts FROM message_log WHERE buffer_id=? AND flags&?=? ORDER BY id DESC LIMIT 1),0)`,
		room, flagConversational|flagSelf|flagDirect, flagConversational).Scan(&at); err != nil {
		return 0, fmt.Errorf("find the last message heard in conversation %d: %w", room, err)
	}
	return at, nil
}

// heardBetween finds the messages of a conversation that were sent or answered
// from ?2 to ?3. An answer comes within confirmWithin, so the index still
// bounds the search.
var heardBetween = fmt.Sprintf(`m.buffer_id=?1 AND m.ts BETWEEN ?2-%[1]d AND ?3+%[1]d AND (m.ts BETWEEN ?2 AND ?3 OR m.echoed_ts BETWEEN ?2 AND ?3)`, confirmWithin)

// heardAt is the time that soju has for a message.
func heardAt(saved domain.Message) domain.UnixMilli { return cmp.Or(saved.Echoed.At, saved.Time) }
