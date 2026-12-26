package ircconn

import (
	"fmt"
	"strings"

	"github.com/ergochat/irc-go/ircmsg"
)

// onNickRefused ends a first connection whose nick the server does not take.
// The server would otherwise wait for another nick until it times out.
func (s *Session) onNickRefused(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	reason, style := Styled(strings.TrimSpace(message.Params[len(message.Params)-1]))
	reason, _ = shortened(reason, style, maxRefusalLength)
	s.mu.Lock()
	if s.registered || s.generation > 0 || s.transport == nil {
		s.mu.Unlock()
		return
	}
	s.nickProblem = fmt.Errorf("the server refused the nick %s: %s", message.Params[1], reason)
	transport := s.transport
	s.mu.Unlock()
	_ = transport.Close()
}

// connect makes the first connection, and says so when the nick is why it
// failed.
func (s *Session) connect() error {
	s.mu.Lock()
	s.nickProblem = nil
	s.mu.Unlock()
	err := s.conn.Connect()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && s.nickProblem != nil {
		return s.nickProblem
	}
	return err
}
