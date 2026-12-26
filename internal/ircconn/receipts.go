package ircconn

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	sojuReceipt = "soju-msgid-"
	sojuRepeats = 4000
)

type utterance struct {
	command, nick, target, text string
	second                      int64
}

func utteranceOf(message ircmsg.Message) utterance {
	return utterance{command: message.Command, nick: message.Nick(), target: domain.Fold(message.Params[0]), text: message.Params[1], second: sentAt(message).Unix()}
}

type delivered struct {
	said       utterance
	chat       string
	token      string
	generation uint64
	lines      []*saving
	heard      chan struct{}
}

type heldBack struct {
	receipts []delivered
	since    int
}

type receipts struct {
	arrived []delivered
	woken   chan struct{}
	lines   []*saving
	said    utterance
	held    map[string]*heldBack
	repeats []utterance
	last    string
	heard   chan struct{}
}

func newReceipts() receipts {
	return receipts{woken: make(chan struct{}, 1), held: make(map[string]*heldBack)}
}

func (r *receipts) await(line *saving) {
	r.lines = append(slices.DeleteFunc(r.lines, (*saving).stored), line)
}

func (r *receipts) arrive(receipt delivered) {
	receipt.lines, r.lines, r.said = r.lines, nil, utterance{}
	r.arrived = append(r.arrived, receipt)
	select {
	case r.woken <- struct{}{}:
	default:
	}
}

func (r *receipts) expect(said utterance) {
	if said != (utterance{}) {
		r.repeats = append(r.repeats, said)
	}
}

func (r *receipts) lost() {
	for _, held := range r.held {
		for _, receipt := range held.receipts {
			r.expect(receipt.said)
		}
	}
	clear(r.held)
	r.lines, r.said = nil, utterance{}
}

func (r *receipts) settle(receipt delivered, saved bool) []delivered {
	held := r.held[receipt.chat]
	switch {
	case receipt.said == utterance{} && len(r.held) > 0:
		return nil
	case !saved && held == nil:
		r.held[receipt.chat] = &heldBack{}
		return nil
	case !saved:
		held.since = 0
		return nil
	case held == nil:
		return []delivered{receipt}
	}
	held.receipts = append(held.receipts, receipt)
	if held.since++; held.since < sojuRepeats {
		return nil
	}
	delete(r.held, receipt.chat)
	return held.receipts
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
	if !s.config.Receipts || !strings.HasPrefix(token, sojuReceipt) {
		_ = s.conn.Send("PONG", token)
		return
	}
	s.mu.Lock()
	said := s.receipts.said
	s.mu.Unlock()
	chat := s.chatOf(said)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.receipts.repeats = nil
	s.receipts.arrive(delivered{said: said, chat: chat, token: token, generation: s.generation})
}

func (s *Session) chatOf(said utterance) string {
	name := strings.TrimLeft(said.target, "~&@%+")
	if domain.IsChannelName(name) || s.isSelf(said.nick) {
		return name
	}
	return domain.Fold(said.nick)
}

func (s *Session) told(message ircmsg.Message, line Line) {
	if s.config.Receipts && !message.HasTag("batch") {
		own := newSaving()
		line.Settled = own.finish
		s.mu.Lock()
		s.receipts.await(own)
		s.mu.Unlock()
	}
	s.sink.Line(line)
}

func (s *Session) confirmSaved() {
	for {
		s.mu.Lock()
		arrived := s.receipts.arrived
		s.receipts.arrived = nil
		s.mu.Unlock()
		for _, receipt := range arrived {
			saved := true
			for _, line := range receipt.lines {
				select {
				case <-line.finished:
					saved = saved && line.kept
				case <-s.ctx.Done():
					return
				}
			}
			s.confirm(receipt, saved)
		}
		if len(arrived) > 0 {
			continue
		}
		select {
		case <-s.receipts.woken:
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *Session) confirm(receipt delivered, saved bool) {
	if receipt.heard != nil {
		close(receipt.heard)
		return
	}
	ready := []delivered{receipt}
	s.mu.Lock()
	if s.currentLocked(receipt) {
		ready = s.receipts.settle(receipt, saved)
	} else if !saved {
		ready = nil
	}
	s.mu.Unlock()
	for _, receipt := range ready {
		s.mu.Lock()
		current := s.currentLocked(receipt)
		if !current {
			s.receipts.expect(receipt.said)
		}
		s.mu.Unlock()
		if current {
			_ = s.conn.Send("PONG", receipt.token)
		}
	}
}

func (s *Session) currentLocked(receipt delivered) bool {
	return s.registered && receipt.generation == s.generation
}

func (s *Session) alreadyHeard(message ircmsg.Message) bool {
	if !s.config.Receipts || len(message.Params) < 2 {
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
			go s.askLast(heard)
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

func (s *Session) askLast(heard chan struct{}) {
	token := rand.Text()
	s.mu.Lock()
	s.receipts.last, s.receipts.heard = token, heard
	s.mu.Unlock()
	_ = s.conn.Send("PING", token)
}

func (s *Session) onPong(message ircmsg.Message) {
	s.mu.Lock()
	last := s.receipts.last != "" && len(message.Params) > 0 && message.Params[len(message.Params)-1] == s.receipts.last
	if last {
		s.receipts.arrive(delivered{heard: s.receipts.heard})
	}
	s.mu.Unlock()
	if last {
		<-s.ctx.Done()
	}
}
