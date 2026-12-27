package ircconn

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"slices"

	"github.com/ergochat/irc-go/ircmsg"
)

type saving struct {
	finished chan struct{}
	queued   chan struct{}
	kept     bool
	echoed   bool
}

func newSaving() *saving {
	return &saving{finished: make(chan struct{}), queued: make(chan struct{})}
}

func (l *saving) enter() { close(l.queued) }

func (l *saving) finish(kept bool) {
	l.kept = kept
	close(l.finished)
}

func (l *saving) stored() bool {
	select {
	case <-l.finished:
		return l.kept
	default:
		return false
	}
}

type unsaved map[*saving]struct{}

func (s *Session) sending() (own *saving, sent func(kept bool)) {
	own = newSaving()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unsaved == nil {
		s.unsaved = make(unsaved)
	}
	s.unsaved[own] = struct{}{}
	return own, func(kept bool) {
		s.mu.Lock()
		delete(s.unsaved, own)
		s.mu.Unlock()
		own.finish(kept)
	}
}

// CaughtUp waits until every line that the server sent before this call has
// reached the sink, and every message sent before it has been saved. It fails
// with ErrOffline when the connection of that generation is gone.
func (s *Session) CaughtUp(ctx context.Context, generation uint64) error {
	if err := s.awaitPong(ctx, generation); err != nil {
		return err
	}
	s.mu.Lock()
	messages := slices.Collect(maps.Keys(s.unsaved))
	s.mu.Unlock()
	for _, own := range messages {
		select {
		case <-own.finished:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	return s.still(generation)
}

// Heard is CaughtUp without the wait for messages to be saved. Those that the
// server had received before this call are on their way to the sink.
func (s *Session) Heard(ctx context.Context, generation uint64) error {
	if err := s.awaitPong(ctx, generation); err != nil {
		return err
	}
	s.mu.Lock()
	messages := slices.DeleteFunc(slices.Collect(maps.Keys(s.unsaved)), func(own *saving) bool { return !own.echoed })
	s.mu.Unlock()
	for _, own := range messages {
		select {
		case <-own.queued:
		case <-own.finished:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	return s.still(generation)
}

func (s *Session) still(generation uint64) error {
	if s.Generation() != generation {
		return ErrOffline
	}
	return nil
}

func (s *Session) awaitPong(ctx context.Context, generation uint64) error {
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
		return nil
	case <-waiting.Done():
		return context.Cause(waiting)
	case <-s.done:
		return ErrOffline
	}
}
