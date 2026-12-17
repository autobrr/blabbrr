package ircconn

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var ErrRefused = errors.New("ircconn: the server refused the message")

type RefusedError struct {
	Target string
	Reason string
}

func (e RefusedError) Error() string {
	if e.Reason == "" {
		return ErrRefused.Error()
	}
	return ErrRefused.Error() + ": " + e.Reason
}

func (e RefusedError) Unwrap() error { return ErrRefused }

func (e RefusedError) Line() Line {
	return errorLine(e.Target, e.Reason)
}

func errorLine(target, text string) Line {
	line := Line{Kind: domain.KindError, Text: text, Time: time.Now()}
	if domain.IsChannelName(target) {
		line.Target = target
	} else {
		line.Text = target + ": " + text
	}
	return line
}

const (
	echoCap    = "echo-message"
	labelCap   = "labeled-response"
	batchCap   = "batch"
	tagsCap    = "message-tags"
	replyTag   = "+reply"
	draftReply = "+draft/reply"
	echoMemory = 2 * time.Minute
)

type receipt struct {
	echo     *ircmsg.Message
	refused  bool
	reason   string
	answered bool
}

type awaited struct {
	command string
	target  string
	payload string
	sent    time.Time
	waiting bool
	hidden  bool
	private bool
	result  chan receipt
}

func (s *Session) negotiated(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, acknowledged := s.caps[name]
	return acknowledged
}

func (s *Session) expect(entry *awaited) *awaited {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expectLocked(entry)
	return entry
}

func (s *Session) expectLocked(entry *awaited) {
	entry.target, entry.sent, entry.waiting = domain.Fold(entry.target), time.Now(), true
	forgotten := entry.sent.Add(-echoMemory)
	// Only the finite set of sign-in messages survives ordinary echo expiry.
	// Disconnect clears them. Raw commands keep the normal two-minute window.
	s.awaited = slices.DeleteFunc(s.awaited, func(old *awaited) bool { return !old.private && old.sent.Before(forgotten) })
	s.awaited = append(s.awaited, entry)
}

func (s *Session) unexpect(entries ...*awaited) {
	s.mu.Lock()
	s.awaited = slices.DeleteFunc(s.awaited, func(old *awaited) bool { return slices.Contains(entries, old) })
	s.mu.Unlock()
}

func (s *Session) answer(entry *awaited, got receipt) bool {
	s.mu.Lock()
	waiting := entry.waiting
	entry.waiting = false
	s.mu.Unlock()
	if !waiting || entry.result == nil {
		return false
	}
	select {
	case entry.result <- got:
	default:
	}
	return true
}

func (s *Session) claim(message ircmsg.Message) bool {
	if len(message.Params) < 2 || !s.isSelf(message.Nick()) {
		return false
	}
	target, payload := domain.Fold(message.Params[0]), message.Params[1]
	s.mu.Lock()
	index := s.claimedLocked(message.Command, target, payload)
	if index < 0 {
		s.mu.Unlock()
		return false
	}
	entry := s.awaited[index]
	// A server can rewrite an echo. Hiding that possible answer must not
	// consume the exact match if the original command arrives later.
	if entry.private && entry.payload != payload && Plain(entry.payload) != Plain(payload) {
		entry.waiting = false
		s.mu.Unlock()
		return true
	}
	s.awaited = slices.Delete(s.awaited, index, index+1)
	s.mu.Unlock()
	s.answer(entry, receipt{echo: &message, answered: true})
	return true
}

func (s *Session) claimedLocked(command, target, payload string) int {
	plain := Plain(payload)
	recent := time.Now().Add(-echoMemory)
	quiet, late, hidden := -1, -1, -1
	for index, entry := range s.awaited {
		if entry.command != command || entry.target != target {
			continue
		}
		same := entry.payload == payload || Plain(entry.payload) == plain
		switch {
		case same && entry.waiting && entry.result != nil:
			return index
		case same && entry.waiting && quiet < 0:
			quiet = index
		case same && !entry.waiting && late < 0:
			late = index
		case !same && entry.waiting && entry.hidden && hidden < 0 && entry.sent.After(recent):
			hidden = index
		}
	}
	for _, index := range []int{quiet, late, hidden} {
		if index >= 0 {
			return index
		}
	}
	return -1
}

func (s *Session) refusedAt(target string) []*awaited {
	folded := domain.Fold(target)
	s.mu.Lock()
	defer s.mu.Unlock()
	var unsure []*awaited
	s.awaited = slices.DeleteFunc(s.awaited, func(entry *awaited) bool {
		if entry.target != folded || !entry.waiting {
			return false
		}
		if entry.result != nil {
			unsure = append(unsure, entry)
		}
		if entry.private {
			entry.waiting = false
			return false
		}
		return entry.hidden
	})
	return unsure
}

func (s *Session) dropAwaitedLocked() []*awaited {
	dropped := s.awaited
	s.awaited = nil
	return dropped
}

func (s *Session) transmit(ctx context.Context, command, target, payload string, tags map[string]string, patience time.Duration, allowed func() bool) (receipt, error) {
	echoed := s.negotiated(echoCap)
	labeled := s.negotiated(labelCap) && s.negotiated(batchCap)
	submit := func(send func() error) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !allowed() {
			return ErrKeyChanged
		}
		return send()
	}
	if !echoed && !labeled {
		return receipt{}, submit(func() error { return s.conn.SendWithTags(tags, command, target, payload) })
	}
	entry := &awaited{command: command, target: target, payload: payload, waiting: true, result: make(chan receipt, 1)}
	if !labeled {
		s.expect(entry)
	}
	var delivered *awaited
	if echoed && s.isSelf(target) {
		delivered = s.expect(&awaited{command: command, target: target, payload: payload})
	}
	err := submit(func() error {
		if labeled {
			return s.conn.SendWithLabel(func(answer *ircevent.Batch) { s.onLabeled(entry, answer) }, tags, command, target, payload)
		}
		return s.conn.SendWithTags(tags, command, target, payload)
	})
	if err != nil {
		s.unexpect(entry, delivered)
		return receipt{}, err
	}
	if patience > 0 {
		timer := time.NewTimer(patience)
		defer timer.Stop()
		select {
		case got := <-entry.result:
			return got, nil
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	s.answer(entry, receipt{})
	return <-entry.result, nil
}

func (s *Session) onLabeled(entry *awaited, answer *ircevent.Batch) {
	if answer == nil {
		s.answer(entry, receipt{})
		return
	}
	var (
		got      receipt
		refusals []ircmsg.Message
		rest     []ircmsg.Message
	)
	for message := range flattened(answer) {
		switch {
		case message.Command == entry.command && s.isSelf(message.Nick()) && got.echo == nil:
			got.echo, got.answered = &message, true
		case message.Command == "ACK":
			got.answered = true
		case refuses(message):
			refusals = append(refusals, message)
		default:
			rest = append(rest, message)
		}
	}
	if got.echo == nil && len(refusals) > 0 {
		got.answered, got.refused = true, true
		got.reason = strings.TrimSpace(refusals[0].Params[len(refusals[0].Params)-1])
	}
	if s.answer(entry, got) && got.refused {
		refusals = refusals[1:]
	}
	for _, message := range append(rest, refusals...) {
		s.conn.HandleMessage(message)
	}
}

func flattened(answer *ircevent.Batch) func(yield func(ircmsg.Message) bool) {
	return func(yield func(ircmsg.Message) bool) {
		var walk func(*ircevent.Batch) bool
		walk = func(batch *ircevent.Batch) bool {
			if batch.Command != "BATCH" && !yield(batch.Message) {
				return false
			}
			for _, item := range batch.Items {
				if !walk(item) {
					return false
				}
			}
			return true
		}
		walk(answer)
	}
}

func refuses(message ircmsg.Message) bool {
	if len(message.Params) == 0 {
		return false
	}
	if message.Command == "FAIL" {
		return true
	}
	return len(message.Command) == 3 && (message.Command[0] == '4' || message.Command[0] == '5')
}

func (s *Session) whisper(target, text string) error {
	marks := statusPrefixes(s.conn.ISupport())
	text, keys, err := s.sealedFor(target, text)
	if err != nil {
		return err
	}
	var entries []*awaited
	if s.negotiated(echoCap) {
		for each := range strings.SplitSeq(target, ",") {
			entries = append(entries, s.expect(&awaited{command: "PRIVMSG", target: each, payload: text, hidden: true, private: true}))
		}
	}
	s.mu.Lock()
	err = ErrKeyChanged
	if s.sameKeysLocked(target, marks, keys) {
		err = s.conn.Privmsg(target, text)
	}
	s.mu.Unlock()
	if err != nil {
		s.unexpect(entries...)
	}
	return err
}

func (s *Session) expectRawLocked(message ircmsg.Message) {
	if message.Command == "MOTD" {
		target := s.topics.server
		if len(message.Params) > 0 {
			target = message.Params[0]
		}
		s.topics.requestMotd(domain.Fold(target))
		return
	}
	if _, enabled := s.caps[echoCap]; !enabled || len(message.Params) < 2 {
		return
	}
	if command := strings.ToUpper(message.Command); command == "PRIVMSG" || command == "NOTICE" {
		for target := range strings.SplitSeq(message.Params[0], ",") {
			s.expectLocked(&awaited{command: command, target: target, payload: message.Params[1], hidden: true})
		}
	}
}
