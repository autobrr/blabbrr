package hub

import (
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

type Hub struct {
	mu          guard.Mutex
	subscribers map[*Subscription]struct{}
}

type Subscription struct {
	hub    *Hub
	events chan domain.Event
	lagged chan struct{}
	// wanted says which events the subscriber takes, or is nil for all.
	wanted func(domain.Event) bool
}

func New() *Hub {
	return &Hub{subscribers: make(map[*Subscription]struct{})}
}

func (h *Hub) Publish(events ...domain.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, event := range events {
		for subscriber := range h.subscribers {
			if subscriber.wanted != nil && !subscriber.wanted(event) {
				continue
			}
			select {
			case subscriber.events <- event:
			default:
				delete(h.subscribers, subscriber)
				close(subscriber.lagged)
			}
		}
	}
}

func (h *Hub) Subscribe(capacity int) *Subscription {
	return h.SubscribeTo(capacity, nil)
}

// SubscribeTo subscribes to the events wanted accepts. The others take no
// room in the subscriber's queue, so they cannot make it lag. Publish calls
// wanted while it holds the hub, so wanted must not publish or subscribe.
func (h *Hub) SubscribeTo(capacity int, wanted func(domain.Event) bool) *Subscription {
	subscription := &Subscription{
		hub:    h,
		events: make(chan domain.Event, max(capacity, 1)),
		lagged: make(chan struct{}),
		wanted: wanted,
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subscribers[subscription] = struct{}{}
	return subscription
}

func (s *Subscription) Events() <-chan domain.Event { return s.events }

func (s *Subscription) Lagged() <-chan struct{} { return s.lagged }

func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	delete(s.hub.subscribers, s)
}
