package ircserver

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/api"
	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/simnet"
	"github.com/s0up4200/blabbrr/internal/tenant"
)

// pushHold is how long a notification waits for a read in these tests.
const pushHold = 500 * time.Millisecond

// site runs the whole server the way main does: one control store, a
// registry with a tenant per user, the HTTP API and the IRC listener, in
// front of one simulated network that both users connect to.
type site struct {
	network  *simnet.Server
	registry *tenant.Registry
	accounts *auth.Accounts
	http     *httptest.Server
	address  string
	ada      *person
	bryn     *person
}

// person is one blabbrr user with their own tenant and network.
type person struct {
	name     string
	password string
	nick     string
	id       string
	runtime  *tenant.Runtime
	web      *webClient
	network  domain.NetworkID
	// private is the channel only this user's network joins.
	private string
	watch   *hub.Subscription
	// secrets is what only this user's chat may carry.
	secrets secrets
}

// secrets is what only one user's chat holds. Any of it reaching another
// user's IRC client or web client is a leak.
type secrets struct {
	// channel is a conversation only they are in.
	channel string
	// marks are texts only their chat carries, such as their lines and
	// their channel's topic.
	marks []string
	// networks are the names of their networks.
	networks []string
}

// inIRC reports a line that carries one of the secrets. An answer that
// names the channel only because the client asked about it, a history
// batch, a FAIL or a MARKREAD of *, says nothing of it; the lines inside
// such a batch are checked on their own.
func (s secrets) inIRC(message ircmsg.Message) bool {
	answer := message.Command == "BATCH" || message.Command == "FAIL" || (message.Command == "MARKREAD" && last(message) == "*")
	return slices.ContainsFunc(message.Params, func(param string) bool {
		if param == s.channel {
			return !answer
		}
		return strings.Contains(param, s.channel) ||
			slices.ContainsFunc(s.marks, func(mark string) bool { return strings.Contains(param, mark) }) ||
			slices.ContainsFunc(s.networks, func(name string) bool { return strings.Contains(param, "name="+name) })
	})
}

// inWeb reports an event that carries one of the secrets.
func (s secrets) inWeb(event webEvent) bool {
	return strings.Contains(event.data, `"`+s.channel+`"`) ||
		slices.ContainsFunc(s.marks, func(mark string) bool { return strings.Contains(event.data, mark) }) ||
		slices.ContainsFunc(s.networks, func(name string) bool { return strings.Contains(event.data, `"name":"`+name+`"`) })
}

func startSite(t *testing.T) *site {
	t.Helper()
	ctx := t.Context()
	network, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{LabelAll: true, Channels: []simnet.ChannelOptions{
		{Name: "#lounge", Topic: "shared by everyone", TopicBy: "zeph"},
		{Name: "#ada-only", Topic: "ada's room", TopicBy: "zeph"},
		{Name: "#bryn-only", Topic: "bryn's room", TopicBy: "zeph"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(network.Close)

	data := t.TempDir()
	controlStore, err := control.OpenSQLite(ctx, filepath.Join(data, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = controlStore.Close() })
	var registry *tenant.Registry
	accounts := auth.New(controlStore, auth.Options{
		SessionEnded:    func(ctx context.Context, ended control.EndedSession) { registry.SessionEnded(ctx, ended) },
		PasswordChanged: func(ctx context.Context, user string) error { return registry.PasswordChanged(ctx, user) },
	})
	config := tenant.Config{
		Log:     zerolog.Nop(),
		Bouncer: bouncer.Options{Timing: fastTiming},
		Push:    push.Options{Hold: pushHold},
		Session: accounts.SessionOf,
	}
	registry = tenant.NewRegistry(ctx, data, config.Open, zerolog.Nop())
	t.Cleanup(func() {
		if err := registry.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	web := httptest.NewServer(api.New(api.Parts{
		Tenants: registry, Accounts: accounts, Logins: controlStore.Logins(),
		Web: fstest.MapFS{"index.html": {Data: []byte("chat")}}, Log: zerolog.Nop(),
	}, api.Config{}))
	t.Cleanup(web.Close)

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	parts := Parts{Accounts: accounts, Log: zerolog.Nop(), Chat: func(ctx context.Context, user string) (*bouncer.Bouncer, error) {
		runtime, err := registry.Create(ctx, user)
		if err != nil {
			return nil, err
		}
		return runtime.Chat, nil
	}}
	serveCtx, stopServing := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		err := newServer(parts, testLimits).serve(serveCtx, listener)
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

	s := &site{network: network, registry: registry, accounts: accounts, http: web, address: listener.Addr().String()}
	s.ada = &person{name: "ada", password: "ada's password", nick: "ada", private: "#ada-only", secrets: secrets{
		channel:  "#ada-only",
		marks:    []string{"ada's room", "only ada hears this", "a secret for ada", "ada answers", "ada's last word"},
		networks: []string{"simnet"},
	}}
	s.bryn = &person{name: "bryn", password: "bryn's password", nick: "bryn", private: "#bryn-only", secrets: secrets{
		channel:  "#bryn-only",
		marks:    []string{"bryn's room", "only bryn hears this", "a secret for bryn", "bryn's barrier", "bryn's last word"},
		networks: []string{"spare", "bnet", "brynonly"},
	}}
	s.ada.web = s.browser(t)
	s.ada.web.expect("ada sets up the server", http.MethodPost, "api/auth/setup", `{"username":"ada","password":"ada's password"}`, http.StatusCreated)
	if _, err := accounts.AddUser(ctx, auth.Credentials{Username: "bryn", Password: s.bryn.password}, control.Member); err != nil {
		t.Fatal(err)
	}
	s.bryn.web = s.browser(t)
	s.bryn.web.expect("bryn signs in", http.MethodPost, "api/auth/login", `{"username":"bryn","password":"bryn's password"}`, http.StatusOK)

	for _, p := range []*person{s.ada, s.bryn} {
		user, err := accounts.Find(ctx, p.name)
		if err != nil {
			t.Fatal(err)
		}
		p.id = user.ID
		if p.runtime, err = registry.Create(ctx, p.id); err != nil {
			t.Fatal(err)
		}
		if _, p.watch, err = p.runtime.Chat.Watch(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.watch.Close)
	}
	// bryn has a spare network first, so her simulated network's ID is one
	// that ada's tenant does not have.
	if _, err := s.bryn.runtime.Chat.AddNetwork(ctx, domain.NetworkConfig{Name: "spare", Address: "127.0.0.1:1", Nick: "bryn", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	s.ada.network = s.join(t, s.ada, "simnet")
	s.bryn.network = s.join(t, s.bryn, "bnet")
	if s.ada.network == s.bryn.network {
		t.Fatalf("both users' networks have ID %d, so binding across users would go unnoticed", s.ada.network)
	}
	return s
}

// join adds the user's network on the simulator and waits until it is in
// both of its channels.
func (s *site) join(t *testing.T, p *person, name string) domain.NetworkID {
	t.Helper()
	ctx := t.Context()
	status, err := p.runtime.Chat.AddNetwork(ctx, domain.NetworkConfig{Name: name, Address: s.network.Addr(), Nick: p.nick, Channels: []domain.ChannelConfig{{Name: "#lounge"}, {Name: p.private}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, channel := range []string{"#lounge", p.private} {
		eventually(t, p.name+" joining "+channel, func() bool {
			buffer, err := p.runtime.Store.Reader().BufferNamed(ctx, status.ID, channel)
			if err != nil {
				return false
			}
			members, err := p.runtime.Chat.Members(ctx, buffer.ID)
			return err == nil && slices.ContainsFunc(members, func(member domain.Member) bool { return member.Nick == p.nick })
		})
	}
	return status.ID
}

func (p *person) buffer(t *testing.T, name string) domain.Buffer {
	t.Helper()
	buffer, err := p.runtime.Store.Reader().BufferNamed(t.Context(), p.network, name)
	if err != nil {
		t.Fatalf("%s has no %s: %v", p.name, name, err)
	}
	return buffer
}

// stored waits until the user's history holds a line with text.
func (p *person) stored(t *testing.T, text string) domain.Message {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event := <-p.watch.Events():
			if appended, ok := event.(domain.MessageAppended); ok && appended.Message.Text == text {
				return appended.Message
			}
		case <-p.watch.Lagged():
			t.Fatalf("the test fell behind %s's chat while waiting for %q", p.name, text)
		case <-deadline.C:
			t.Fatalf("%s's history never stored %q", p.name, text)
		}
	}
}

func (s *site) dial(t *testing.T, name string) *ircClient {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", s.address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &ircClient{t: t, name: name, conn: conn, reader: bufio.NewReader(conn)}
}

// signInBound signs in with SASL and binds to a network with
// soju.im/bouncer-networks during registration.
func (c *ircClient) signInBound(login, secret string, network domain.NetworkID, caps ...string) []ircmsg.Message {
	c.t.Helper()
	c.send("CAP LS 302", "NICK "+c.name, "USER "+c.name+" 0 * :"+c.name)
	c.expect("CAP LS", func(message ircmsg.Message) bool { return message.Command == "CAP" })
	c.send("CAP REQ :" + strings.Join(append([]string{"sasl", "soju.im/bouncer-networks"}, caps...), " "))
	if ack := c.expectCommand("CAP"); ack.Params[1] != "ACK" {
		c.t.Fatalf("%s: CAP REQ answered %s", c.name, render([]ircmsg.Message{ack}))
	}
	c.send("AUTHENTICATE PLAIN")
	c.expectCommand("AUTHENTICATE")
	c.send("AUTHENTICATE " + b64("\x00"+login+"\x00"+secret))
	c.expectCommand("903")
	c.send("BOUNCER BIND "+strconv.FormatInt(int64(network), 10), "CAP END")
	_, seen := c.expect("the end of the welcome", func(message ircmsg.Message) bool { return message.Command == "376" })
	return seen
}

// quiet fails if the client gets a line that matches before a PING returns.
func (c *ircClient) quiet(why string, match func(ircmsg.Message) bool) {
	c.t.Helper()
	if seen := c.sync(why); slices.ContainsFunc(seen, match) {
		c.t.Fatalf("%s: %s got %s", why, c.name, render(seen))
	}
}

func mentions(text string) func(ircmsg.Message) bool {
	return func(message ircmsg.Message) bool {
		return slices.ContainsFunc(message.Params, func(param string) bool { return strings.Contains(param, text) })
	}
}

// webClient is a browser: a cookie jar and the API.
type webClient struct {
	t      *testing.T
	client *http.Client
	base   string
}

func (s *site) browser(t *testing.T) *webClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &webClient{t: t, client: &http.Client{Jar: jar}, base: s.http.URL + "/"}
}

func (b *webClient) call(method, path, body string) (int, string) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(b.t.Context(), waitLimit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, b.base+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-Requested-With", "blabbrr-test")
	response, err := b.client.Do(request)
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	read, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(read)
}

func (b *webClient) expect(what, method, path, body string, want int) string {
	b.t.Helper()
	status, got := b.call(method, path, body)
	if status != want {
		b.t.Fatalf("%s answered %d %s, want %d", what, status, got, want)
	}
	return got
}

type webEvent struct {
	kind string
	data string
}

// webStream is an open /api/events stream.
type webStream struct {
	t        *testing.T
	events   chan webEvent
	close    func()
	snapshot bouncer.Snapshot
	first    webEvent
	// leak, when set, fails the test on any event it matches, including the
	// events next reads past on the way to the one it wants.
	leak func(webEvent) bool
}

func (b *webClient) stream(query string) *webStream {
	b.t.Helper()
	ctx, cancel := context.WithCancel(b.t.Context())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+"api/events"+query, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	response, err := b.client.Do(request) //nolint:bodyclose // the stream stays open after this function; its close func closes the body
	if err != nil {
		b.t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		b.t.Fatalf("the event stream answered %d", response.StatusCode)
	}
	opened := &webStream{t: b.t, events: make(chan webEvent, 1024)}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer close(opened.events)
		lines := bufio.NewScanner(response.Body)
		lines.Buffer(make([]byte, 0, 64<<10), 4<<20)
		var event webEvent
		for lines.Scan() {
			line := lines.Text()
			switch {
			case line == "":
				if event.kind != "" {
					select {
					case opened.events <- event:
					case <-ctx.Done():
						return
					}
				}
				event = webEvent{}
			case strings.HasPrefix(line, "event: "):
				event.kind = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data += strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	var closed bool
	opened.close = func() {
		if closed {
			return
		}
		closed = true
		cancel()
		<-finished
		_ = response.Body.Close()
	}
	b.t.Cleanup(opened.close)
	opened.first = opened.next("snapshot", nil)
	if err := json.Unmarshal([]byte(opened.first.data), &opened.snapshot); err != nil {
		b.t.Fatal(err)
	}
	return opened
}

// forbid fails the test on every event leak matches from now on, and on
// the snapshot the stream opened with.
func (s *webStream) forbid(leak func(webEvent) bool) *webStream {
	s.t.Helper()
	s.leak = leak
	s.check(s.first)
	return s
}

func (s *webStream) check(event webEvent) {
	s.t.Helper()
	if s.leak != nil && s.leak(event) {
		s.t.Fatalf("the stream carried %s meant for someone else: %s", event.kind, event.data)
	}
}

// next returns the next event of a kind whose data matches.
func (s *webStream) next(kind string, match func(data string) bool) webEvent {
	s.t.Helper()
	event, _ := s.upTo(kind, match)
	return event
}

// upTo returns the next event of a kind whose data matches, with every
// event before it.
func (s *webStream) upTo(kind string, match func(data string) bool) (webEvent, []webEvent) {
	s.t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	var seen []webEvent
	for {
		select {
		case event, ok := <-s.events:
			if !ok {
				s.t.Fatalf("the stream ended before a %q event", kind)
			}
			s.check(event)
			if event.kind == kind && (match == nil || match(event.data)) {
				return event, seen
			}
			seen = append(seen, event)
		case <-deadline.C:
			s.t.Fatalf("timed out waiting for a %q event", kind)
		}
	}
}

// message returns the next message event with text.
func (s *webStream) message(text string) domain.Message {
	s.t.Helper()
	var message domain.Message
	s.next("message", func(data string) bool {
		message = domain.Message{}
		return json.Unmarshal([]byte(data), &message) == nil && message.Text == text
	})
	return message
}

// none fails if an event of kind whose data matches arrives within wait.
func (s *webStream) none(kind string, match func(data string) bool, wait time.Duration) {
	s.t.Helper()
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		select {
		case event, ok := <-s.events:
			if !ok {
				return
			}
			s.check(event)
			if event.kind == kind && (match == nil || match(event.data)) {
				s.t.Fatalf("the stream carried %s %s", event.kind, event.data)
			}
		case <-deadline.C:
			return
		}
	}
}

func contains(text string) func(string) bool {
	return func(data string) bool { return strings.Contains(data, text) }
}

// Every IRC client and web stream in this test fails on the first line that
// carries something of the other user's, including lines a wait reads past,
// and ends on a barrier both users can see, so a late leak still fails it.
func TestEndToEndTwoUsersSeeNothingOfEachOtherOverIRCAndHTTP(t *testing.T) {
	s := startSite(t)
	ctx := t.Context()
	ada, bryn := s.ada, s.bryn
	s.network.Join("zeph", "#lounge")
	s.network.Join("zeph", "#ada-only")
	s.network.Join("zeph", "#bryn-only")
	dial := func(p *person, name string) *ircClient {
		other := bryn
		if p == bryn {
			other = ada
		}
		client := s.dial(t, name)
		client.leak = other.secrets.inIRC
		return client
	}
	adaIRC := dial(ada, "senpai")
	adaIRC.signInSASL("ada", ada.password, "draft/chathistory", "draft/read-marker", "batch", "server-time", "message-tags", "echo-message")
	adaJoined := adaIRC.sync("ready")
	brynIRC := dial(bryn, "weechat")
	brynIRC.signInSASL("bryn/bnet", bryn.password, "draft/chathistory", "draft/read-marker", "batch", "server-time", "message-tags")
	brynJoined := brynIRC.sync("ready")
	adaManager := dial(ada, "goguma")
	adaManager.signInSASL("ada", ada.password, "soju.im/bouncer-networks", "soju.im/bouncer-networks-notify", "batch")
	brynManager := dial(bryn, "goguma")
	brynManager.signInSASL("bryn", bryn.password, "soju.im/bouncer-networks", "soju.im/bouncer-networks-notify", "batch")
	adaWeb := ada.web.stream("").forbid(bryn.secrets.inWeb)
	brynWeb := bryn.web.stream("").forbid(ada.secrets.inWeb)

	networkNames := func(lines []ircmsg.Message) []string {
		var names []string
		for _, line := range lines {
			if line.Command != "BOUNCER" || len(line.Params) < 3 {
				continue
			}
			for attr := range strings.SplitSeq(line.Params[2], ";") {
				if name, ok := strings.CutPrefix(attr, "name="); ok {
					names = append(names, name)
				}
			}
		}
		slices.Sort(names)
		return names
	}

	// A client with bouncer-networks-notify gets its own networks right
	// after the welcome, and joins nothing until it binds.
	{
		for _, tc := range []struct {
			client *ircClient
			want   []string
		}{{adaManager, []string{"simnet"}}, {brynManager, []string{"bnet", "spare"}}} {
			seen := tc.client.sync("ready")
			if has(seen, "JOIN", nil) {
				t.Fatalf("%s joined channels without binding: %s", tc.client.name, render(seen))
			}
			if got := networkNames(seen); !slices.Equal(got, tc.want) {
				t.Fatalf("%s was first told of networks %v, want %v: %s", tc.client.name, got, tc.want, render(seen))
			}
		}
	}

	// Each user's IRC client joins only their own channels and learns
	// nothing of the other user's channel by asking about it.
	{
		for _, tc := range []struct {
			client  *ircClient
			joined  []ircmsg.Message
			own     string
			foreign string
		}{{adaIRC, adaJoined, "#ada-only", "#bryn-only"}, {brynIRC, brynJoined, "#bryn-only", "#ada-only"}} {
			var channels []string
			for _, line := range tc.joined {
				if line.Command == "JOIN" {
					channels = append(channels, line.Params[0])
				}
			}
			slices.Sort(channels)
			if want := []string{tc.own, "#lounge"}; !slices.Equal(channels, want) {
				t.Fatalf("%s joined %v, want %v", tc.client.name, channels, want)
			}
			tc.client.send("CHATHISTORY LATEST " + tc.foreign + " * 10")
			if _, lines := tc.client.readBatch("chathistory"); len(lines) != 0 {
				t.Fatalf("%s read the other user's channel %s: %s", tc.client.name, tc.foreign, render(lines))
			}
			// The other user's channel is a conversation this user has not
			// seen, so nothing in it is read, and it cannot be marked.
			tc.client.send("MARKREAD " + tc.foreign)
			if marker := tc.client.expectCommand("MARKREAD"); marker.Params[0] != tc.foreign || last(marker) != "*" {
				t.Fatalf("%s: MARKREAD of the other user's channel answered %s", tc.client.name, render([]ircmsg.Message{marker}))
			}
			tc.client.send("MARKREAD " + tc.foreign + " timestamp=" + formatTime(domain.UnixMilli(time.Now().UnixMilli())))
			if fail := tc.client.expectCommand("FAIL"); fail.Params[0] != "MARKREAD" || fail.Params[1] != "INVALID_PARAMS" {
				t.Fatalf("%s: moving the other user's read marker answered %s", tc.client.name, render([]ircmsg.Message{fail}))
			}
		}
	}

	// Bouncer-networks lists and binds only the user's own networks.
	{
		adaManager.send("BOUNCER LISTNETWORKS")
		if _, listed := adaManager.readBatch("soju.im/bouncer-networks"); !slices.Equal(networkNames(listed), []string{"simnet"}) {
			t.Fatalf("ada's networks are %s", render(listed))
		}
		brynManager.send("BOUNCER LISTNETWORKS")
		if _, listed := brynManager.readBatch("soju.im/bouncer-networks"); !slices.Equal(networkNames(listed), []string{"bnet", "spare"}) {
			t.Fatalf("bryn's networks are %s", render(listed))
		}

		binder := s.dial(t, "goguma")
		binder.send("PASS :"+ada.password, "BOUNCER BIND "+strconv.FormatInt(int64(bryn.network), 10), "NICK goguma", "USER ada 0 * :goguma")
		if seen := binder.closed(); !has(seen, "FAIL", func(message ircmsg.Message) bool { return message.Params[1] == "INVALID_NETID" }) || has(seen, "001", nil) {
			t.Fatalf("ada binding to bryn's network ID got %s", render(seen))
		}
		named := s.dial(t, "irssi")
		named.send("PASS :"+ada.password, "NICK irssi", "USER ada/bnet 0 * :irssi")
		if seen := named.closed(); !has(seen, "ERROR", mentions(`unknown network "bnet"`)) || has(seen, "001", nil) {
			t.Fatalf("ada naming bryn's network got %s", render(seen))
		}
		crossed := s.dial(t, "irssi")
		crossed.send("PASS :"+ada.password, "NICK irssi", "USER bryn 0 * :irssi")
		if seen := crossed.closed(); !has(seen, "464", nil) || has(seen, "001", nil) {
			t.Fatalf("bryn's name with ada's password got %s", render(seen))
		}
		acting := s.dial(t, "weechat")
		acting.send("CAP LS 302", "NICK weechat", "USER weechat 0 * :weechat", "CAP REQ :sasl", "AUTHENTICATE PLAIN")
		acting.expectCommand("AUTHENTICATE")
		acting.send("AUTHENTICATE " + b64("bryn\x00ada\x00"+ada.password))
		acting.expectCommand("904")

		added, err := bryn.runtime.Chat.AddNetwork(ctx, domain.NetworkConfig{Name: "brynonly", Address: "127.0.0.1:1", Nick: "bryn", Disabled: true})
		if err != nil {
			t.Fatal(err)
		}
		brynManager.expect("bryn's new network", func(message ircmsg.Message) bool {
			return message.Command == "BOUNCER" && message.Params[1] == strconv.FormatInt(int64(added.ID), 10)
		})
		adaManager.quiet("bryn added a network", func(message ircmsg.Message) bool { return message.Command == "BOUNCER" })
	}

	// Live lines reach only the user they were for. Every wait below fails
	// on a line of the other user's, so one that arrives before the line a
	// client waits for cannot slip past.
	{
		s.network.Say("zeph", "#ada-only", "only ada hears this")
		s.network.Say("zeph", "ada", "a secret for ada")
		s.network.Say("zeph", "#bryn-only", "only bryn hears this")
		s.network.Say("zeph", "bryn", "a secret for bryn")
		for _, text := range []string{"only ada hears this", "a secret for ada"} {
			adaIRC.expect(text, func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && last(message) == text })
			adaWeb.message(text)
		}
		for _, text := range []string{"only bryn hears this", "a secret for bryn"} {
			brynIRC.expect(text, func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && last(message) == text })
			brynWeb.message(text)
		}
		adaIRC.send("PRIVMSG #ada-only :ada answers")
		adaIRC.expect("ada's echo", func(message ircmsg.Message) bool { return last(message) == "ada answers" })
		adaWeb.message("ada answers")
		brynIRC.quiet("ada's lines", mentions("ada"))
		adaIRC.quiet("bryn's lines", mentions("bryn"))

		// Both networks are in #lounge, so both users hear it, each as
		// their own nick. It is the barrier for the lines above: each
		// client reads everything before it.
		s.network.Say("zeph", "#lounge", "hello both")
		for _, client := range []*ircClient{adaIRC, brynIRC} {
			client.expect("the shared line", func(message ircmsg.Message) bool { return last(message) == "hello both" })
		}
		for _, tc := range []struct {
			web     *webStream
			foreign string
		}{{adaWeb, "bryn"}, {brynWeb, "ada"}} {
			_, seen := tc.web.upTo("message", func(data string) bool {
				var message domain.Message
				return json.Unmarshal([]byte(data), &message) == nil && message.Text == "hello both"
			})
			if i := slices.IndexFunc(seen, func(event webEvent) bool { return event.kind == "message" && strings.Contains(event.data, tc.foreign) }); i >= 0 {
				t.Fatalf("the stream carried a message of %s's: %s", tc.foreign, seen[i].data)
			}
		}
	}

	// History and read markers stay with their user.
	{
		adaIRC.send("CHATHISTORY TARGETS timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(-time.Hour).UnixMilli())) + " timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())) + " 50")
		_, targets := adaIRC.readBatch("draft/chathistory-targets")
		brynIRC.send("CHATHISTORY TARGETS timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(-time.Hour).UnixMilli())) + " timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())) + " 50")
		_, brynTargets := brynIRC.readBatch("draft/chathistory-targets")
		names := func(lines []ircmsg.Message) []string {
			var got []string
			for _, line := range lines {
				got = append(got, line.Params[1])
			}
			slices.Sort(got)
			return got
		}
		if got := names(targets); !slices.Equal(got, []string{"#ada-only", "#lounge", "zeph"}) {
			t.Fatalf("ada's conversations are %v", got)
		}
		if got := names(brynTargets); !slices.Equal(got, []string{"#bryn-only", "#lounge", "zeph"}) {
			t.Fatalf("bryn's conversations are %v", got)
		}
		// Each user's private conversation with zeph holds only their line.
		brynIRC.send("CHATHISTORY LATEST zeph * 10")
		if _, lines := brynIRC.readBatch("chathistory"); len(lines) != 1 || last(lines[0]) != "a secret for bryn" {
			t.Fatalf("bryn's history with zeph is %s", render(lines))
		}

		// ada reads #lounge; bryn's marker for her own #lounge stays.
		line := ada.stored(t, "hello both")
		brynRead := bryn.buffer(t, "#lounge").ReadUpTo
		adaIRC.send("MARKREAD #lounge timestamp=" + formatTime(line.Time))
		adaIRC.expectCommand("MARKREAD")
		adaWeb.next("read", contains(`"unread":0`))
		brynIRC.quiet("ada's read marker", func(message ircmsg.Message) bool { return message.Command == "MARKREAD" })
		// A line in bryn's own channel is the barrier for her web client.
		s.network.Say("zeph", "#bryn-only", "bryn's barrier")
		if _, seen := brynWeb.upTo("message", contains("bryn's barrier")); slices.ContainsFunc(seen, func(event webEvent) bool { return event.kind == "read" }) {
			t.Fatalf("ada's read marker reached bryn's web client: %v", seen)
		}
		if lounge := bryn.buffer(t, "#lounge"); lounge.ReadUpTo != brynRead {
			t.Fatalf("ada's read marker moved bryn's from %d: %+v", brynRead, lounge)
		}
	}

	// Revoking one user's IRC token ends only the connection that used it.
	{
		adaToken, adaSecret, err := s.accounts.IssueIRCToken(ctx, "ada", "phone")
		if err != nil {
			t.Fatal(err)
		}
		_, brynSecret, err := s.accounts.IssueIRCToken(ctx, "bryn", "phone")
		if err != nil {
			t.Fatal(err)
		}
		adaPhone := dial(ada, "phone")
		adaPhone.signInPass("ada", adaSecret)
		brynPhone := dial(bryn, "phone")
		brynPhone.signInPass("bryn/bnet", brynSecret)
		if err := s.accounts.RevokeIRCToken(ctx, "ada", adaToken.ID); err != nil {
			t.Fatal(err)
		}
		endedForSignIn(t, adaPhone, "revoking ada's token")
		for _, client := range []*ircClient{brynPhone, adaIRC, brynIRC, adaManager, brynManager} {
			client.sync("after ada's token was revoked")
		}
	}

	// The web client of each user sees only their own chat.
	{
		for _, tc := range []struct {
			p        *person
			other    *person
			own      string
			networks []string
		}{
			{ada, bryn, "#ada-only", []string{"simnet"}},
			{bryn, ada, "#bryn-only", []string{"spare", "bnet", "brynonly"}},
		} {
			opened := tc.p.web.stream("").forbid(tc.other.secrets.inWeb)
			snapshot := opened.snapshot
			opened.close()
			var networks []string
			for _, network := range snapshot.Networks {
				networks = append(networks, network.Name)
			}
			slices.Sort(networks)
			want := slices.Sorted(slices.Values(tc.networks))
			if !slices.Equal(networks, want) {
				t.Fatalf("%s's networks are %v, want %v", tc.p.name, networks, want)
			}
			var buffers []string
			for _, buffer := range snapshot.Buffers {
				buffers = append(buffers, buffer.Name)
			}
			if !slices.Contains(buffers, tc.own) || slices.ContainsFunc(buffers, func(name string) bool { return name == tc.other.private || name == tc.other.nick }) {
				t.Fatalf("%s's conversations are %v", tc.p.name, buffers)
			}
		}
	}

	// A last line both users hear ends the test, so a leak that arrived
	// late is read, and fails, before it.
	{
		s.network.Say("zeph", "#ada-only", "ada's last word")
		s.network.Say("zeph", "#bryn-only", "bryn's last word")
		s.network.Say("zeph", "#lounge", "goodbye both")
		for _, client := range []*ircClient{adaIRC, brynIRC} {
			client.expect("the last shared line", func(message ircmsg.Message) bool { return last(message) == "goodbye both" })
		}
		for _, client := range []*ircClient{adaManager, brynManager} {
			client.sync("the end")
		}
		adaWeb.next("message", contains("goodbye both"))
		brynWeb.next("message", contains("goodbye both"))
	}
}

func TestEndToEndIRCClientsAndTheWebClientShareOneUser(t *testing.T) {
	s := startSite(t)
	ada, bryn := s.ada, s.bryn
	s.network.Join("zeph", "#lounge")
	lounge := ada.buffer(t, "#lounge")
	heard := make(chan simnet.Heard, 64)
	s.network.OnHeard(func(h simnet.Heard) {
		select {
		case heard <- h:
		default:
		}
	})
	networkHeard := func(text string) simnet.Heard {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case got := <-heard:
				if got.Text == text {
					return got
				}
			case <-deadline:
				t.Fatalf("the network never heard %q", text)
			}
		}
	}

	modern := s.dial(t, "goguma")
	welcome := modern.signInBound("ada", ada.password, ada.network, "echo-message", "message-tags", "server-time", "batch", "labeled-response", "draft/chathistory", "draft/read-marker")
	if !has(welcome, "005", func(message ircmsg.Message) bool {
		return slices.Contains(message.Params, "BOUNCER_NETID="+strconv.FormatInt(int64(ada.network), 10))
	}) {
		t.Fatalf("the bound client was not told its network: %s", render(welcome))
	}
	legacy := s.dial(t, "irssi")
	legacy.signInPass("ada/simnet", ada.password)
	web := ada.web.stream("?notifications=1")
	brynIRC := s.dial(t, "weechat")
	brynIRC.signInPass("bryn/bnet", bryn.password)
	for _, client := range []*ircClient{modern, legacy, brynIRC} {
		client.sync("ready")
	}

	// A line from any client reaches the network and every other client.
	{
		modern.send("PRIVMSG #lounge :from goguma")
		echo, _ := modern.expect("the echo", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" })
		if last(echo) != "from goguma" || echo.Nick() != "ada" || !echo.HasTag("msgid") || !echo.HasTag("time") {
			t.Fatalf("the echo is %s", render([]ircmsg.Message{echo}))
		}
		if line := legacy.expectCommand("PRIVMSG"); last(line) != "from goguma" || line.HasTag("msgid") {
			t.Fatalf("the legacy client got %s", render([]ircmsg.Message{line}))
		}
		if m := web.message("from goguma"); !m.Self || m.Buffer != lounge.ID {
			t.Fatalf("the web client got %+v", m)
		}
		if got := networkHeard("from goguma"); got.From != "ada" || got.Target != "#lounge" {
			t.Fatalf("the network heard %+v", got)
		}

		legacy.send("PRIVMSG #lounge :from irssi")
		if line := modern.expectCommand("PRIVMSG"); last(line) != "from irssi" || line.Nick() != "ada" {
			t.Fatalf("the modern client got %s", render([]ircmsg.Message{line}))
		}
		legacy.quiet("no echo-message", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" })
		web.message("from irssi")
		networkHeard("from irssi")

		ada.web.expect("the web client sends", http.MethodPost, "api/buffers/"+strconv.FormatInt(int64(lounge.ID), 10)+"/messages", `{"text":"from the web","clientTag":"web-1"}`, http.StatusOK)
		for _, client := range []*ircClient{modern, legacy} {
			if line := client.expectCommand("PRIVMSG"); last(line) != "from the web" || line.Nick() != "ada" {
				t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{line}))
			}
		}
		networkHeard("from the web")
	}

	// Joins, topics, nick changes and parts reach every client.
	{
		legacy.send("JOIN #fresh")
		for _, client := range []*ircClient{modern, legacy} {
			if join := client.expectCommand("JOIN"); join.Params[0] != "#fresh" || join.Nick() != "ada" {
				t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{join}))
			}
			client.expectCommand("366")
		}
		web.next("buffer", contains(`"name":"#fresh"`))
		modern.send("TOPIC #fresh :a fresh topic")
		for _, client := range []*ircClient{modern, legacy} {
			if topic := client.expectCommand("TOPIC"); topic.Params[0] != "#fresh" || last(topic) != "a fresh topic" {
				t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{topic}))
			}
		}
		web.message("a fresh topic")
		legacy.send("NICK ada_")
		for _, client := range []*ircClient{modern, legacy} {
			if nick := client.expectCommand("NICK"); nick.Nick() != "ada" || last(nick) != "ada_" {
				t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{nick}))
			}
		}
		modern.send("NICK ada")
		for _, client := range []*ircClient{modern, legacy} {
			if nick := client.expectCommand("NICK"); nick.Nick() != "ada_" || last(nick) != "ada" {
				t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{nick}))
			}
		}
		modern.send("PART #fresh :done")
		for _, client := range []*ircClient{modern, legacy} {
			if part := client.expectCommand("PART"); part.Params[0] != "#fresh" || part.Nick() != "ada" {
				t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{part}))
			}
		}
		brynIRC.quiet("ada's channel changes", mentions("#fresh"))
	}

	// Raw command answers reach only the client that asked.
	{
		legacy.send("WHOIS zeph")
		if whois := legacy.expectCommand("311"); whois.Params[1] != "zeph" {
			t.Fatalf("WHOIS answered %s", render([]ircmsg.Message{whois}))
		}
		legacy.expectCommand("318")
		modern.send("MODE #lounge")
		if mode := modern.expectCommand("324"); mode.Params[1] != "#lounge" {
			t.Fatalf("MODE answered %s", render([]ircmsg.Message{mode}))
		}
		modern.quiet("legacy's WHOIS", func(message ircmsg.Message) bool { return message.Command == "311" || message.Command == "318" })
		legacy.quiet("modern's MODE", func(message ircmsg.Message) bool { return message.Command == "324" })
		brynIRC.quiet("ada's raw answers", func(message ircmsg.Message) bool {
			return slices.Contains([]string{"311", "318", "324"}, message.Command)
		})
	}

	// Chat history reads across sealed blocks.
	{
		s.network.SignIn("zeph", "zeph")
		base := domain.UnixMilli(time.Now().UTC().Add(-20 * time.Second).UnixMilli())
		var stored []domain.Message
		for n := 1; n <= 8; n++ {
			// Long, repetitive lines, so the block is smaller than the rows.
			text := fmt.Sprintf("line %d %s", n, strings.Repeat("and the river keeps running ", 6))
			s.network.SayTagged("zeph", "#lounge", text, map[string]string{"time": formatTime(base + domain.UnixMilli(n)*1000)})
			stored = append(stored, ada.stored(t, text))
		}
		// Blocks end at fixed ID spans, so sealing up to line 4 may take
		// more than one block.
		var records int
		for next := domain.MessageID(0); next < stored[3].ID; {
			sealed, err := ada.runtime.Store.Seal(t.Context(), history.SealRequest{Buffer: lounge.ID, Through: stored[3].ID, Cutoff: time.Now().Add(time.Hour)})
			if err != nil || sealed.Next <= next {
				t.Fatalf("sealing the first lines gave %+v after %d: %v", sealed, next, err)
			}
			next, records = sealed.Next, records+sealed.Records
		}
		if records == 0 {
			t.Fatal("no line was sealed")
		}
		modern.sync("seeded")
		modern.send("CHATHISTORY BEFORE #lounge msgid=" + stored[6].MsgID + " 5")
		if _, lines := modern.readBatch("chathistory"); !slices.Equal(texts(lines), []int{2, 3, 4, 5, 6}) {
			t.Fatalf("history across the sealed block is %s", render(lines))
		}
		modern.send("CHATHISTORY AFTER #lounge msgid=" + stored[1].MsgID + " 3")
		if _, lines := modern.readBatch("chathistory"); !slices.Equal(texts(lines), []int{3, 4, 5}) {
			t.Fatalf("history out of the sealed block is %s", render(lines))
		}
		brynIRC.sync("seeded")
	}

	// Read markers move between IRC and the web client.
	readAt := domain.UnixMilli(time.Now().UTC().UnixMilli())
	{
		s.network.SayTagged("zeph", "#lounge", "read me", map[string]string{"time": formatTime(readAt)})
		line, _ := modern.expect("the line to read", func(message ircmsg.Message) bool { return last(message) == "read me" })
		message := web.message("read me")
		modern.send("MARKREAD #lounge timestamp=" + tagOf(line, "time"))
		if marker := modern.expectCommand("MARKREAD"); last(marker) != "timestamp="+formatTime(message.Time) {
			t.Fatalf("MARKREAD answered %s", render([]ircmsg.Message{marker}))
		}
		var state domain.ReadState
		web.next("read", func(data string) bool {
			return json.Unmarshal([]byte(data), &state) == nil && state.Buffer == lounge.ID && state.ReadUpTo == message.ID
		})
		if state.Unread != 0 {
			t.Fatalf("reading in IRC left the web client with %+v", state)
		}
		legacy.quiet("the legacy client has no read markers", func(message ircmsg.Message) bool { return message.Command == "MARKREAD" })

		s.network.SayTagged("zeph", "#lounge", "read me on the web", map[string]string{"time": formatTime(readAt + 1000)})
		newer := web.message("read me on the web")
		modern.expect("the newer line", func(message ircmsg.Message) bool { return last(message) == "read me on the web" })
		ada.web.expect("the web client reads", http.MethodPut, "api/buffers/"+strconv.FormatInt(int64(lounge.ID), 10)+"/read", fmt.Sprintf(`{"upTo":%d}`, newer.ID), http.StatusOK)
		if marker := modern.expectCommand("MARKREAD"); marker.Params[0] != "#lounge" || last(marker) != "timestamp="+formatTime(newer.Time) {
			t.Fatalf("the web read reached IRC as %s", render([]ircmsg.Message{marker}))
		}
	}

	{
		s.network.SayTagged("zeph", "#lounge", "ada: are you there?", map[string]string{"time": formatTime(readAt + 2000)})
		line, _ := modern.expect("the mention", func(message ircmsg.Message) bool { return last(message) == "ada: are you there?" })
		web.next("notification", contains("are you there?"))
		modern.send("MARKREAD #lounge timestamp=" + tagOf(line, "time"))
		modern.expectCommand("MARKREAD")
		web.none("notification", nil, 3*pushHold)

		s.network.SayTagged("zeph", "#lounge", "ada: still there?", map[string]string{"time": formatTime(readAt + 3000)})
		web.next("notification", contains("still there?"))
	}
}

func TestEndToEndAutoAwayWaitsForEveryIRCAndWebClient(t *testing.T) {
	s := startSite(t)
	ctx := t.Context()
	ada, bryn := s.ada, s.bryn
	for _, p := range []*person{ada, bryn} {
		if err := p.runtime.Chat.SetAutoAway(ctx, domain.AutoAway{Enabled: true, Message: "gone", Delay: 1}); err != nil {
			t.Fatal(err)
		}
	}
	away := func(p *person) string { return s.network.AwayOf(p.nick) }
	// grace is a little longer than the one-second delay.
	const grace = 1500 * time.Millisecond
	stays := func(what, want string) {
		t.Helper()
		select {
		case <-time.After(grace):
		case <-ctx.Done():
			t.Fatal("the test ended while waiting")
		}
		if got := away(ada); got != want {
			t.Fatalf("%s: ada's away is %q, want %q", what, got, want)
		}
	}
	eventually(t, "auto away with nobody attached", func() bool { return away(ada) == "gone" && away(bryn) == "gone" })

	// A connection that has not bound to a network is not on any network,
	// as with soju: Goguma opens one per network for that.
	manager := s.dial(t, "goguma")
	manager.signInSASL("ada", ada.password, "soju.im/bouncer-networks")
	manager.sync("unbound")
	stays("an unbound client", "gone")

	client := s.dial(t, "irssi")
	client.signInPass("ada", ada.password)
	eventually(t, "the IRC client clearing auto away", func() bool { return away(ada) == "" })
	web := ada.web.stream("")
	client.send("QUIT")
	client.closed()
	stays("the web client is still attached", "")
	web.close()
	eventually(t, "auto away once the web client left too", func() bool { return away(ada) == "gone" })

	web = ada.web.stream("")
	eventually(t, "the web client clearing auto away", func() bool { return away(ada) == "" })
	client = s.dial(t, "irssi")
	client.signInPass("ada", ada.password)
	web.close()
	stays("the IRC client is still attached", "")

	client.send("AWAY :lunch")
	client.expectCommand("306")
	eventually(t, "the away message ada set", func() bool { return away(ada) == "lunch" })
	client.send("QUIT")
	client.closed()
	stays("ada's own away message outlasts the clients", "lunch")
	web = ada.web.stream("")
	stays("a web client keeps ada's own away message", "lunch")
	web.close()

	client = s.dial(t, "irssi")
	client.signInPass("ada", ada.password)
	client.send("AWAY")
	client.expectCommand("305")
	eventually(t, "ada back", func() bool { return away(ada) == "" })
	client.send("QUIT")
	client.closed()
	eventually(t, "auto away after ada came back and left", func() bool { return away(ada) == "gone" })

	if got := away(bryn); got != "gone" {
		t.Fatalf("ada's clients changed bryn's away to %q", got)
	}
}
