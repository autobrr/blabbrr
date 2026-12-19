package ircconn_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// requestedToday is every capability the session asks for when an account
// signs in with SASL.
var requestedToday = []string{
	"cap-notify", "server-time", "message-tags", "multi-prefix", "userhost-in-names", "chghost", "extended-join",
	"account-notify", "account-tag", "away-notify", "setname", "invite-notify", "batch", "echo-message",
	"labeled-response", "sasl",
}

// capServer is one IRC server connection for the tests of capability
// negotiation. A server without capability support (nil listed) reads CAP as
// an unknown command. Before registration it charges penalty on a virtual
// clock for every unknown line and closes the link once the clock passes
// deadline when NICK and USER have arrived.
type capServer struct {
	listed   []string
	unknown  string // "421", "451" or "" (no reply) to an unknown command
	penalty  time.Duration
	deadline time.Duration
	password string
	// single refuses every request line of more than one name.
	single bool
	// withheld is a listed name that every request for it is refused.
	withheld string

	mu      guard.Mutex
	lines   []string
	strange int
	asked   []string
	acked   []string
	refused bool
	// late is a line sent right after the welcome.
	late     string
	overlong []string
}

func (c *capServer) start(t *testing.T) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go c.serve(conn)
		}
	}()
	return listener.Addr().String()
}

func (c *capServer) serve(conn net.Conn) {
	defer conn.Close()
	var nick, user string
	var negotiating, registered bool
	var spent time.Duration
	send := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...) + "\r\n"
		if len(line) > 512 {
			c.mu.Lock()
			c.overlong = append(c.overlong, line)
			c.mu.Unlock()
		}
		_, _ = io.WriteString(conn, line)
	}
	register := func() bool {
		if nick == "" || user == "" || negotiating || registered {
			return true
		}
		if spent > c.deadline {
			c.mu.Lock()
			c.refused = true
			c.mu.Unlock()
			send("ERROR :Closing link (Registration timeout)")
			return false
		}
		registered = true
		send(":irc.example.net 001 %s :Welcome", nick)
		send(":irc.example.net 422 %s :MOTD File is missing", nick)
		if c.late != "" {
			send("%s", c.late)
		}
		return true
	}
	lines := bufio.NewScanner(conn)
	for lines.Scan() {
		message, err := ircmsg.ParseLine(lines.Text())
		if err != nil {
			continue
		}
		c.mu.Lock()
		c.lines = append(c.lines, lines.Text())
		c.mu.Unlock()
		params := message.Params
		switch {
		case message.Command == "NICK" && len(params) > 0:
			nick = params[0]
			if !register() {
				return
			}
		case message.Command == "USER":
			user = params[0]
			if !register() {
				return
			}
		case message.Command == "QUIT":
			return
		case message.Command == "PING" && len(params) > 0:
			send(":irc.example.net PONG irc.example.net :%s", params[0])
		case message.Command == "JOIN" && registered:
			send(":%s!%s@example.org JOIN %s", nick, user, params[0])
			send(":irc.example.net 366 %s %s :End of /NAMES list.", nick, params[0])
		case message.Command == "CAP" && c.listed != nil && len(params) > 0:
			switch params[0] {
			case "LS":
				negotiating = !registered
				// Always at least two lines, each short enough to fit.
				chunk := min(max(len(c.listed)/2, 1), 10)
				for start := 0; start < len(c.listed); start += chunk {
					more := "* "
					if start+chunk >= len(c.listed) {
						more = ""
					}
					send(":irc.example.net CAP * LS %s:%s", more, strings.Join(c.listed[start:min(start+chunk, len(c.listed))], " "))
				}
			case "REQ":
				names := strings.Fields(params[len(params)-1])
				c.mu.Lock()
				c.asked = append(c.asked, names...)
				c.mu.Unlock()
				verb := "ACK"
				if c.single && len(names) > 1 || slices.ContainsFunc(names, func(name string) bool { return !c.lists(name) || name == c.withheld }) {
					verb = "NAK"
				} else {
					c.mu.Lock()
					c.acked = append(c.acked, names...)
					c.mu.Unlock()
				}
				send(":irc.example.net CAP * %s :%s", verb, params[len(params)-1])
			case "END":
				negotiating = false
				if !register() {
					return
				}
			}
		case message.Command == "AUTHENTICATE" && c.listed != nil:
			if params[0] == "PLAIN" {
				send("AUTHENTICATE +")
				continue
			}
			decoded, _ := base64.StdEncoding.DecodeString(params[0])
			if parts := strings.Split(string(decoded), "\x00"); len(parts) == 3 && parts[2] == c.password {
				send(":irc.example.net 900 %s %s!u@example.org %s :You are now logged in", nick, nick, parts[1])
				send(":irc.example.net 903 %s :SASL authentication successful", nick)
			} else {
				send(":irc.example.net 904 %s :SASL authentication failed", nick)
			}
		case !registered && message.Command != "PASS":
			c.mu.Lock()
			c.strange++
			c.mu.Unlock()
			spent += c.penalty
			switch c.unknown {
			case "421":
				send(":irc.example.net 421 * %s :Unknown command", message.Command)
			case "451":
				send(":irc.example.net 451 * :You have not registered")
			}
		}
	}
}

func (c *capServer) lists(name string) bool {
	return slices.ContainsFunc(c.listed, func(token string) bool {
		listed, _, _ := strings.Cut(token, "=")
		return listed == name
	})
}

func (c *capServer) unknownLines() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.strange
}

func (c *capServer) requested() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked)
}

func (c *capServer) acknowledged() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(slices.Values(c.acked))
}

func (c *capServer) received() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines)
}

func joinsChannel(t *testing.T, address string, config ircconn.Config) *recorder {
	t.Helper()
	config.Address, config.Nick, config.Timing = address, "tester", fastTiming
	config.Channels = []ircconn.Channel{{Name: "#lobby"}}
	sink := newRecorder()
	session := ircconn.Start(t.Context(), config, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "the session to join #lobby", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#lobby"
	}))
	return sink
}

func TestSessionSignsInToAServerWithoutCapabilities(t *testing.T) {
	for _, answer := range []string{"421", "451", ""} {
		t.Run("answer "+cmpLabel(answer), func(t *testing.T) {
			server := &capServer{unknown: answer, penalty: time.Second, deadline: 2 * time.Second}
			joinsChannel(t, server.start(t), ircconn.Config{Account: "tester", AccountPassword: "disposable"})
			if got := server.unknownLines(); got > 2 {
				t.Fatalf("%d lines the server does not know before registration, want at most 2: %q", got, server.received())
			}
		})
	}
}

func TestSessionIgnoresACapabilityListAfterItSignedInWithout(t *testing.T) {
	server := &capServer{unknown: "421", late: ":irc.example.net CAP * LS :server-time batch"}
	joinsChannel(t, server.start(t), ircconn.Config{})
	if got := server.requested(); len(got) > 0 {
		t.Fatalf("requested %q after the server refused CAP", got)
	}
}

func cmpLabel(answer string) string {
	if answer == "" {
		return "none"
	}
	return answer
}

func TestBlindCapabilityRequestsTimeOutWhereTheSessionSignsIn(t *testing.T) {
	server := &capServer{unknown: "421", penalty: time.Second, deadline: 4 * time.Second}
	address := server.start(t)

	blind := &ircevent.Connection{
		Server: address, Nick: "tester", RequestCaps: requestedToday[:15], Timeout: fastTiming.Timeout, KeepAlive: fastTiming.KeepAlive,
		Log: log.New(io.Discard, "", 0),
	}
	if err := blind.Connect(); err == nil {
		blind.Quit()
		t.Fatal("the server welcomed a client that sent every request blind")
	}
	server.mu.Lock()
	refused := server.refused
	server.mu.Unlock()
	if !refused {
		t.Fatal("the server did not close the blind client for its registration deadline")
	}

	joinsChannel(t, address, ircconn.Config{})
}

func TestSessionRequestsEveryListedCapabilityAndSignsInWithSASLBeforeCapEnd(t *testing.T) {
	server := &capServer{listed: append([]string{"sasl=PLAIN", "draft/unused"}, requestedToday[:15]...), password: "disposable"}
	sink := joinsChannel(t, server.start(t), ircconn.Config{Account: "tester", AccountPassword: "disposable", RequireSASL: true})

	if got, want := slices.Sorted(slices.Values(server.requested())), slices.Sorted(slices.Values(requestedToday)); !slices.Equal(got, want) {
		t.Fatalf("requested %q, want %q", got, want)
	}
	lines := server.received()
	requests := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "CAP REQ") })
	signIn := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "AUTHENTICATE ") && line != "AUTHENTICATE PLAIN"
	})
	end := slices.Index(lines, "CAP END")
	if requests < 0 || signIn < 0 || end < 0 || signIn > end {
		t.Fatalf("want the requests, then SASL, then CAP END: %q", lines)
	}
	if count := len(slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return !strings.HasPrefix(line, "CAP REQ") })); count != 1 {
		t.Fatalf("%d request lines, want one: %q", count, lines)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, status := range sink.statuses {
		if status.Phase == domain.PhaseAuthenticating {
			t.Fatalf("the session fell back to NickServ after SASL: %+v", status)
		}
	}
}

func TestSessionAsksForEachCapabilityAloneWhenTheServerRefusesACombinedRequest(t *testing.T) {
	server := &capServer{listed: requestedToday, password: "disposable", single: true}
	joinsChannel(t, server.start(t), ircconn.Config{Account: "tester", AccountPassword: "disposable", RequireSASL: true})

	if got, want := server.acknowledged(), slices.Sorted(slices.Values(requestedToday)); !slices.Equal(got, want) {
		t.Fatalf("acknowledged %q, want %q", got, want)
	}
	lines := server.received()
	signIn := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "AUTHENTICATE ") && line != "AUTHENTICATE PLAIN"
	})
	if end := slices.Index(lines, "CAP END"); signIn < 0 || end < 0 || signIn > end {
		t.Fatalf("want SASL before CAP END: %q", lines)
	}
}

func TestSessionEnablesEveryOtherCapabilityWhenTheServerRefusesOne(t *testing.T) {
	server := &capServer{listed: requestedToday[:15], withheld: "away-notify"}
	joinsChannel(t, server.start(t), ircconn.Config{})

	want := slices.Sorted(slices.Values(slices.DeleteFunc(slices.Clone(requestedToday[:15]), func(name string) bool { return name == "away-notify" })))
	if got := server.acknowledged(); !slices.Equal(got, want) {
		t.Fatalf("acknowledged %q, want %q", got, want)
	}
}

func TestSessionRequestsOnlyTheCapabilitiesTheServerLists(t *testing.T) {
	server := &capServer{listed: []string{"server-time", "batch", "znc.in/self-message", "sasl"}}
	joinsChannel(t, server.start(t), ircconn.Config{})
	if got := server.requested(); !slices.Equal(got, []string{"server-time", "batch"}) {
		t.Fatalf("requested %q, want server-time and batch", got)
	}
}

func TestSessionThatRequiresSASLStopsWhenTheServerDoesNotListIt(t *testing.T) {
	server := &capServer{listed: []string{"server-time", "batch"}}
	config := ircconn.Config{
		Address: server.start(t), Nick: "tester", Timing: fastTiming,
		Account: "tester", AccountPassword: "disposable", RequireSASL: true,
	}
	sink := newRecorder()
	session := ircconn.Start(t.Context(), config, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "a SASL failure", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return slices.ContainsFunc(statuses, func(status ircconn.Status) bool {
			return status.Phase == domain.PhaseWaiting && strings.Contains(status.Detail, "SASL")
		})
	})
	if slices.Contains(server.requested(), "sasl") {
		t.Fatal("the session requested sasl from a server that does not list it")
	}
	if slices.ContainsFunc(server.received(), func(line string) bool { return strings.HasPrefix(line, "AUTHENTICATE") }) {
		t.Fatal("the session started SASL on a server that does not list it")
	}
}

func TestGateSplitsALongRequestAcrossLinesThatFit(t *testing.T) {
	var wanted []string
	for i := range 40 {
		wanted = append(wanted, fmt.Sprintf("vendor.example/capability-%02d", i))
	}
	server := &capServer{listed: wanted}
	conn := &ircevent.Connection{
		Server: server.start(t), Nick: "tester", RequestCaps: wanted, Timeout: fastTiming.Timeout, KeepAlive: fastTiming.KeepAlive,
		Log: log.New(io.Discard, "", 0),
	}
	conn.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		transport, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return ircconn.GateCapabilities(transport, conn.RequestCaps), nil
	}
	if err := conn.Connect(); err != nil {
		t.Fatal(err)
	}
	defer conn.Quit()

	requests := slices.DeleteFunc(server.received(), func(line string) bool { return !strings.HasPrefix(line, "CAP REQ") })
	if len(requests) < 2 {
		t.Fatalf("%d request lines for %d capabilities, want them split", len(requests), len(wanted))
	}
	for _, line := range requests {
		if len(line) > 510 {
			t.Fatalf("request line of %d bytes: %q", len(line), line)
		}
	}
	server.mu.Lock()
	overlong := server.overlong
	server.mu.Unlock()
	if len(overlong) > 0 {
		t.Fatalf("the server's answer to a request does not fit in 512 bytes: %q", overlong)
	}
	if got := slices.Sorted(maps.Keys(conn.AcknowledgedCaps())); !slices.Equal(got, wanted) {
		t.Fatalf("acknowledged %q, want every capability", got)
	}
}
