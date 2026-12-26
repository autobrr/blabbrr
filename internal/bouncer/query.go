package bouncer

import (
	"context"

	"github.com/s0up4200/blabbrr/internal/domain"
)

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

// uses reports whether a chat was active since blabbrr started and is still
// open.
func (n *network) uses(name string) bool {
	_, open := n.buffers[domain.Fold(name)]
	return open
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

// close hides a private chat. Run it on the bouncer queue.
func (b *Bouncer) close(ctx context.Context, running *network, room domain.Buffer) error {
	closed, err := b.store.CloseQuery(ctx, room.ID)
	if err != nil {
		return err
	}
	delete(running.buffers, domain.Fold(room.Name))
	b.hub.Publish(domain.BufferChanged{Buffer: closed}, domain.ReadChanged{State: domain.ReadState{Buffer: room.ID, ReadVersion: closed.ReadVersion, ReadUpTo: closed.ReadUpTo}})
	return nil
}
