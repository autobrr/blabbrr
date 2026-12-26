package ircconn

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const sojuReceipt = "soju-msgid-"

type utterance struct {
	command, nick, target, text string
	second                      int64
}

func utteranceOf(message ircmsg.Message) utterance {
	return utterance{command: message.Command, nick: message.Nick(), target: domain.Fold(message.Params[0]), text: message.Params[1], second: sentAt(message).Unix()}
}

type delivered struct {
	said       utterance
	token      string
	generation uint64
	echoes     []<-chan struct{}
	heard      chan struct{}
}

type receipts struct {
	arrived chan delivered
	due     chan struct{}
	sending chan struct{}
	saved   []delivered
	unsent  []delivered
	said    utterance
	repeats []utterance
	echoes  []<-chan struct{}
	last    string
	heard   chan struct{}
}

func newReceipts() receipts {
	return receipts{arrived: make(chan delivered, 64), due: make(chan struct{}, 1), sending: make(chan struct{}, 1)}
}

func (r *receipts) echoed(saved <-chan struct{}) {
	r.echoes = slices.DeleteFunc(r.echoes, func(earlier <-chan struct{}) bool {
		select {
		case <-earlier:
			return true
		default:
			return false
		}
	})
	r.echoes = append(r.echoes, saved)
}

func (s *Session) answerPings() {
	s.conn.ClearCallback("PING")
	s.conn.AddCallback("PING", s.onPing)
	s.conn.AddCallback("PONG", s.onPong)
}

func (s *Session) onPing(message ircmsg.Message) {
	token := ""
	if len(message.Params) > 0 {
		token = message.Params[len(message.Params)-1]
	}
	if s.config.AfterSaved == nil || !strings.HasPrefix(token, sojuReceipt) {
		_ = s.conn.Send("PONG", token)
		return
	}
	s.mu.Lock()
	receipt := delivered{said: s.receipts.said, token: token, generation: s.generation, echoes: s.receipts.echoes}
	s.receipts.unsent = append(s.receipts.unsent, receipt)
	s.receipts.echoes, s.receipts.repeats = nil, nil
	s.mu.Unlock()
	select {
	case s.receipts.arrived <- receipt:
	case <-s.done:
	}
}

func (s *Session) confirmSaved() {
	for {
		select {
		case receipt := <-s.receipts.arrived:
			for _, saved := range receipt.echoes {
				select {
				case <-saved:
				case <-s.done:
					return
				}
			}
			s.config.AfterSaved(func() {
				if receipt.heard != nil {
					close(receipt.heard)
					return
				}
				s.mu.Lock()
				s.receipts.saved = append(s.receipts.saved, receipt)
				s.mu.Unlock()
				select {
				case s.receipts.due <- struct{}{}:
				default:
				}
			})
		case <-s.receipts.due:
			s.sendReceipts()
		case <-s.done:
			return
		}
	}
}

func (s *Session) sendReceipts() {
	select {
	case s.receipts.sending <- struct{}{}:
	case <-s.done:
		return
	}
	defer func() { <-s.receipts.sending }()
	s.mu.Lock()
	saved, generation := s.receipts.saved, s.generation
	s.receipts.saved = nil
	s.receipts.unsent = slices.DeleteFunc(s.receipts.unsent, func(unsent delivered) bool {
		return slices.ContainsFunc(saved, func(receipt delivered) bool { return receipt.token == unsent.token })
	})
	s.mu.Unlock()
	for _, receipt := range saved {
		if receipt.generation == generation {
			_ = s.conn.Send("PONG", receipt.token)
		}
	}
}

func (r *receipts) lost() {
	for _, receipt := range r.unsent {
		r.repeats = append(r.repeats, receipt.said)
	}
	r.unsent, r.saved = nil, nil
}

func (s *Session) alreadyHeard(message ircmsg.Message) bool {
	if s.config.AfterSaved == nil || len(message.Params) < 2 {
		return false
	}
	said := utteranceOf(message)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !message.HasTag("batch") {
		s.receipts.said = said
		return false
	}
	index := slices.Index(s.receipts.repeats, said)
	if index < 0 {
		return false
	}
	s.receipts.repeats = slices.Delete(s.receipts.repeats, index, index+1)
	return true
}

func (s *Session) HearOut(ctx context.Context) error {
	var asked uint64
	heard := make(chan struct{})
	for tick := time.Tick(10 * time.Millisecond); ; {
		s.mu.Lock()
		registered, connecting, generation := s.registered, s.caps != nil, s.generation
		s.mu.Unlock()
		switch {
		case asked == 0 && registered:
			asked = generation
			if err := s.askLast(heard); err != nil {
				return err
			}
		case asked != 0 && asked != generation, !registered && !connecting:
			return ErrOffline
		}
		select {
		case <-heard:
			return nil
		case <-tick:
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-s.done:
			return ErrOffline
		}
	}
}

func (s *Session) askLast(heard chan struct{}) error {
	token := rand.Text()
	s.mu.Lock()
	s.receipts.last, s.receipts.heard = token, heard
	s.mu.Unlock()
	if err := s.conn.Send("PING", token); err != nil {
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	return nil
}

func (s *Session) onPong(message ircmsg.Message) {
	s.mu.Lock()
	last := s.receipts.last != "" && len(message.Params) > 0 && message.Params[len(message.Params)-1] == s.receipts.last
	receipt := delivered{heard: s.receipts.heard, echoes: s.receipts.echoes}
	s.mu.Unlock()
	if !last {
		return
	}
	select {
	case s.receipts.arrived <- receipt:
	case <-s.ctx.Done():
	}
	<-s.ctx.Done()
}
