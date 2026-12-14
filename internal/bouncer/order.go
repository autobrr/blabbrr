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

func (b *Bouncer) OrderBuffers(ctx context.Context, id domain.BufferID, order domain.BuffersOrdered) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		if err := b.store.OrderBuffers(ctx, id, order); err != nil {
			if errors.Is(err, history.ErrNotFound) {
				return struct{}{}, fmt.Errorf("%w: the conversation list changed. Try moving it again", ErrInvalid)
			}
			return struct{}{}, err
		}
		b.hub.Publish(order)
		return struct{}{}, nil
	})
	return err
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
