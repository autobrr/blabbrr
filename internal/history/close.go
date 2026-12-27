package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Store) CloseUnchanged(ctx context.Context, wanted []domain.ChatState) ([]domain.ChatClosed, []domain.Buffer, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin closing private chats: %w", err)
	}
	defer rollback(tx)
	ids := make([]domain.BufferID, len(wanted))
	for index, chat := range wanted {
		ids[index] = chat.ID
	}
	current, err := roomsByID(ctx, tx, ids)
	if err != nil {
		return nil, nil, err
	}
	outcomes := make([]domain.ChatClosed, len(wanted))
	var closing []domain.BufferID
	for index, chat := range wanted {
		room, known := current[chat.ID]
		outcome := domain.CloseDone
		switch {
		case !known || room.Kind != domain.BufferQuery:
			outcome = domain.CloseInvalid
		case room.Closed || room.ChatState() != chat:
			outcome = domain.CloseChanged
		default:
			done, err := closeOne(ctx, tx, chat.ID)
			if err != nil {
				return nil, nil, err
			}
			if !done {
				outcome = domain.CloseFailed
				break
			}
			closing = append(closing, chat.ID)
		}
		outcomes[index] = domain.ChatClosed{ID: chat.ID, Outcome: outcome}
	}
	after, err := roomsByID(ctx, tx, closing)
	if err != nil {
		return nil, nil, err
	}
	closed := make([]domain.Buffer, len(closing))
	for index, id := range closing {
		closed[index] = after[id]
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit closing private chats: %w", err)
	}
	return outcomes, closed, nil
}

func closeOne(ctx context.Context, tx *sql.Tx, id domain.BufferID) (bool, error) {
	if _, err := tx.ExecContext(ctx, `SAVEPOINT close_chat`); err != nil {
		return false, fmt.Errorf("prepare closing private chat %d: %w", id, err)
	}
	if _, cause := tx.ExecContext(ctx, closeQuery, id); cause != nil {
		if _, err := tx.ExecContext(ctx, `ROLLBACK TO close_chat; RELEASE close_chat`); err != nil {
			return false, fmt.Errorf("close private chat %d: %w", id, errors.Join(cause, err))
		}
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `RELEASE close_chat`); err != nil {
		return false, fmt.Errorf("close private chat %d: %w", id, err)
	}
	return true, nil
}

func roomsByID(ctx context.Context, tx *sql.Tx, ids []domain.BufferID) (map[domain.BufferID]domain.Buffer, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("list private chats: %w", err)
	}
	rooms, err := listBuffers(ctx, tx, ` WHERE b.id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	found := make(map[domain.BufferID]domain.Buffer, len(rooms))
	for _, room := range rooms {
		found[room.ID] = room
	}
	return found, nil
}
