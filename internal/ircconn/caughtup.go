package ircconn

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"slices"

	"github.com/ergochat/irc-go/ircmsg"
)

type unsaved map[chan struct{}]struct{}

func (s *Session) sending() (saved chan struct{}, sent func()) {
	saved = make(chan struct{})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unsaved == nil {
		s.unsaved = make(unsaved)
	}
	s.unsaved[saved] = struct{}{}
	return saved, func() {
		s.mu.Lock()
		delete(s.unsaved, saved)
		s.mu.Unlock()
		close(saved)
	}
}

// CaughtUp waits until every line that the server sent before this call has
// reached the sink, and every message sent before it has been saved. It fails
// with ErrOffline when the connection of that generation is gone.
func (s *Session) CaughtUp(ctx context.Context, generation uint64) error {
	token := rand.Text()
	answer := &inquiry{finished: make(chan struct{}), take: func(message ircmsg.Message) bool {
		return message.Command == "PONG" && len(message.Params) > 0 && message.Params[len(message.Params)-1] == token
	}}
	s.mu.Lock()
	current := s.registered && s.generation == generation
	if current {
		s.inquiries = append(s.inquiries, answer)
	}
	s.mu.Unlock()
	if !current {
		return ErrOffline
	}
	defer s.endInquiry(answer)
	if err := s.conn.Send("PING", token); err != nil {
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	waiting, cancel := context.WithTimeoutCause(ctx, s.timing.Timeout, ErrOffline)
	defer cancel()
	select {
	case <-answer.finished:
	case <-waiting.Done():
		return context.Cause(waiting)
	case <-s.done:
		return ErrOffline
	}
	s.mu.Lock()
	messages := slices.Collect(maps.Keys(s.unsaved))
	s.mu.Unlock()
	for _, saved := range messages {
		select {
		case <-saved:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	if s.Generation() != generation {
		return ErrOffline
	}
	return nil
}
