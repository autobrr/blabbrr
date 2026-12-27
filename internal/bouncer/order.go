package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	conversationsChanged = "the conversation list changed. Try moving it again"
	nothingToReset       = "those conversations are no longer in the list, so there is nothing to put in order"
)

func (b *Bouncer) OrderBuffers(ctx context.Context, id domain.BufferID, order domain.BuffersOrdered) error {
	return b.arrange(ctx, fmt.Errorf("%w: %s", ErrInvalid, conversationsChanged), func(ctx context.Context) (history.Arrangement, error) {
		return b.store.OrderBuffers(ctx, id, order)
	})
}

func (b *Bouncer) MoveConversation(ctx context.Context, id domain.BufferID, move domain.ConversationMove) error {
	if !move.Valid() {
		return fmt.Errorf("%w: choose one place in the list that shows the conversation", ErrInvalid)
	}
	return b.arrange(ctx, fmt.Errorf("%w: %s", ErrRefused, conversationsChanged), func(ctx context.Context) (history.Arrangement, error) {
		return b.store.MoveConversation(ctx, id, move)
	})
}

func (b *Bouncer) ResetConversations(ctx context.Context, reset domain.ConversationReset) error {
	if !reset.Valid() {
		return fmt.Errorf("%w: choose the channels of one network or the direct messages", ErrInvalid)
	}
	return b.arrange(ctx, fmt.Errorf("%w: %s", ErrRefused, nothingToReset), func(ctx context.Context) (history.Arrangement, error) {
		return b.store.ResetConversations(ctx, reset)
	})
}

func (b *Bouncer) arrange(ctx context.Context, stale error, save func(context.Context) (history.Arrangement, error)) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		saved, err := save(ctx)
		if errors.Is(err, history.ErrNotFound) {
			return struct{}{}, stale
		}
		if err != nil {
			return struct{}{}, err
		}
		events := []domain.Event{saved.Order}
		for _, group := range saved.Groups {
			events = append(events, group)
		}
		b.hub.Publish(events...)
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) publishRooms(ctx context.Context, rooms ...domain.Buffer) {
	if len(rooms) == 0 {
		return
	}
	var known *domain.ConversationsOrdered
	if order, err := b.reader.ConversationOrder(ctx); err != nil {
		b.log.Warn().Err(err).Msg("could not read the order of new conversations; devices place them last until they reconnect")
	} else {
		known = &order
	}
	events := make([]domain.Event, 0, len(rooms))
	for _, room := range rooms {
		events = append(events, domain.BufferChanged{Buffer: room, Order: known})
		known = nil
	}
	b.hub.Publish(events...)
}

func (b *Bouncer) OrderNetworks(ctx context.Context, wanted []domain.NetworkID) ([]domain.NetworkID, error) {
	return perform(ctx, b, func(ctx context.Context) ([]domain.NetworkID, error) {
		b.mu.RLock()
		current := idsOf(b.orderedLocked())
		b.mu.RUnlock()
		next := arranged(current, wanted)
		if slices.Equal(next, current) {
			return next, nil
		}
		if err := b.store.OrderNetworks(ctx, next); err != nil {
			return nil, err
		}
		b.mu.Lock()
		for index, id := range next {
			b.networks[id].position = index + 1
		}
		b.mu.Unlock()
		b.hub.Publish(domain.NetworksOrdered{Networks: next})
		return next, nil
	})
}

func (b *Bouncer) orderedLocked() []*network {
	ordered := make([]*network, 0, len(b.networks))
	for _, running := range b.networks {
		ordered = append(ordered, running)
	}
	slices.SortFunc(ordered, func(left, right *network) int {
		return cmp.Or(cmp.Compare(left.position, right.position), cmp.Compare(left.id, right.id))
	})
	return ordered
}

func idsOf(networks []*network) []domain.NetworkID {
	ids := make([]domain.NetworkID, 0, len(networks))
	for _, running := range networks {
		ids = append(ids, running.id)
	}
	return ids
}

func arranged(current, wanted []domain.NetworkID) []domain.NetworkID {
	next := make([]domain.NetworkID, 0, len(current))
	for _, id := range wanted {
		if slices.Contains(current, id) && !slices.Contains(next, id) {
			next = append(next, id)
		}
	}
	for _, id := range current {
		if !slices.Contains(next, id) {
			next = append(next, id)
		}
	}
	return next
}
