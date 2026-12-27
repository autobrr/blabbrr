package bouncer

import (
	"context"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const maxClosedChats = 200

func (b *Bouncer) openQuery(ctx context.Context, id domain.NetworkID, nick string) (domain.BufferID, error) {
	return perform(ctx, b, func(ctx context.Context) (domain.BufferID, error) {
		running, err := b.running(id)
		if err != nil {
			return 0, err
		}
		room, _, _, err := b.bufferFor(ctx, running, nick, nil)
		return room, err
	})
}

func (b *Bouncer) queryOpen(ctx context.Context, running *network, nick string) (bool, error) {
	folded := domain.Fold(nick)
	if _, cached := running.buffers[folded]; cached {
		return true, nil
	}
	id, open, err := b.reader.OpenQuery(ctx, running.id, nick)
	if open {
		running.buffers[folded] = id
	}
	return open, err
}

func (b *Bouncer) closeQuery(ctx context.Context, room domain.Buffer) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(room.Network)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, b.close(ctx, running, room)
	})
	return err
}

func (b *Bouncer) CloseChats(ctx context.Context, wanted []domain.ChatState) ([]domain.ChatClosed, error) {
	if len(wanted) == 0 || len(wanted) > maxClosedChats {
		return nil, fmt.Errorf("%w: choose between 1 and %d private chats", ErrInvalid, maxClosedChats)
	}
	seen := make(map[domain.BufferID]bool, len(wanted))
	for _, chat := range wanted {
		if chat.ID <= 0 || seen[chat.ID] {
			return nil, fmt.Errorf("%w: name each private chat once", ErrInvalid)
		}
		seen[chat.ID] = true
	}
	return perform(ctx, b, func(queue context.Context) ([]domain.ChatClosed, error) {
		outcomes, closed, err := b.store.CloseUnchanged(ctx, wanted)
		if err != nil || len(closed) == 0 {
			return outcomes, err
		}
		events := make([]domain.Event, 0, 2*len(closed))
		b.place(queue, closed)
		for _, room := range closed {
			if running, err := b.running(room.Network); err == nil {
				delete(running.buffers, domain.Fold(room.Name))
			}
			events = append(events, domain.BufferChanged{Buffer: room}, closedRead(room))
		}
		b.hub.Publish(events...)
		return outcomes, nil
	})
}

// close hides a private chat. Run it on the bouncer queue.
func (b *Bouncer) close(ctx context.Context, running *network, room domain.Buffer) error {
	closed, err := b.store.CloseQuery(ctx, room.ID)
	if err != nil {
		return err
	}
	delete(running.buffers, domain.Fold(room.Name))
	b.publishRoom(ctx, closed)
	b.hub.Publish(closedRead(closed))
	return nil
}

func closedRead(room domain.Buffer) domain.ReadChanged {
	return domain.ReadChanged{State: domain.ReadState{Buffer: room.ID, ReadVersion: room.ReadVersion, ReadUpTo: room.ReadUpTo}}
}
