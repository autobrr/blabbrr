package ircconn

import (
	"bytes"
	"net"
	"slices"
	"strings"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	// maxRequested bounds the capability names in one request line, so that the
	// server's ACK, with its name and the nick in front, still fits in 512
	// bytes. The library reads only single-line ACK replies.
	maxRequested = 400
	// maxWatched bounds how much of an unfinished line the gate holds while it
	// waits for the server's capability list.
	maxWatched = 64 << 10
)

// capabilityGate makes the handshake of the IRC library ask what the server
// supports before it requests anything.
//
// The library sends CAP LS, then one CAP REQ line per capability, then NICK
// and USER, all before it reads a reply. A server without capability
// negotiation reads each CAP line as an unknown command, and some of them slow
// a client down for every unknown command before registration until it times
// out. The gate drops the library's blind requests. Once the server has listed
// its capabilities, it requests the listed ones in as few lines as fit and
// tells the library that the server refused the rest. A server without
// capability support sees one line it does not know before NICK and USER.
//
// The library expects an answer for every capability it asked for, so the
// refusal it reads for an unlisted one comes from the gate, not the server.
type capabilityGate struct {
	net.Conn
	wanted []string

	writeMu guard.Mutex
	// blind is true until the library sends NICK. Its CAP REQ lines until
	// then are the blind ones.
	blind   bool
	partial []byte

	// The library reads from one goroutine, so the read side needs no lock.
	watching bool
	unread   []byte
	ready    []byte
	listed   []string
	// failed is the read error to report once the lines before it are out.
	failed error
}

func gateCapabilities(transport net.Conn, wanted []string) net.Conn {
	if len(wanted) == 0 {
		return transport
	}
	return &capabilityGate{Conn: transport, wanted: slices.Clone(wanted), blind: true, watching: true}
}

func (g *capabilityGate) Write(b []byte) (int, error) {
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	if !g.blind {
		return g.Conn.Write(b)
	}
	g.partial = append(g.partial, b...)
	var out []byte
	for g.blind {
		line, rest, complete := bytes.Cut(g.partial, []byte("\n"))
		if !complete {
			break
		}
		g.partial = rest
		message, err := ircmsg.ParseLine(string(line))
		if err == nil && message.Command == "CAP" && len(message.Params) > 0 && strings.EqualFold(message.Params[0], "REQ") {
			continue
		}
		if err == nil && message.Command == "NICK" {
			g.blind = false
		}
		out = append(append(out, line...), '\n')
	}
	if !g.blind {
		out = append(out, g.partial...)
		g.partial = nil
	}
	if len(out) > 0 {
		if _, err := g.Conn.Write(out); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

func (g *capabilityGate) Read(p []byte) (int, error) {
	for len(g.ready) == 0 {
		if !g.watching {
			if len(g.unread) > 0 {
				g.ready, g.unread = g.unread, nil
				break
			}
			if err := g.failed; err != nil {
				g.failed = nil
				return 0, err
			}
			return g.Conn.Read(p)
		}
		if err := g.receive(); err != nil {
			// The connection is ending. Hand over what arrived first.
			g.watching, g.failed = false, err
		}
	}
	n := copy(p, g.ready)
	g.ready = g.ready[n:]
	if len(g.ready) == 0 {
		g.ready = nil
	}
	return n, nil
}

func (g *capabilityGate) receive() error {
	buffer := make([]byte, 4096)
	n, err := g.Conn.Read(buffer)
	g.unread = append(g.unread, buffer[:n]...)
	for g.watching {
		line, rest, complete := bytes.Cut(g.unread, []byte("\n"))
		if !complete {
			break
		}
		g.unread = rest
		g.ready = append(append(g.ready, line...), '\n')
		g.inspect(string(line))
	}
	if len(g.unread) > maxWatched {
		g.watching = false
	}
	return err
}

// inspect stops watching once the server has listed its capabilities or has
// shown that it will register without them.
func (g *capabilityGate) inspect(line string) {
	message, err := ircmsg.ParseLine(line)
	if err != nil {
		return
	}
	switch message.Command {
	case "CAP":
		if len(message.Params) < 3 || !strings.EqualFold(message.Params[1], "LS") {
			return
		}
		for token := range strings.FieldsSeq(message.Params[len(message.Params)-1]) {
			name, _, _ := strings.Cut(token, "=")
			g.listed = append(g.listed, name)
		}
		if len(message.Params) > 3 && message.Params[2] == "*" {
			return
		}
		g.watching = false
		g.request()
	case ircevent.ERR_UNKNOWNCOMMAND:
		if len(message.Params) > 1 && strings.EqualFold(message.Params[1], "CAP") {
			g.watching = false
		}
	case ircevent.ERR_NOTREGISTERED, ircevent.RPL_WELCOME:
		g.watching = false
	}
}

func (g *capabilityGate) request() {
	var listed, missing []string
	for _, name := range g.wanted {
		if slices.Contains(g.listed, name) {
			listed = append(listed, name)
		} else {
			missing = append(missing, name)
		}
	}
	g.listed = nil
	if len(missing) > 0 {
		g.ready = append(g.ready, "CAP * NAK :"+strings.Join(missing, " ")+"\r\n"...)
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	for _, line := range requestLines(listed) {
		if _, err := g.Conn.Write([]byte(line)); err != nil {
			// The library would wait for answers to requests that never
			// left. Closing ends its handshake now instead of at its timeout.
			_ = g.Conn.Close()
			return
		}
	}
}

func requestLines(names []string) []string {
	const prefix = "CAP REQ :"
	var lines []string
	var line strings.Builder
	for _, name := range names {
		if line.Len() > 0 && line.Len()+1+len(name) > maxRequested {
			lines = append(lines, prefix+line.String()+"\r\n")
			line.Reset()
		}
		if line.Len() > 0 {
			line.WriteByte(' ')
		}
		line.WriteString(name)
	}
	if line.Len() > 0 {
		lines = append(lines, prefix+line.String()+"\r\n")
	}
	return lines
}
