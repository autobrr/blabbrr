package autobrr

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type fixture struct {
	chat     *bouncer.Bouncer
	server   *simnet.Server
	address  string
	password string
	cert     *x509.Certificate
	store    *history.Store
	events   *hub.Subscription
}

func start(t testing.TB) fixture {
	t.Helper()
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	server.Join("Bot[", "#feed")
	server.Join("Other", "#private")
	return startListener(t, server, filepath.Join(t.TempDir(), "history.db"), "", zerolog.Nop())
}

func startListener(t testing.TB, server *simnet.Server, path, password string, log zerolog.Logger) fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	store, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	events := hub.New()
	feed := events.Subscribe(256)
	t.Cleanup(feed.Close)
	chat := bouncer.New(store, events, log, bouncer.Options{Autobrr: true})
	group, workers := errgroup.WithContext(ctx)
	group.Go(func() error { return chat.Run(workers) })
	group.Go(func() error { return store.Checkpoint(workers, func(err error) { t.Error(err) }) })
	t.Cleanup(func() {
		cancel()
		if err := group.Wait(); err != nil {
			t.Error(err)
		}
	})
	if password == "" {
		if _, err := chat.AddNetwork(ctx, domain.NetworkConfig{
			Name: "local", Address: server.Addr(), Nick: "reader",
			Channels: []domain.ChannelConfig{{Name: "#feed"}, {Name: "#private"}},
		}); err != nil {
			t.Fatal(err)
		}
		password, err = bouncer.IssueAutobrrGrant(ctx, store, "local", []string{"#feed"})
		if err != nil {
			t.Fatal(err)
		}
	}
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	tc, certificate := ts.TLS.Clone(), ts.Certificate()
	ts.Close()
	var network net.ListenConfig
	tcp, err := network.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := tls.NewListener(tcp, tc)
	group.Go(func() error { return serve(workers, listener, chat, log) })
	result := fixture{chat: chat, server: server, address: listener.Addr().String(), password: password, cert: certificate, store: store, events: feed}
	for range 2 {
		result.waitFor(t, func(m domain.Message) bool { return m.Kind == domain.KindJoin && m.Self })
	}
	return result
}

func (f fixture) waitFor(t testing.TB, match func(domain.Message) bool) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event := <-f.events.Events():
			if message, ok := event.(domain.MessageAppended); ok && match(message.Message) {
				return
			}
		case <-f.events.Lagged():
			t.Fatal("the test did not keep up with chat")
		case <-deadline.C:
			t.Fatal("no matching chat event")
		}
	}
}

type peer struct {
	net.Conn
	read  *bufio.Reader
	close func()
}

func (f fixture) dial(t testing.TB) peer {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(f.cert)
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(t.Context(), "tcp", f.address)
	if err != nil {
		t.Fatal(err)
	}
	closePeer := sync.OnceFunc(func() { _ = conn.Close() })
	t.Cleanup(closePeer)
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return peer{Conn: conn, read: bufio.NewReader(conn), close: closePeer}
}

func (f fixture) connect(t testing.TB, password string) peer {
	t.Helper()
	p := f.dial(t)
	p.send(t, "PASS "+password, "NICK observer", "USER observer s e observer")
	return p
}

func (p peer) send(t testing.TB, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if _, err := fmt.Fprintf(p.Conn, "%s\r\n", line); err != nil {
			t.Fatal(err)
		}
	}
}

func (p peer) expect(t testing.TB, parts ...string) {
	t.Helper()
	for _, part := range parts {
		line, err := p.read.ReadString('\n')
		if err != nil || !strings.HasSuffix(line, "\r\n") || !strings.Contains(line, part) {
			t.Fatalf("expected %q, got %q (%v)", part, line, err)
		}
	}
}

func (p peer) closed(t testing.TB) {
	t.Helper()
	defer p.close()
	line, err := p.read.ReadString('\n')
	var ne net.Error
	if len(line) != 0 || err == nil || (errors.As(err, &ne) && ne.Timeout()) {
		t.Fatalf("expected a closed connection, got %q (%v)", line, err)
	}
}

func TestAutobrrReceivesAnnouncementsAfterHistoryIsRefused(t *testing.T) {
	f := start(t)
	p := f.dial(t)
	p.send(t, "PASS "+f.password, "CAP LS 302", "CAP REQ draft/chathistory", "NICK observer", "USER observer s e observer")
	p.expect(t, ":blabbrr CAP * LS :\r\n", ":blabbrr CAP * NAK :draft/chathistory\r\n")
	p.send(t, "CAP END")
	p.expect(t, " 001 observer ", " 005 ", " 376 ")
	p.send(t, "JOIN #feed")
	p.expect(t, " JOIN #feed", " 353 ", " 366 ")
	f.server.Say("Bot[", "#feed", "live")
	p.expect(t, " PRIVMSG #feed :live\r\n")
}

func TestAutobrrRefusesCapabilityListsUntilCapEnd(t *testing.T) {
	f := start(t)
	p := f.dial(t)
	p.send(t, "PASS "+f.password, "CAP LS 302", "NICK observer", "USER observer s e observer")
	p.expect(t, ":blabbrr CAP * LS :\r\n")
	p.send(t, "CAP REQ :server-time draft/chathistory", "CAP REQ :", "CAP REQ")
	p.expect(t, ":blabbrr CAP * NAK :server-time draft/chathistory\r\n", ":blabbrr CAP * NAK :\r\n", ":blabbrr CAP * NAK :\r\n")
	p.send(t, "CAP END")
	p.expect(t, " 001 observer ")
}

func TestAutobrrKeepsRegistrationOpenAtTheNAKFrameLimit(t *testing.T) {
	f := start(t)
	for _, tc := range []struct {
		size int
		want string
	}{
		{490, strings.Repeat("a", 490)},
		{491, ""},
		{501, ""},
		{502, ""},
	} {
		t.Run(fmt.Sprintf("%d bytes", tc.size), func(t *testing.T) {
			p := f.dial(t)
			request := "CAP REQ " + strings.Repeat("a", tc.size)
			p.send(t, "PASS "+f.password, "CAP LS 302", request, "NICK observer", "USER observer s e observer")
			p.expect(t, ":blabbrr CAP * LS :\r\n", ":blabbrr CAP * NAK :"+tc.want+"\r\n")
			p.send(t, "CAP END")
			p.expect(t, " 001 observer ", " 005 ", " 376 ")
			p.send(t, "QUIT")
			p.closed(t)
		})
	}
}

func TestAutobrrReceivesOnlyNewAuthorizedAnnouncementsOverTLS(t *testing.T) {
	f := start(t)
	var sent atomic.Int64
	f.server.OnHeard(func(simnet.Heard) { sent.Add(1) })
	post := func(text string) {
		f.server.Say("Bot[", "#feed", text)
		f.waitFor(t, func(m domain.Message) bool { return m.Text == text })
	}
	post("before")
	bad := f.connect(t, "incorrect")
	bad.expect(t, " 464 ")
	bad.closed(t)
	p := f.connect(t, f.password)
	p.expect(t, " 001 observer ", " 005 observer CASEMAPPING=rfc1459 CHANTYPES=# ", " 376 observer ")
	p.send(t, "JOIN #private", "PRIVMSG #feed :injected", "JOIN #feed")
	p.expect(t, " 403 ", " 481 ", " JOIN #feed", " 353 observer = #feed ", " 366 observer #feed ")
	f.server.Say("Bot[", "reader", "direct")
	f.server.Say("Other", "#private", "not granted")
	f.server.Notice("Bot[", "#feed", "notice")
	f.server.SayTagged("Bot[", "#feed", "backfill", map[string]string{"batch": "old"})
	f.server.Say("Bot[", "#feed", "\x0304example\x0f release")
	post("next")
	p.expect(t, ":Bot[!b@b PRIVMSG #feed :\x0304example\x0f release\r\n", " PRIVMSG #feed :next\r\n")
	p.send(t, "PING :probe42")
	p.expect(t, "PONG :probe42")
	if sent.Load() != 0 {
		t.Fatal("the read-only connection sent upstream traffic")
	}
	if err := f.store.RevokeAutobrr(t.Context(), "local"); err != nil {
		t.Fatal(err)
	}
	post("after revocation")
	p.closed(t)
	again := f.connect(t, f.password)
	again.expect(t, " 464 ")
	post("still in chat")
}

func TestUpstreamLossClosesAutobrr(t *testing.T) {
	f := start(t)
	p := f.attach(t, f.password)
	f.server.DropConnections()
	p.closed(t)
	if stats := f.chat.Ingestion(); stats.Interruptions != 1 || stats.Failures != 0 {
		t.Fatalf("unreported delivery gap: %+v", stats)
	}
}

func TestListenerRequiresExplicitTLSConfiguration(t *testing.T) {
	for _, c := range []Config{{Listen: "127.0.0.1:0"}, {Cert: "c", Key: "k"}, {Listen: "127.0.0.1:0", Cert: "missing", Key: "missing"}} {
		if err := c.Serve(t.Context(), nil, zerolog.Nop()); err == nil {
			t.Fatal("started without a TLS identity")
		}
	}
	if err := (Config{}).Serve(t.Context(), nil, zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
}

func TestAutobrrWaitsForStartupButRejectsInvalidLoginsImmediately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		begin := time.Now()
		if _, err := awaitUpstream(ctx, func() (*bouncer.Feed, error) { return nil, bouncer.ErrAutobrrLogin }); !errors.Is(err, bouncer.ErrAutobrrLogin) || time.Since(begin) != 0 {
			t.Fatalf("rejected login took %s (%v)", time.Since(begin), err)
		}
		ready := new(bouncer.Feed)
		feed, err := awaitUpstream(ctx, func() (*bouncer.Feed, error) {
			if time.Since(begin) < time.Second {
				return nil, bouncer.ErrOffline
			}
			return ready, nil
		})
		if err != nil || feed != ready || time.Since(begin) >= registrationTimeout {
			t.Fatalf("could not wait for join: %s (%v)", time.Since(begin), err)
		}
		begin = time.Now()
		_, err = awaitUpstream(ctx, func() (*bouncer.Feed, error) { return nil, bouncer.ErrOffline })
		if !errors.Is(err, bouncer.ErrOffline) || time.Since(begin) >= registrationTimeout {
			t.Fatalf("missing upstream took %s (%v)", time.Since(begin), err)
		}
		short, cancel := context.WithTimeout(ctx, time.Millisecond)
		defer cancel()
		_, err = awaitUpstream(short, func() (*bouncer.Feed, error) { return nil, bouncer.ErrOffline })
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("registration ignored cancellation: %v", err)
		}
	})
}

func (f fixture) attach(t testing.TB, password string) peer {
	t.Helper()
	p := f.connect(t, password)
	p.expect(t, " 001 ", " 005 ", " 376 ")
	p.send(t, "JOIN #feed")
	p.expect(t, " JOIN #feed", " 353 ", " 366 ")
	return p
}

func TestAutobrrKeepsIdenticalChannelsOnDifferentNetworksSeparate(t *testing.T) {
	f := start(t)
	ctx := t.Context()
	other, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	other.Join("Bot[", "#feed")
	if _, err := f.chat.AddNetwork(ctx, domain.NetworkConfig{
		Name: "second", Address: other.Addr(), Nick: "reader",
		Channels: []domain.ChannelConfig{{Name: "#feed"}},
	}); err != nil {
		t.Fatal(err)
	}
	f.waitFor(t, func(m domain.Message) bool { return m.Kind == domain.KindJoin && m.Self })
	password, err := bouncer.IssueAutobrrGrant(ctx, f.store, "second", []string{"#feed"})
	if err != nil {
		t.Fatal(err)
	}
	local := f.attach(t, f.password)
	remote := f.attach(t, password)
	for i := range 32 {
		f.server.Say("Bot[", "#feed", fmt.Sprintf("local %d", i))
		other.Say("Bot[", "#feed", fmt.Sprintf("second %d", i))
	}
	for i := range 32 {
		local.expect(t, fmt.Sprintf(" PRIVMSG #feed :local %d\r\n", i))
		remote.expect(t, fmt.Sprintf(" PRIVMSG #feed :second %d\r\n", i))
	}
	if err := f.store.RevokeAutobrr(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	f.server.Say("Bot[", "#feed", "revoked")
	local.closed(t)
	other.Say("Bot[", "#feed", "still live")
	remote.expect(t, " PRIVMSG #feed :still live\r\n")
}

func TestAutobrrLogsRefusalsWithoutPasswordsOrRepeatedWarnings(t *testing.T) {
	var logs bytes.Buffer
	t.Run("bad passwords", func(t *testing.T) {
		server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(server.Close)
		f := startListener(t, server, filepath.Join(t.TempDir(), "history.db"), "", zerolog.New(zerolog.SyncWriter(&logs)))
		for i := range 3 {
			p := f.connect(t, fmt.Sprintf("disposable-wrong-%d", i))
			p.expect(t, " 464 ")
			p.closed(t)
		}
	})
	var warnings []string
	for line := range strings.Lines(logs.String()) {
		if strings.Contains(line, `"level":"warn"`) && strings.Contains(line, "autobrr") {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "password") || strings.Contains(logs.String(), "disposable") || strings.Contains(warnings[0], "local") {
		t.Errorf("expected a single warning about the refused autobrr password without credentials or network name, got %d warnings", len(warnings))
	}
}

func TestAutobrrKeepsMonitoringAfterNickRegistrationAndRestart(t *testing.T) {
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Accounts: map[string]string{"registered": "disposable"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	server.Join("Bot[", "#feed")
	path := filepath.Join(t.TempDir(), "history.db")
	var password string
	check := func(t *testing.T, f fixture) {
		t.Helper()
		reader := f.attach(t, password)
		reader.send(t, "JOIN #private")
		reader.expect(t, " 403 ")
		server.Say("Bot[", "#feed", "new")
		reader.expect(t, " PRIVMSG #feed :new\r\n")
	}
	if !t.Run("register", func(t *testing.T) {
		f := startListener(t, server, path, "", zerolog.Nop())
		password = f.password
		reader := f.attach(t, password)
		ctx := t.Context()
		room, err := f.store.Reader().BufferNamed(ctx, 1, "#feed")
		if err != nil {
			t.Fatal(err)
		}
		if sent, err := f.chat.Send(ctx, bouncer.SendRequest{Buffer: room.ID, Text: "/nick temporary", ClientTag: "rename"}); err != nil || sent.Note != "" {
			t.Fatalf("rename: %q, %v", sent.Note, err)
		}
		server.Say("Bot[", "#feed", "still here")
		reader.expect(t, " PRIVMSG #feed :still here\r\n")
		if _, err := f.chat.EditNetwork(ctx, 1, bouncer.NetworkEdit{Address: server.Addr(), Nick: "registered", AccountPassword: new("disposable")}); err != nil {
			t.Fatal(err)
		}
		reader.closed(t)
		check(t, f)
	}) {
		return
	}
	t.Run("restart", func(t *testing.T) {
		check(t, startListener(t, server, path, password, zerolog.Nop()))
	})
}

func TestAutobrrRestartsWithoutReplayingTheGap(t *testing.T) {
	f := start(t)
	p := f.attach(t, f.password)
	f.server.Say("Bot[", "#feed", "first")
	p.expect(t, " PRIVMSG #feed :first\r\n")
	p.send(t, "QUIT")
	p.closed(t)
	f.server.Say("Bot[", "#feed", "missed")
	f.waitFor(t, func(m domain.Message) bool { return m.Text == "missed" })
	back := f.attach(t, f.password)
	f.server.Say("Bot[", "#feed", "new")
	back.expect(t, " PRIVMSG #feed :new\r\n")
	if got := f.server.Members("#feed"); len(got) != 2 {
		t.Fatalf("autobrr changed upstream membership: %v", got)
	}
	f.server.Say("Bot[", "#feed", "after")
	f.waitFor(t, func(m domain.Message) bool {
		if m.Kind == domain.KindJoin || m.Kind == domain.KindPart {
			t.Errorf("unexpected upstream membership event: %+v", m)
		}
		return m.Text == "after"
	})
	back.expect(t, " PRIVMSG #feed :after\r\n")
}

func TestAutobrrLimitsFramesAndRefusesChannelKeys(t *testing.T) {
	f := start(t)
	p := f.connect(t, f.password)
	p.expect(t, " 001 ", " 005 ", " 376 ")
	p.send(t, "JOIN #feed key", "PING :still here")
	p.expect(t, " 475 ", "PONG :still here")
	p.send(t, "PING :"+strings.Repeat("x", maxFrame))
	p.closed(t)
}
