package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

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

// Newest returns when the newest message of a conversation was sent, or 0.
func (r *Reader) Newest(ctx context.Context, room domain.BufferID) (domain.UnixMilli, error) {
	var at domain.UnixMilli
	if err := r.db.QueryRowContext(ctx, `SELECT coalesce((SELECT ts FROM message_log WHERE buffer_id=? AND flags&? !=0 ORDER BY ts DESC LIMIT 1),0)`,
		room, flagConversational).Scan(&at); err != nil {
		return 0, fmt.Errorf("find the newest message of conversation %d: %w", room, err)
	}
	return at, nil
}

// Oldest returns when the oldest message of a network was sent, or 0.
func (r *Reader) Oldest(ctx context.Context, network domain.NetworkID) (domain.UnixMilli, error) {
	var at domain.UnixMilli
	if err := r.db.QueryRowContext(ctx, `SELECT coalesce(min((SELECT ts FROM message_log WHERE buffer_id=b.id ORDER BY ts LIMIT 1)),0) FROM buffers b WHERE b.network_id=?`, network).Scan(&at); err != nil {
		return 0, fmt.Errorf("find the oldest message of network %d: %w", network, err)
	}
	return at, nil
}

type LateConfirmation struct {
	Message domain.MessageID
	Draft   Draft
}

type savedCopy struct {
	message domain.Message
	said    wording
	taken   bool
}

// Late sorts out which of the messages that soju holds for a conversation
// never arrived here, and which confirm one that was saved without an answer.
// The drafts have to hold every message of soju between their first and last
// time. Equal messages are counted, so one that was said twice and saved once
// is still missing once.
func (r *Reader) Late(ctx context.Context, room domain.Buffer, drafts []Draft) (missing []Draft, confirmed []LateConfirmation, err error) {
	if len(drafts) == 0 {
		return nil, nil, nil
	}
	from, to := drafts[0].Time, drafts[0].Time
	for _, draft := range drafts {
		from, to = min(from, draft.Time), max(to, draft.Time)
	}
	from, to = wholeSecond(from)-confirmWithin, to+confirmWithin
	saved, err := queryMessages(ctx, r.db, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.ts BETWEEN ? AND ? AND m.flags&?=?`, room.ID, from, to, flagConversational|flagRefused, flagConversational)
	if err != nil {
		return nil, nil, err
	}
	if room.Kind == domain.BufferQuery {
		notices, err := r.noticesOf(ctx, room, from, to)
		if err != nil {
			return nil, nil, err
		}
		saved = append(saved, notices...)
	}
	slices.SortFunc(saved, func(a, b domain.Message) int { return cmp.Compare(a.ID, b.ID) })
	said := make(map[wording][]*savedCopy, len(saved))
	for _, message := range saved {
		one := &savedCopy{message: message, said: wordingOf(message)}
		said[one.said] = append(said[one.said], one)
	}
	found := make([]*savedCopy, len(drafts))
	for _, same := range []func(Draft, domain.Message) bool{sameID, sameMoment, sameSecond, answers} {
		for i, draft := range drafts {
			if found[i] != nil {
				continue
			}
			words := wording{kind: draft.Kind, nick: domain.Fold(draft.Nick), text: draft.Text}
			at := slices.IndexFunc(said[words], func(one *savedCopy) bool { return !one.taken && same(draft, one.message) })
			if at >= 0 {
				found[i] = said[words][at]
				found[i].taken = true
			}
		}
	}
	for i, draft := range drafts {
		switch one := found[i]; {
		case one == nil:
			missing = append(missing, draft)
		case one.message.Unconfirmed:
			confirmed = append(confirmed, LateConfirmation{Message: one.message.ID, Draft: draft})
		}
	}
	return missing, confirmed, nil
}

func sameID(draft Draft, saved domain.Message) bool {
	return draft.MsgID != "" && draft.MsgID == saved.MsgID
}

func sameMoment(draft Draft, saved domain.Message) bool {
	return !saved.Unconfirmed && draft.Time == heardAt(saved) && !differentIDs(draft, saved)
}

func sameSecond(draft Draft, saved domain.Message) bool {
	return !saved.Unconfirmed && draft.Time%1000 == 0 && draft.Time == wholeSecond(heardAt(saved)) && !differentIDs(draft, saved)
}

// heardAt is the time that soju has for a message.
func heardAt(saved domain.Message) domain.UnixMilli { return cmp.Or(saved.Echoed.At, saved.Time) }

func answers(draft Draft, saved domain.Message) bool {
	return saved.Unconfirmed && max(draft.Time-saved.Time, saved.Time-draft.Time) <= confirmWithin
}

func differentIDs(draft Draft, saved domain.Message) bool {
	return draft.MsgID != "" && saved.MsgID != "" && draft.MsgID != saved.MsgID
}

func (r *Reader) noticesOf(ctx context.Context, room domain.Buffer, from, to domain.UnixMilli) ([]domain.Message, error) {
	aside, err := queryMessages(ctx, r.db, messageSelect+messageFrom+` WHERE m.buffer_id=(SELECT id FROM buffers WHERE network_id=? AND kind=?) AND m.ts BETWEEN ? AND ? AND `+messageKind+`=?`,
		room.Network, string(domain.BufferServer), from, to, string(domain.KindNotice))
	if err != nil {
		return nil, err
	}
	folded := domain.Fold(room.Name)
	var notices []domain.Message
	for _, m := range aside {
		if domain.Fold(noticeWith(&m)) == folded {
			notices = append(notices, m)
		}
	}
	return notices, nil
}
