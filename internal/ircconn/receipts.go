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
	return utterance{command: message.Command, nick: message.Nick(), target: message.Params[0], text: message.Params[1], second: sentAt(message).Unix()}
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
	said  []utterance
	since int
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
		for _, said := range held.said {
			r.expect(said)
		}
	}
	clear(r.held)
	r.lines, r.said = nil, utterance{}
}

func (r *receipts) ready(receipt delivered, saved bool) bool {
	held := r.held[receipt.chat]
	switch {
	case receipt.said == utterance{} && len(r.held) > 0:
		return false
	case !saved && held == nil:
		r.held[receipt.chat] = &heldBack{}
		return false
	case !saved:
		held.since = 0
		return false
	case held == nil:
		return true
	}
	if held.since++; held.since == sojuRepeats {
		delete(r.held, receipt.chat)
		return true
	}
	held.said = append(held.said, receipt.said)
	held.said = held.said[max(0, len(held.said)-sojuRepeats):]
	return false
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
	target := strings.TrimLeft(said.target, "~@%")
	if channel := strings.TrimLeft(target, s.Ranks()); domain.IsChannelName(channel) {
		target = channel
	}
	if domain.IsChannelName(target) || s.isSelf(said.nick) {
		return domain.Fold(target)
	}
	return domain.Fold(said.nick)
}

func (s *Session) told(message ircmsg.Message, line Line) {
	line.Repeated = s.config.Receipts && message.HasTag("batch")
	if s.config.Receipts && !line.Repeated {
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
	s.mu.Lock()
	current := s.registered && receipt.generation == s.generation
	ready := current && s.receipts.ready(receipt, saved)
	if !current && saved {
		s.receipts.expect(receipt.said)
	}
	s.mu.Unlock()
	if ready {
		_ = s.conn.Send("PONG", receipt.token)
	}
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
