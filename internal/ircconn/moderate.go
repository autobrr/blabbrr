package ircconn

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/moderation"
)

type waiter struct {
	step   moderation.Step
	answer chan error
}

func (s *Session) Moderate(ctx context.Context, channel string, action moderation.Action) error {
	seen, _ := s.TopicSealed(channel)
	return s.ModerateAfter(ctx, channel, action, seen)
}

func (s *Session) ModerateAfter(ctx context.Context, channel string, action moderation.Action, seen TopicState) error {
	if !s.online() {
		return ErrOffline
	}
	steps, err := s.server().Plan(s.seat(channel, action.Nick), action)
	if err != nil {
		return err
	}
	var (
		allowed func() bool
		sent    func()
	)
	if action.Kind == moderation.Topic && strings.TrimSpace(action.Text) != "" {
		allowed = s.topicAllowed(channel, seen)
		if seen.Encrypts {
			sent = func() {
				if folded := domain.Fold(channel); s.ciphers.topics[folded] != action.Text {
					s.ciphers.sent[folded] = action.Text
				}
			}
		}
	}
	for _, step := range steps {
		if err := s.perform(ctx, step, allowed, sent); err != nil {
			return err
		}
	}
	if action.Kind == moderation.Key && len(steps) > 0 {
		s.rekey(channel, action)
	}
	return nil
}

func (s *Session) rekey(channel string, action moderation.Action) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index := slices.IndexFunc(s.channels, named(channel)); index >= 0 {
		s.channels[index].Key = moderation.KeyAfter(action)
	}
}

type reader struct {
	reading  *moderation.Reading
	finished chan struct{}
	offline  bool
}

func (s *Session) Settings(ctx context.Context, channel string) (moderation.Settings, error) {
	if !s.online() {
		return moderation.Settings{}, ErrOffline
	}
	reading, err := s.server().Read(s.seat(channel, ""))
	if err != nil {
		return moderation.Settings{}, err
	}
	pending := &reader{reading: reading, finished: make(chan struct{})}
	s.mu.Lock()
	s.readers = append(s.readers, pending)
	s.mu.Unlock()
	defer s.stopReading(pending)
	for _, ask := range reading.Asks() {
		if err := s.limiter.Wait(ctx); err != nil {
			return moderation.Settings{}, fmt.Errorf("wait for send slot: %w", err)
		}
		if err := s.conn.Send(ask.Command, ask.Params...); err != nil {
			return moderation.Settings{}, fmt.Errorf("%w: %w", ErrOffline, err)
		}
	}
	timer := time.NewTimer(s.timing.AnswerWait)
	defer timer.Stop()
	select {
	case <-pending.finished:
	case <-timer.C:
	case <-ctx.Done():
		return moderation.Settings{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pending.offline {
		return moderation.Settings{}, ErrOffline
	}
	return reading.Settings(), nil
}

func (s *Session) stopReading(pending *reader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readers = slices.DeleteFunc(s.readers, func(each *reader) bool { return each == pending })
}

func (s *Session) Powers(channel string) []moderation.Kind {
	seat := s.seat(channel, "")
	if !seat.Joined || !s.online() {
		return nil
	}
	return s.server().Powers(seat.Me)
}

func (s *Session) AccountMasks() map[moderation.Kind]string {
	return s.server().AccountMasks()
}

func (s *Session) server() moderation.Server {
	return moderation.ServerFrom(s.conn.ISupport())
}

func (s *Session) seat(channel, nick string) moderation.Seat {
	seat := s.roster.Seat(channel, s.conn.CurrentNick(), nick)
	them := moderation.Person{Host: seat.Them.Host, Account: seat.Them.Account, Roles: seat.Them.Roles, Present: seat.Them.Present}
	return moderation.Seat{Channel: channel, Joined: seat.Joined, Me: seat.Me, Them: them}
}

func (s *Session) perform(ctx context.Context, step moderation.Step, allowed func() bool, sent func()) error {
	pending := &waiter{step: step, answer: make(chan error, 1)}
	s.mu.Lock()
	s.waiters = append(s.waiters, pending)
	s.mu.Unlock()
	defer s.forget(pending)
	if err := s.limiter.Wait(ctx); err != nil {
		return fmt.Errorf("wait for send slot: %w", err)
	}
	s.mu.Lock()
	if allowed != nil && !allowed() {
		s.mu.Unlock()
		return ErrTopicChanged
	}
	err := s.conn.Send(step.Command, step.Params...)
	if err == nil && sent != nil {
		sent()
	}
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	timer := time.NewTimer(s.timing.AnswerWait)
	defer timer.Stop()
	select {
	case err := <-pending.answer:
		return err
	case <-timer.C:
		return step.Unanswered()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) forget(pending *waiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiters = slices.DeleteFunc(s.waiters, func(each *waiter) bool { return each == pending })
}

func (s *Session) onAnswer(_ string, message ircmsg.Message, err error) {
	if err != nil {
		return
	}
	if !s.operatorReply(message) && !s.settlePending(message) {
		s.serverReply(message)
	}
}

func (s *Session) settlePending(message ircmsg.Message) bool {
	me := s.conn.CurrentNick()
	reply := moderation.Reply{Nick: message.Nick(), Command: message.Command, Params: message.Params}
	s.mu.Lock()
	defer s.mu.Unlock()
	handled := s.answerInquiriesLocked(message)
	for _, pending := range s.readers {
		if !pending.reading.Done() && pending.reading.Take(reply) {
			handled = true
			if pending.reading.Done() {
				close(pending.finished)
			}
		}
	}
	for index, pending := range s.waiters {
		if settled, refusal := pending.step.Settles(reply, me); settled {
			s.waiters = slices.Delete(s.waiters, index, index+1)
			settle(pending, refusal)
			return true
		}
	}
	if !handled {
		s.refuseMotdLocked(message)
	}
	return handled || !s.registered
}

func (s *Session) dropWaitersLocked() {
	for _, pending := range s.waiters {
		settle(pending, ErrOffline)
	}
	s.waiters = nil
	s.dropInquiriesLocked()
	for _, pending := range s.readers {
		if !pending.offline && !pending.reading.Done() {
			pending.offline = true
			close(pending.finished)
		}
	}
	s.readers = nil
}

func settle(pending *waiter, outcome error) {
	select {
	case pending.answer <- outcome:
	default:
	}
}
