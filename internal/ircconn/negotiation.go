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
	// combined holds each request line of more than one name that the
	// server has not answered yet.
	combined [][]string
	asked    bool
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
		if g.inspect(string(line)) {
			g.ready = append(append(g.ready, line...), '\n')
		}
	}
	if len(g.unread) > maxWatched {
		g.watching = false
	}
	return err
}

// inspect reports whether the library should read the line. It stops
// watching once the server has answered every combined request, or has shown
// that it will register without capabilities.
func (g *capabilityGate) inspect(line string) bool {
	message, err := ircmsg.ParseLine(line)
	if err != nil {
		return true
	}
	switch message.Command {
	case "CAP":
		if len(message.Params) < 3 {
			return true
		}
		switch strings.ToUpper(message.Params[1]) {
		case "LS":
			g.listing(message.Params)
		case "ACK":
			g.answered(message.Params[len(message.Params)-1])
		case "NAK":
			if names := g.answered(message.Params[len(message.Params)-1]); names != nil {
				// A server may refuse a request as a whole. Ask for each
				// name alone so it enables the ones it can, as it would for
				// the library's own requests.
				g.send(alone(names))
				return false
			}
		}
	case ircevent.ERR_UNKNOWNCOMMAND:
		if len(message.Params) > 1 && strings.EqualFold(message.Params[1], "CAP") {
			g.watching = false
		}
	case ircevent.ERR_NOTREGISTERED, ircevent.RPL_WELCOME:
		g.watching = false
	}
	return true
}

func (g *capabilityGate) listing(params []string) {
	if g.asked {
		return
	}
	for token := range strings.FieldsSeq(params[len(params)-1]) {
		name, _, _ := strings.Cut(token, "=")
		g.listed = append(g.listed, name)
	}
	if len(params) > 3 && params[2] == "*" {
		return
	}
	g.asked = true
	g.request()
}

// answered takes a combined request off the pending list and returns its
// names, or nil when the answer is not for a combined request.
func (g *capabilityGate) answered(list string) []string {
	names := strings.Fields(list)
	for i, request := range g.combined {
		if slices.Equal(slices.Sorted(slices.Values(request)), slices.Sorted(slices.Values(names))) {
			g.combined = slices.Delete(g.combined, i, i+1)
			if len(g.combined) == 0 {
				g.watching = false
			}
			return request
		}
	}
	return nil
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
	groups := requestGroups(listed)
	for _, group := range groups {
		if len(group) > 1 {
			g.combined = append(g.combined, group)
		}
	}
	g.watching = len(g.combined) > 0
	g.send(groups)
}

// send writes one request line per group.
func (g *capabilityGate) send(groups [][]string) {
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	for _, group := range groups {
		if _, err := g.Conn.Write([]byte("CAP REQ :" + strings.Join(group, " ") + "\r\n")); err != nil {
			// The library would wait for answers to requests that never
			// left. Closing ends its handshake now instead of at its timeout.
			_ = g.Close()
			return
		}
	}
}

func alone(names []string) [][]string {
	groups := make([][]string, 0, len(names))
	for _, name := range names {
		groups = append(groups, []string{name})
	}
	return groups
}

// requestGroups packs names into as few request lines as fit.
func requestGroups(names []string) [][]string {
	var groups [][]string
	size := 0
	for _, name := range names {
		if len(groups) == 0 || size+1+len(name) > maxRequested {
			groups = append(groups, nil)
			size = -1
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], name)
		size += 1 + len(name)
	}
	return groups
}
