package ircserver

import (
	"bufio"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"github.com/rs/zerolog"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	// maxLine is the longest line a client may send: tags of up to 4094
	// bytes, a space and a 512 byte message.
	maxLine = ircmsg.MaxlenTagsFromClient + 512
	// maxBody is the longest message after the tags.
	maxBody = 512
)

// caps is a set of negotiated capabilities.
type caps map[string]bool

// supportedCaps are the capabilities blabbrr offers a client, in the order
// CAP LS lists them. account-notify, away-notify and chghost pass on what
// the network reports about the people in the client's channels, and
// extended-join adds the account and real name to each JOIN.
var supportedCaps = []string{
	"account-notify", "account-tag", "away-notify", "batch", "cap-notify", "chghost",
	"draft/chathistory", "draft/event-playback", "draft/read-marker", "echo-message",
	"extended-join", "labeled-response", "message-tags", "multi-prefix", "sasl", "server-time",
	"soju.im/bouncer-networks", "soju.im/bouncer-networks-notify", "userhost-in-names",
}

// capValues are the values CAP LS 302 gives with a capability.
var capValues = map[string]string{"sasl": "PLAIN"}

var errLineTooLong = errors.New("ircserver: line too long")

// client is one connection. A reader takes lines in order, and a writer
// sends what waits in the outbox. When the outbox overflows the client is
// dropped, so a slow client never holds up the network or other clients.
type client struct {
	conn   net.Conn
	reader *bufio.Reader
	limits limits
	log    zerolog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	out    *outbox
	done   chan struct{}
	// lastRead is when the client last sent a line, in Unix nanoseconds.
	lastRead atomic.Int64
	// quitting is set once the closing ERROR line is queued.
	quitting atomic.Bool
	// ending orders the closing ERROR line before the end of the queue.
	ending guard.Mutex
	// batches counts the batches sent, for their references.
	batches atomic.Uint64

	mu   guard.Mutex
	caps caps
	nick string
}

func newClient(ctx context.Context, conn net.Conn, limits limits, log zerolog.Logger) *client {
	ctx, cancel := context.WithCancel(ctx)
	c := &client{
		conn:   conn,
		reader: bufio.NewReaderSize(conn, maxLine+2),
		limits: limits,
		log:    log,
		ctx:    ctx,
		cancel: cancel,
		out:    newOutbox(limits.queue),
		done:   make(chan struct{}),
		caps:   make(caps),
		nick:   "*",
	}
	c.lastRead.Store(time.Now().UnixNano())
	context.AfterFunc(ctx, func() { _ = conn.Close() })
	go c.write()
	return c
}

// close drops the connection once the queued lines are out or the write
// timeout passes.
func (c *client) close() {
	c.ending.Lock()
	c.out.end()
	c.ending.Unlock()
	select {
	case <-c.done:
	case <-time.After(c.limits.write):
	}
	c.cancel()
}

func (c *client) write() {
	defer close(c.done)
	var batch []byte
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.out.ready:
		}
		var ended bool
		batch, ended = c.out.take(batch)
		for piece := range slices.Chunk(batch, writeSize) {
			if err := c.conn.SetWriteDeadline(time.Now().Add(c.limits.write)); err != nil {
				c.cancel()
				return
			}
			if _, err := c.conn.Write(piece); err != nil {
				c.cancel()
				return
			}
		}
		if ended {
			c.cancel()
			return
		}
	}
}

// read returns the next line from the client. Empty lines are skipped. A
// line whose message is too long comes back with ircmsg.ErrorBodyTooLong.
func (c *client) read() (ircmsg.Message, error) {
	for {
		wire, err := c.reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return ircmsg.Message{}, errLineTooLong
		}
		if err != nil {
			return ircmsg.Message{}, err
		}
		c.lastRead.Store(time.Now().UnixNano())
		line := strings.TrimRight(string(wire), "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		message, err := ircmsg.ParseLineStrict(line, true, maxBody)
		if err != nil && !errors.Is(err, ircmsg.ErrorBodyTooLong) {
			return ircmsg.Message{}, err
		}
		message.Command = strings.ToUpper(message.Command)
		return message, err
	}
}

// idleFor reports how long the client has been quiet.
func (c *client) idleFor() time.Duration {
	return time.Since(time.Unix(0, c.lastRead.Load()))
}

// send queues a message, keeping only the tags the client asked for. It
// drops the client if too much already waits.
func (c *client) send(message ircmsg.Message) {
	if c.quitting.Load() {
		return
	}
	c.sendNow(message)
}

// sendLabeled queues the line that carries a label, keeping the label even
// when the command it answers turned labeled-response off.
func (c *client) sendLabeled(message ircmsg.Message) {
	if c.quitting.Load() {
		return
	}
	present, label := message.GetTag("label")
	c.filterTags(&message)
	if present {
		message.SetTag("label", label)
	}
	c.queueLine(message)
}

func (c *client) sendNow(message ircmsg.Message) {
	c.filterTags(&message)
	c.queueLine(message)
}

func (c *client) queueLine(message ircmsg.Message) {
	line, err := message.LineBytesStrict(false, 0)
	if err != nil {
		c.log.Debug().Err(err).Str("command", message.Command).Msg("could not write a line for an IRC client")
		return
	}
	if !c.out.add(line) {
		c.log.Warn().Msg("an IRC client fell too far behind and was disconnected")
		c.cancel()
	}
}

func (c *client) filterTags(message *ircmsg.Message) {
	tags := message.AllTags()
	if len(tags) == 0 {
		return
	}
	known := c.capSet()
	for name := range tags {
		if !keepTag(name, known) {
			message.DeleteTag(name)
		}
	}
}

// keepTag reports whether a client with the known capabilities takes a tag.
// The time and account tags each need their own capability, batch and label
// need theirs, and every other tag needs message-tags.
func keepTag(name string, known caps) bool {
	switch name {
	case "batch":
		return known["batch"]
	case "label":
		return known["labeled-response"]
	case "time":
		return known["server-time"]
	case "account":
		return known["account-tag"]
	}
	return known["message-tags"]
}

// batchRef returns a reference for a new batch, unique on the connection.
func (c *client) batchRef() string {
	return strconv.FormatUint(c.batches.Add(1), 36)
}

// reply sends a numeric or other server reply addressed to the client.
func (c *client) reply(command string, params ...string) {
	c.send(ircmsg.MakeMessage(nil, serverName, command, append([]string{c.currentNick()}, params...)...))
}

// notice sends a NOTICE from blabbrr.
func (c *client) notice(text string) {
	c.send(ircmsg.MakeMessage(nil, serverName, "NOTICE", c.currentNick(), text))
}

// quit sends ERROR and lets close drop the connection after it.
func (c *client) quit(reason string) {
	c.ending.Lock()
	defer c.ending.Unlock()
	if c.quitting.Swap(true) {
		return
	}
	c.sendNow(ircmsg.MakeMessage(nil, "", "ERROR", reason))
}

func (c *client) capSet() caps {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.caps
}

func (c *client) has(name string) bool {
	return c.capSet()[name]
}

func (c *client) currentNick() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nick
}

func (c *client) setNick(nick string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nick = nick
}

// handleCap answers one CAP command. It reports whether negotiation is under
// way afterwards, which holds registration back until CAP END.
func (c *client) handleCap(out *response, params []string, negotiating bool) bool {
	if len(params) == 0 {
		out.reply("461", "CAP", "Not enough parameters")
		return negotiating
	}
	switch strings.ToUpper(params[0]) {
	case "LS":
		version := 0
		if len(params) > 1 {
			version, _ = strconv.Atoi(params[1])
		}
		out.send(ircmsg.MakeMessage(nil, serverName, "CAP", c.currentNick(), "LS", listCaps(version >= 302)))
		return true
	case "LIST":
		enabled := c.capSet()
		var names []string
		for _, name := range supportedCaps {
			if enabled[name] {
				names = append(names, name)
			}
		}
		out.send(ircmsg.MakeMessage(nil, serverName, "CAP", c.currentNick(), "LIST", strings.Join(names, " ")))
		return negotiating
	case "REQ":
		requested := ""
		if len(params) > 1 {
			requested = params[1]
		}
		verdict := "NAK"
		if c.request(requested) {
			verdict = "ACK"
		}
		out.send(ircmsg.MakeMessage(nil, serverName, "CAP", c.currentNick(), verdict, requested))
		return true
	case "END":
		return false
	}
	out.reply("410", params[0], "Invalid CAP command")
	return negotiating
}

func listCaps(withValues bool) string {
	var entries []string
	for _, name := range supportedCaps {
		if value := capValues[name]; value != "" && withValues {
			name += "=" + value
		}
		entries = append(entries, name)
	}
	return strings.Join(entries, " ")
}

// request applies a CAP REQ and reports whether it was accepted. A request
// is taken whole or not at all.
func (c *client) request(requested string) bool {
	fields := strings.Fields(requested)
	changes := make(map[string]bool, len(fields))
	for _, field := range fields {
		name, removing := strings.CutPrefix(field, "-")
		if !slices.Contains(supportedCaps, name) {
			break
		}
		changes[name] = !removing
	}
	if len(fields) == 0 || len(changes) != len(fields) {
		return false
	}
	c.mu.Lock()
	next := make(caps, len(c.caps)+len(changes))
	for name, on := range c.caps {
		next[name] = on
	}
	for name, on := range changes {
		if on {
			next[name] = true
		} else {
			delete(next, name)
		}
	}
	c.caps = next
	c.mu.Unlock()
	return true
}

// keepAlive pings a quiet client and drops it when it stays quiet.
func (c *client) keepAlive() {
	idle := c.limits.idle
	tick := time.NewTicker(idle / 2)
	defer tick.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
			quiet := c.idleFor()
			switch {
			case quiet >= 2*idle:
				c.quit("Closing link: ping timeout")
				c.close()
				return
			case quiet >= idle:
				c.send(ircmsg.MakeMessage(nil, "", "PING", serverName))
			}
		}
	}
}

// serve hands what a signed-in client sends to handle, paced by commands,
// until the client leaves or handle reports that it left.
func (c *client) serve(commands *rate.Limiter, handle func(ircmsg.Message) bool) {
	for {
		message, err := c.read()
		switch {
		case errors.Is(err, ircmsg.ErrorBodyTooLong):
			c.reply("417", "Input line was too long")
			continue
		case errors.Is(err, errLineTooLong):
			c.quit("Closing link: line too long")
			return
		case err != nil:
			return
		}
		if err := commands.Wait(c.ctx); err != nil {
			return
		}
		if !handle(message) {
			return
		}
	}
}
