package ircserver

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"github.com/rs/zerolog"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const (
	waitLimit = 10 * time.Second
	password  = "correct horse"
)

var fastTiming = ircconn.Timing{
	Timeout:        2 * time.Second,
	KeepAlive:      4 * time.Second,
	ReconnectDelay: 50 * time.Millisecond,
	InitialBackoff: 20 * time.Millisecond,
	MaxBackoff:     100 * time.Millisecond,
	AuthWait:       300 * time.Millisecond,
	SendInterval:   time.Millisecond,
	StopWait:       time.Second,
}

var testLimits = limits{
	connections:   16,
	accepts:       rate.Inf,
	acceptBurst:   16,
	signIns:       rate.Inf,
	signInBurst:   16,
	registration:  5 * time.Second,
	idle:          time.Minute,
	queue:         1 << 16,
	attachedQueue: 1 << 20,
	write:         5 * time.Second,
	commands:      rate.Inf,
	commandBurst:  64,
	recheck:       time.Minute,
	backlog:       50,
}

// world is one blabbrr user with one network on the simulator, and the IRC
// listener in front of it.
type world struct {
	network  *simnet.Server
	chat     *bouncer.Bouncer
	accounts *auth.Accounts
	// control is the store behind accounts, for changes made the way
	// another process would make them.
	control *control.SQLite
	user    auth.Holder
	token   string
	id      domain.NetworkID
	address string
	// events follows the chat without counting as a client.
	events *hub.Subscription
	store  *history.Store
	hub    *hub.Hub
}

func startWorld(t *testing.T, limits limits) *world {
	t.Helper()
	// The network labels every answer, as servers with labeled-response do.
	return startWorldOn(t, limits, simnet.Options{LabelAll: true})
}

func startWorldOn(t *testing.T, limits limits, options simnet.Options) *world {
	t.Helper()
	return startWorldTimed(t, limits, options, fastTiming)
}

func startWorldTimed(t *testing.T, limits limits, options simnet.Options, timing ircconn.Timing) *world {
	t.Helper()
	ctx := t.Context()
	options.Channels = []simnet.ChannelOptions{{Name: "#lounge", Topic: "keep it \x02friendly\x02", TopicBy: "zeph"}}
	network, err := simnet.Listen(ctx, "127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(network.Close)
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	events := hub.New()
	w := &world{network: network, chat: bouncer.New(store, events, zerolog.Nop(), bouncer.Options{Timing: timing}), events: events.Subscribe(4096), store: store, hub: events}
	runCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := w.chat.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})
	status, err := w.chat.AddNetwork(ctx, domain.NetworkConfig{Name: "simnet", Address: network.Addr(), Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	w.id = status.ID
	w.waitFor(t, "the network to join #lounge", func(event domain.Event) bool {
		changed, ok := event.(domain.MembersChanged)
		if !ok {
			return false
		}
		members, err := w.chat.Members(ctx, changed.Buffer)
		return err == nil && slices.ContainsFunc(members, func(member domain.Member) bool { return member.Nick == "reader" })
	})

	controlStore, err := control.OpenSQLite(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = controlStore.Close() })
	w.control = controlStore
	w.accounts = auth.New(controlStore, auth.Options{})
	if w.user, err = w.accounts.AddUser(ctx, auth.Credentials{Username: "silt", Password: password}, control.Admin); err != nil {
		t.Fatal(err)
	}
	if _, err := w.accounts.AddUser(ctx, auth.Credentials{Username: "ivy", Password: "ivy's password"}, control.Member); err != nil {
		t.Fatal(err)
	}
	if _, w.token, err = w.accounts.IssueIRCToken(ctx, "silt", "weechat"); err != nil {
		t.Fatal(err)
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w.address = listener.Addr().String()
	parts := Parts{Accounts: w.accounts, Log: zerolog.Nop(), Chat: func(_ context.Context, user string) (*bouncer.Bouncer, error) {
		if user != w.user.UserID {
			return nil, auth.ErrNoUser
		}
		return w.chat, nil
	}}
	serveCtx, stopServing := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		err := newServer(parts, limits).serve(serveCtx, listener)
		select {
		case served <- err:
		default:
		}
	}()
	t.Cleanup(func() {
		stopServing()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	return w
}

func (w *world) waitFor(t *testing.T, what string, match func(domain.Event) bool) domain.Event {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event := <-w.events.Events():
			if match(event) {
				return event
			}
		case <-w.events.Lagged():
			t.Fatalf("the test fell behind while waiting for %s", what)
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// ircClient is a test IRC client that reads one line at a time.
type ircClient struct {
	t      *testing.T
	name   string
	conn   net.Conn
	reader *bufio.Reader
	// leak, when set, fails the test on any line it matches, including the
	// lines expect and sync read past on the way to the one they want.
	leak func(ircmsg.Message) bool
}

func (w *world) dial(t *testing.T, name string) *ircClient {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", w.address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &ircClient{t: t, name: name, conn: conn, reader: bufio.NewReader(conn)}
}

func (c *ircClient) send(lines ...string) {
	c.t.Helper()
	for _, line := range lines {
		if _, err := c.conn.Write([]byte(line + "\r\n")); err != nil {
			c.t.Fatalf("%s could not send %q: %v", c.name, line, err)
		}
	}
}

// next reads one line, or reports false once the connection ends.
func (c *ircClient) next(wait time.Duration) (ircmsg.Message, bool) {
	c.t.Helper()
	if err := c.conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
		c.t.Fatal(err)
	}
	line, err := c.reader.ReadString('\n')
	if err != nil {
		return ircmsg.Message{}, false
	}
	message, err := ircmsg.ParseLine(strings.TrimRight(line, "\r\n"))
	if err != nil {
		c.t.Fatalf("%s got a line it cannot read: %q: %v", c.name, line, err)
	}
	if c.leak != nil && c.leak(message) {
		c.t.Fatalf("%s got a line meant for someone else: %s", c.name, render([]ircmsg.Message{message}))
	}
	return message, true
}

// expect reads until a line matches and returns it with every line before it.
func (c *ircClient) expect(what string, match func(ircmsg.Message) bool) (ircmsg.Message, []ircmsg.Message) {
	c.t.Helper()
	deadline := time.Now().Add(waitLimit)
	var seen []ircmsg.Message
	for {
		message, ok := c.next(time.Until(deadline))
		if !ok {
			c.t.Fatalf("%s did not get %s; it got %s", c.name, what, render(seen))
		}
		if match(message) {
			return message, seen
		}
		seen = append(seen, message)
	}
}

func (c *ircClient) expectCommand(command string) ircmsg.Message {
	c.t.Helper()
	message, _ := c.expect(command, func(message ircmsg.Message) bool { return message.Command == command })
	return message
}

// closed reads until the server hangs up and returns what it sent last.
func (c *ircClient) closed() []ircmsg.Message {
	c.t.Helper()
	var seen []ircmsg.Message
	deadline := time.Now().Add(waitLimit)
	for {
		message, ok := c.next(time.Until(deadline))
		if !ok {
			if time.Now().After(deadline) {
				c.t.Fatalf("%s stayed connected; it got %s", c.name, render(seen))
			}
			return seen
		}
		seen = append(seen, message)
	}
}

// sync sends a PING and returns every line up to its PONG.
func (c *ircClient) sync(token string) []ircmsg.Message {
	c.t.Helper()
	c.send("PING :" + token)
	_, seen := c.expect("the PONG "+token, func(message ircmsg.Message) bool {
		return message.Command == "PONG" && len(message.Params) > 0 && message.Params[len(message.Params)-1] == token
	})
	return seen
}

func render(messages []ircmsg.Message) string {
	lines := make([]string, len(messages))
	for i, message := range messages {
		line, _ := message.Line()
		lines[i] = strings.TrimRight(line, "\r\n")
	}
	return "[" + strings.Join(lines, " | ") + "]"
}

// signInSASL registers with SASL PLAIN and the given capabilities and reads
// up to the end of the welcome.
func (c *ircClient) signInSASL(login, secret string, caps ...string) []ircmsg.Message {
	c.t.Helper()
	c.send("CAP LS 302", "NICK "+c.name, "USER "+c.name+" 0 * :"+c.name)
	c.expect("CAP LS", func(message ircmsg.Message) bool { return message.Command == "CAP" })
	c.send("CAP REQ :" + strings.Join(append([]string{"sasl"}, caps...), " "))
	c.expectCommand("CAP")
	c.send("AUTHENTICATE PLAIN")
	c.expectCommand("AUTHENTICATE")
	c.send("AUTHENTICATE " + base64.StdEncoding.EncodeToString([]byte("\x00"+login+"\x00"+secret)))
	c.expectCommand("903")
	c.send("CAP END")
	_, seen := c.expect("the end of the welcome", func(message ircmsg.Message) bool { return message.Command == "376" })
	return seen
}

// signInPass registers with PASS and the login as the user name.
func (c *ircClient) signInPass(login, secret string, caps ...string) []ircmsg.Message {
	c.t.Helper()
	if len(caps) > 0 {
		c.send("CAP LS 302", "CAP REQ :"+strings.Join(caps, " "))
	}
	c.send("PASS :"+secret, "NICK "+c.name, "USER "+login+" 0 * :"+c.name)
	if len(caps) > 0 {
		c.send("CAP END")
	}
	_, seen := c.expect("the end of the welcome", func(message ircmsg.Message) bool { return message.Command == "376" })
	return seen
}

func has(messages []ircmsg.Message, command string, match func(ircmsg.Message) bool) bool {
	return slices.ContainsFunc(messages, func(message ircmsg.Message) bool {
		return message.Command == command && (match == nil || match(message))
	})
}

func last(message ircmsg.Message) string {
	if len(message.Params) == 0 {
		return ""
	}
	return message.Params[len(message.Params)-1]
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for !done() {
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
