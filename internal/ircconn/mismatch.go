package ircconn

import (
	"crypto/tls"
	"errors"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"
)

var (
	errPlainPort = errors.New("the server does not use TLS on this port. Turn TLS off, or use the port for TLS, which is usually 6697")
	errSilent    = errors.New("the server closed the connection without an answer. If this port uses TLS, turn TLS on")
)

// noteAnswer remembers that the server speaks IRC on this port.
func (s *Session) noteAnswer(_ string, _ ircmsg.Message, err error) {
	if err == nil {
		s.answered.Store(true)
	}
}

// explainMismatch names a wrong TLS setting when that is the likely reason a
// first connection failed. A server that expects TLS closes a connection that
// starts with IRC, and says nothing.
func (s *Session) explainMismatch(err error) error {
	if _, plain := errors.AsType[tls.RecordHeaderError](err); plain && s.config.TLS {
		return errPlainPort
	}
	if !s.config.TLS && !s.answered.Load() && errors.Is(err, ircevent.ServerDisconnected) {
		return errSilent
	}
	return err
}
