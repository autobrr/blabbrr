package ircconn

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
	"unicode"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	ErrOperatorPrompt  = errors.New("use /oper and enter the password in the sign-in form")
	ErrOperatorInput   = errors.New("enter an operator name without spaces and a password that fit on one IRC line")
	ErrOperatorTLS     = errors.New("enable TLS on this IRC network before signing in as an operator")
	ErrOperatorPending = errors.New("an operator sign-in is already in progress")
)

func IsOperatorLine(line string) bool {
	for field := range strings.FieldsSeq(line) {
		if !strings.HasPrefix(field, "@") && !strings.HasPrefix(field, ":") {
			return strings.EqualFold(strings.TrimPrefix(field, "/"), "OPER")
		}
	}
	return false
}

func (s *Session) operatorTransportAllowed() bool {
	if s.transport == nil {
		return false
	}
	peer, ok := s.transport.RemoteAddr().(*net.TCPAddr)
	if !ok || peer == nil || peer.IP.To16() == nil {
		return false
	}
	return peer.IP.IsLoopback() || s.conn.UseTLS && s.conn.TLSConfig != nil && !s.conn.TLSConfig.InsecureSkipVerify
}

func (s *Session) SignInOperator(ctx context.Context, connection, name, password string) error {
	if name == "" || strings.HasPrefix(name, ":") || strings.ContainsFunc(name, unicode.IsSpace) ||
		strings.ContainsRune(name, '\x00') || password == "" || strings.ContainsAny(password, "\x00\r\n") {
		return ErrOperatorInput
	}
	if err := s.limiter.Wait(ctx); err != nil {
		return ErrOffline
	}
	s.mu.Lock()
	if connection == "" || connection != s.connection || !s.registered || ctx.Err() != nil {
		s.mu.Unlock()
		return ErrOffline
	}
	if s.operReply != nil {
		s.mu.Unlock()
		return ErrOperatorPending
	}
	if !s.operatorTransportAllowed() {
		s.mu.Unlock()
		return ErrOperatorTLS
	}
	if err := s.conn.Send("OPER", name, password); err != nil {
		s.mu.Unlock()
		if errors.Is(err, ircmsg.ErrorBodyTooLong) {
			return ErrOperatorInput
		}
		return ErrOffline
	}
	reply := make(chan error, 1)
	s.operReply = reply
	s.mu.Unlock()

	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.timing.AnswerWait):
		return ErrUnanswered
	}
}

func (s *Session) finishOperLocked(err error) {
	select {
	case s.operReply <- err:
	default:
	}
	s.operReply = nil
}

func operatorMode(m ircmsg.Message) (granted, known bool) {
	if len(m.Params) < 2 || domain.IsChannelName(m.Params[0]) {
		return false, false
	}
	known = m.Command == "221"
	adding := true
	for _, mode := range m.Params[1] {
		switch mode {
		case '+', '-':
			adding = mode == '+'
		case 'o':
			granted, known = adding, true
		}
	}
	return granted, known
}

func (s *Session) operatorReply(m ircmsg.Message) bool {
	if len(m.Params) == 0 || m.HasTag("batch") || m.HasTag("label") {
		return false
	}
	var granted, refused bool
	switch m.Command {
	case "381":
		granted = true
	case "464", "491":
		refused = true
	case "421", "461":
		if len(m.Params) < 2 || !strings.EqualFold(m.Params[1], "OPER") {
			return false
		}
		refused = true
	case "FAIL":
		if !strings.EqualFold(m.Params[0], "OPER") {
			return false
		}
		refused = true
	case "MODE", "221":
		var known bool
		if granted, known = operatorMode(m); !known {
			return false
		}
	default:
		return false
	}
	if m.Command != "MODE" && strings.ContainsAny(m.Source, "!@") {
		return false
	}
	if m.Command != "FAIL" && !s.isSelf(m.Params[0]) {
		return false
	}
	s.mu.Lock()
	if !s.registered {
		s.mu.Unlock()
		return false
	}
	if refused {
		pending := s.operReply != nil
		s.finishOperLocked(RefusedError{Target: "OPER", Reason: "The server rejected IRC operator sign-in."})
		s.mu.Unlock()
		return pending || m.Command == "FAIL"
	}
	changed := s.operator != granted && s.connection != ""
	s.operator = granted
	if m.Command == "381" {
		s.finishOperLocked(nil)
	}
	s.mu.Unlock()
	if changed {
		s.report(domain.PhaseReady, "")
	}
	return m.Command == "381"
}
