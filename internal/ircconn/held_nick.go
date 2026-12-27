package ircconn

import (
	"bufio"
	"net"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"
)

type heldNicksAsTaken struct {
	net.Conn
	lines   *bufio.Reader
	ready   []byte
	welcome bool
}

func reportHeldNicksAsTaken(transport net.Conn) net.Conn {
	return &heldNicksAsTaken{Conn: transport, lines: bufio.NewReader(transport)}
}

func (h *heldNicksAsTaken) Read(p []byte) (int, error) {
	if len(h.ready) == 0 {
		if h.welcome {
			return h.lines.Read(p)
		}
		line, err := h.lines.ReadSlice('\n')
		if len(line) == 0 {
			return 0, err
		}
		h.ready = h.translate(line)
	}
	n := copy(p, h.ready)
	h.ready = h.ready[n:]
	return n, nil
}

func (h *heldNicksAsTaken) translate(line []byte) []byte {
	message, err := ircmsg.ParseLine(string(line))
	if err != nil {
		return line
	}
	switch message.Command {
	case ircevent.RPL_WELCOME:
		h.welcome = true
	case ircevent.ERR_UNAVAILRESOURCE:
		message.Command = ircevent.ERR_NICKNAMEINUSE
		if taken, err := message.LineBytes(); err == nil {
			return taken
		}
	}
	return line
}
