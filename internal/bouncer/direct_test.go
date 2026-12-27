package bouncer

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func directFixture(t *testing.T) (chat, *simnet.Server, SojuLogin) {
	t.Helper()
	return directFixtureWith(t, Options{})
}

func directFixtureWith(t *testing.T, options Options) (chat, *simnet.Server, SojuLogin) {
	t.Helper()
	started := startChatWith(t, simnet.Options{}, options)
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts:  map[string]string{"upstream": "different"},
		InviteBot: "Gate", InviteKey: "ok-crystal",
		Channels: []simnet.ChannelOptions{{Name: "#open"}, {Name: "#invite", InviteOnly: true}, {Name: "#locked", Key: "new-key"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, login := directProxy(t, server)
	return started, server, login
}

func directProxy(t *testing.T, server *simnet.Server) (*simnet.Server, SojuLogin) {
	t.Helper()
	host, port, err := net.SplitHostPort(server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts: map[string]string{"reader": "for-soju-only"},
		Upstreams: []simnet.Upstream{{Name: "Example", Host: host, Port: n, Nick: "tester", Username: "ident", Realname: "Test Reader",
			Channels: []string{"#open [joined]", "#invite [joined, detached]", "#gone [parted]", "#locked [joined]"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return proxy, SojuLogin{Address: proxy.Addr(), Username: "reader", Password: "for-soju-only"}
}

func reviewDirect(t *testing.T, s chat, login SojuLogin) SojuReview {
	t.Helper()
	review, err := s.bouncer.ReviewSoju(t.Context(), login, "1", "Example")
	if err != nil {
		t.Fatal(err)
	}
	if !review.Complete || review.Token == "" || review.Nick != "tester" || review.Username != "ident" || review.Realname != "Test Reader" {
		t.Fatal("missing connection details")
	}
	return review
}

func reviewedDirect(review SojuReview) DirectRequest {
	return DirectRequest{Token: review.Token, Target: review.Targets[0].ID, Address: review.Address, TLS: review.TLS, Nick: review.Nick, Username: review.Username, Realname: review.Realname, Account: "upstream", AccountPassword: "different", BackedUp: true, Paused: true, Channels: []DirectChannel{{Name: "#open"}, {Name: "#locked", Key: "new-key"}}}
}

func TestDirectMoveKeepsHistoryAcrossFailedAttemptsAndReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	s, server, login := directFixture(t)
	old := domain.NetworkConfig{Name: "My network", Address: login.Address, Nick: "old", Account: "reader/Example@blabbrr", Upstream: "localhost", Disabled: true,
		Ignored: []string{"bots"}, Secrets: domain.NetworkSecrets{AccountPassword: login.Password, ServerPassword: "old-pass", ChannelKeys: map[string]string{"#locked": "old-key"}},
		Channels: []domain.ChannelConfig{{Name: "#OPEN", Muted: true}, {Name: "#closed"}, {Name: "#local"}}}
	old.AddInvite("OldBot do-not-copy", false)
	old.AddInvite("OldBot do-not-send", true)
	saved, err := s.bouncer.AddNetwork(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	room, _, err := s.bouncer.store.EnsureBuffer(ctx, saved.ID, "#OPEN", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	hidden, _, err := s.bouncer.store.EnsureBuffer(ctx, saved.ID, "#closed", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.bouncer.store.SetBufferClosed(ctx, hidden.ID, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	msg, err := s.bouncer.store.Append(ctx, history.Draft{Buffer: room.ID, Kind: domain.KindMessage, Time: domain.UnixMilli(now.Add(-time.Hour).UnixMilli()), Nick: "peer", Text: "keepsake before " + strings.Repeat("compress ", 128)})
	if err != nil {
		t.Fatal(err)
	}
	id := msg[0].ID
	if err := s.bouncer.Bookmark(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.bouncer.SetRead(ctx, room.ID, domain.ReadChange{UpTo: id}); err != nil {
		t.Fatal(err)
	}
	sealed, err := s.bouncer.store.Seal(ctx, history.SealRequest{Buffer: room.ID, Through: id, Cutoff: now.Add(time.Hour)})
	if err != nil || sealed.Records != 1 {
		t.Fatalf("sealed %+v: %v", sealed, err)
	}
	review := reviewDirect(t, s, login)
	if len(review.Targets) != 1 || review.Targets[0].ID != saved.ID || review.Targets[0].Name != old.Name {
		t.Fatalf("targets %+v", review.Targets)
	}
	joins := []string{}
	for _, ch := range review.Targets[0].Channels {
		if ch.Join {
			joins = append(joins, domain.Fold(ch.Name))
		}
	}
	slices.Sort(joins)
	hiddenLeftover := slices.ContainsFunc(review.Targets[0].Channels, func(ch SojuRoom) bool { return ch.Name == "#closed" })
	if !slices.Equal(joins, []string{"#locked", "#open"}) || len(review.Targets[0].Channels) != 5 || hiddenLeftover {
		t.Fatalf("unexpected default joins %+v", review.Targets)
	}
	request := reviewedDirect(review)
	savedConfig := func() domain.NetworkConfig {
		networks, err := s.bouncer.store.Networks(ctx)
		if err != nil || len(networks) != 2 {
			t.Fatalf("network count %d: %v", len(networks), err)
		}
		for _, n := range networks {
			if n.ID == saved.ID {
				return n.Config
			}
		}
		t.Fatal("missing original network")
		return domain.NetworkConfig{}
	}
	server.Hold("occupied")
	for _, check := range []struct {
		name, reason string
		change       func(*DirectRequest)
	}{
		{"backup", "back up", func(d *DirectRequest) { d.BackedUp = false }},
		{"paused", "pause", func(d *DirectRequest) { d.Paused = false }},
		{"scope", "network changed", func(d *DirectRequest) { d.Target = 0 }},
		{"login", "could not stay connected", func(d *DirectRequest) { d.AccountPassword = "invalid" }},
		{"occupied nick", "nick is unavailable", func(d *DirectRequest) { d.Nick = "occupied" }},
		{"missing key", "could not join #locked", func(d *DirectRequest) { d.Channels[1].Key = "" }},
		{"missing key despite invite", "could not join #locked", func(d *DirectRequest) {
			d.InviteCommands = []string{"Gate enter #open tester ok-crystal"}
			d.Channels[1].Key = ""
		}},
		{"invite to a channel", "invite needs a bot nick", func(d *DirectRequest) { d.InviteCommands = []string{"#channel enter #invite tester IRCKEY"} }},
		{"missing invite value", "every", func(d *DirectRequest) {
			d.InviteCommands = []string{"Gate link ${secret:missing}"}
		}},
		{"expanded invite too long", "one IRC line", func(d *DirectRequest) {
			d.InviteCommands = []string{"Gate link ${secret:large}"}
			d.InviteSecrets = map[string]string{"large": strings.Repeat("ø", 245)}
		}},
		{"partially joined", "could not join #invite", func(d *DirectRequest) { d.Channels[1].Name = "#invite" }},
		{"two channels missing", "could not join #invite, #locked", func(d *DirectRequest) {
			d.Channels[1].Key = ""
			d.Channels = append(d.Channels, DirectChannel{Name: "#invite"})
		}},
	} {
		t.Run(check.name, func(t *testing.T) {
			d := request
			d.Channels = slices.Clone(d.Channels)
			check.change(&d)
			if _, err := s.bouncer.MoveSoju(ctx, d); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), check.reason) || strings.Contains(err.Error(), "for-soju-only") {
				t.Fatalf("want a refused move with %q, got %v", check.reason, err)
			}
			if !reflect.DeepEqual(old, savedConfig()) {
				t.Fatal("a failed check changed the saved binding")
			}
			current, err := s.reader.Buffer(ctx, room.ID)
			if err != nil || current.Newest != id || current.ReadUpTo != id {
				t.Fatal("failed attempt wrote to history")
			}
			waitForMemberToLeave(t, server, "#open", request.Nick)
		})
	}
	status, err := s.bouncer.MoveSoju(ctx, request)
	if err != nil || status.ID != saved.ID || status.Name != old.Name || status.Phase != domain.PhaseReady || status.Nick != request.Nick {
		t.Fatalf("move %+v: %v", status, err)
	}
	direct := savedConfig()
	if direct.Address != server.Addr() || direct.Upstream != "" || direct.Disabled || direct.Username != "ident" || direct.Realname != "Test Reader" || direct.Account != "upstream" || !slices.Equal(direct.Ignored, old.Ignored) || direct.Secrets.AccountPassword != "different" || direct.Secrets.ServerPassword != "" || len(direct.Invites)+len(direct.Secrets.Commands) != 0 || len(direct.Secrets.ChannelKeys) != 1 || direct.Secrets.ChannelKeys["#locked"] != "new-key" {
		t.Fatal("direct settings missing or old credentials retained")
	}
	if _, err := s.bouncer.MoveSoju(ctx, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("replayed move: %v", err)
	}
	if again, err := s.bouncer.ImportSoju(ctx, login, []string{"Example"}, false); err != nil || len(again) > 0 {
		t.Fatal("offered to re-import a moved network")
	}
	server.Join("peer", "#open")
	server.Say("peer", "#open", "keepsake after")
	s.waitFor(t, "new chat on the original buffer", func(e domain.Event) bool {
		line, ok := e.(domain.MessageAppended)
		return ok && line.Message.Buffer == room.ID && line.Message.Text == "keepsake after"
	})
	found, err := s.reader.Search(ctx, history.SearchRequest{Scope: room.ID, Text: "keepsake", Limit: 10})
	if err != nil || len(found.Hits) != 2 || found.Hits[1].ID != id {
		t.Fatalf("old and new search: %+v %v", found, err)
	}
	after, err := s.reader.Buffer(ctx, room.ID)
	if err != nil || after.ReadUpTo != id || !after.Muted {
		t.Fatalf("lost existing room settings %+v %v", after, err)
	}
	marks, err := s.reader.Bookmarks(ctx)
	if err != nil || !slices.Contains(marks, id) {
		t.Fatal("missing bookmark")
	}
	closed, err := s.reader.Buffer(ctx, hidden.ID)
	if err != nil || !closed.Closed {
		t.Fatal("reopened hidden channel")
	}
	if _, err := s.bouncer.SetConnected(ctx, saved.ID, false); err != nil {
		t.Fatal(err)
	}
	waitForMemberToLeave(t, server, "#locked", request.Nick)
	if _, err := s.bouncer.SetConnected(ctx, saved.ID, true); err != nil {
		t.Fatal(err)
	}
	s.waitFor(t, "reconnected with the direct channel key", func(e domain.Event) bool {
		line, ok := e.(domain.MessageAppended)
		return ok && line.Message.Self && line.Message.Kind == domain.KindJoin && slices.Contains(server.Members("#locked"), "tester")
	})
}

func TestDirectMoveRequiresAnExplicitCurrentBinding(t *testing.T) {
	s, _, login := directFixture(t)
	ctx := t.Context()
	newReview := reviewDirect(t, s, login)
	if len(newReview.Targets) != 1 || newReview.Targets[0].ID != 0 {
		t.Fatal("must offer a new network")
	}
	ids := []domain.NetworkID{}
	for _, name := range []string{"First", "Second"} {
		saved, err := s.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: name, Address: login.Address, Account: "reader/Example@" + name, Nick: "tester", Disabled: true, Secrets: domain.NetworkSecrets{AccountPassword: login.Password}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, saved.ID)
	}
	if _, err := s.bouncer.MoveSoju(ctx, reviewedDirect(newReview)); !errors.Is(err, errReviewAgain) {
		t.Fatalf("new connection became ambiguous: %v", err)
	}
	both := reviewDirect(t, s, login)
	if len(both.Targets) != 2 || both.Targets[0].ID != ids[0] || both.Targets[1].ID != ids[1] {
		t.Fatal("missing choices")
	}
	requested := reviewedDirect(both)
	requested.Target = 0
	if _, err := s.bouncer.MoveSoju(ctx, requested); !errors.Is(err, errReviewAgain) {
		t.Fatalf("no selection: %v", err)
	}
	if _, err := s.bouncer.EditNetwork(ctx, ids[0], NetworkEdit{Address: login.Address, Account: "reader/Example@First", Nick: "newNick"}); err != nil {
		t.Fatal(err)
	}
	requested.Target = ids[0]
	if _, err := s.bouncer.MoveSoju(ctx, requested); !errors.Is(err, errReviewAgain) {
		t.Fatalf("overwrote a newer edit: %v", err)
	}
	requested = reviewedDirect(reviewDirect(t, s, login))
	requested.Target = ids[1]
	moved, err := s.bouncer.MoveSoju(ctx, requested)
	if err != nil || moved.ID != ids[1] {
		t.Fatalf("move %+v: %v", moved, err)
	}
	untouched, err := s.bouncer.NetworkSettings(ctx, ids[0])
	if err != nil || untouched.Nick != "newNick" || untouched.Address != login.Address || !untouched.HasAccountPassword {
		t.Fatal("changed the other connection")
	}
}

func TestLateSojuLookupKeepsTheMovedNetworkDirect(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	s := startChat(t)
	var hold atomic.Bool
	started, resume := make(chan struct{}), make(chan struct{})
	proxy, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		Accounts:  map[string]string{"reader": "for-soju-only"},
		Upstreams: []simnet.Upstream{{Name: "Example", Host: "irc.example.test", Nick: "tester", Channels: []string{"#open [joined]"}}},
		Registration: func(command string, _ []string) {
			if command == "USER" && hold.Swap(false) {
				close(started)
				select {
				case <-resume:
				case <-ctx.Done():
				}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	login := SojuLogin{Address: proxy.Addr(), Username: "reader", Password: "for-soju-only"}
	for _, name := range []string{"First", "Second"} {
		_, err := s.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: name, Address: login.Address, Nick: "old", Account: "reader/Example@" + name, Disabled: true, Secrets: domain.NetworkSecrets{AccountPassword: login.Password}})
		if err != nil {
			t.Fatal(err)
		}
	}
	review, err := s.bouncer.ReviewSoju(ctx, login, "1", "Example")
	if err != nil {
		t.Fatal(err)
	}
	hold.Store(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.bouncer.findUpstreams(ctx)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("lookup did not start")
	}
	d := DirectRequest{Token: review.Token, Target: review.Targets[0].ID, Nick: review.Nick, Address: s.server.Addr(), BackedUp: true, Paused: true, Channels: []DirectChannel{{Name: "#open"}}}
	if _, err := s.bouncer.MoveSoju(ctx, d); err != nil {
		t.Fatal(err)
	}
	close(resume)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("lookup did not finish")
	}
	if _, err := IssueAutobrrGrant(ctx, s.bouncer.store, "First", []string{"#open"}); err != nil {
		t.Errorf("the switched connection no longer counts as direct: %v", err)
	}
	saved, err := s.bouncer.store.Networks(ctx)
	if err != nil || !slices.ContainsFunc(saved, func(n domain.Network) bool {
		return n.ID == review.Targets[1].ID && n.Config.Upstream == "irc.example.test"
	}) {
		t.Errorf("the unchanged soju connection missed the lookup: %v", err)
	}
}

func TestDirectMoveNeverForwardsTheSojuLoginAndSurvivesAColdStart(t *testing.T) {
	_, _, login := directFixture(t)
	var users, joins, unexpected atomic.Int32
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Registration: func(command string, params []string) {
		switch command {
		case "USER":
			if len(params) != 4 || params[0] != "ident" || params[3] != "Test Reader" {
				unexpected.Add(1)
			}
			users.Add(1)
		case "JOIN":
			if !slices.Equal(params, []string{"#open"}) {
				unexpected.Add(1)
			}
			joins.Add(1)
		default:
			unexpected.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "move.db")
	var id domain.NetworkID
	var room domain.BufferID
	for _, stage := range []string{"through soju", "direct", "reopened"} {
		if !t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			store, err := history.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := store.Close(context.WithoutCancel(ctx)); err != nil {
					t.Error(err)
				}
			}()
			b := New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
			run, cancel := context.WithCancel(ctx)
			go func() {
				if err := b.Run(run); err != nil {
					t.Error(err)
				}
			}()
			defer func() { cancel(); <-b.stopped }()
			snap, events, err := b.Watch(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer events.Close()
			s := chat{bouncer: b, reader: store.Reader(), events: events}
			if stage == "through soju" {
				statuses, err := b.ImportSoju(ctx, login, []string{"Example"}, false)
				if err != nil || len(statuses) != 1 {
					t.Fatalf("could not import %v", err)
				}
				id = statuses[0].ID
				selected, _, err := store.EnsureBuffer(ctx, id, "#open", domain.BufferChannel, false)
				room = selected.ID
				if err != nil {
					t.Fatal(err)
				}
				d := reviewedDirect(reviewDirect(t, s, login))
				d.AccountPassword = "invalid"
				if _, err := b.MoveSoju(ctx, d); !errors.Is(err, ErrInvalid) {
					t.Fatalf("bad password: %v", err)
				}
				return
			}
			if stage == "direct" {
				current, err := b.NetworkSettings(ctx, id)
				if err != nil || current.Address != login.Address || !current.HasAccountPassword || !current.Connected {
					t.Fatal("failed move damaged the saved login")
				}
				d := reviewedDirect(reviewDirect(t, s, login))
				d.Address = server.Addr()
				d.Account, d.AccountPassword = "", ""
				d.Channels = []DirectChannel{{Name: "#open"}}
				if moved, err := b.MoveSoju(ctx, d); err != nil || moved.ID != id {
					t.Fatalf("direct login %+v %v", moved, err)
				}
			} else {
				if len(snap.Networks) != 1 || snap.Networks[0].ID != id {
					t.Fatal("connection not restored")
				}
				discovered, err := b.SojuNetworks(ctx, login)
				if err != nil || len(discovered) != 1 || !discovered[0].Direct || !discovered[0].Added {
					t.Fatal("lost direct binding")
				}
			}
			s.waitFor(t, "joining the original conversation", func(e domain.Event) bool {
				a, ok := e.(domain.MessageAppended)
				return ok && a.Message.Self && a.Message.Buffer == room && a.Message.Kind == domain.KindJoin
			})
		}) {
			return
		}
	}
	if users.Load() != 2 || joins.Load() != 2 || unexpected.Load() != 0 {
		t.Errorf("USER %d JOIN %d unexpected commands or identities %d", users.Load(), joins.Load(), unexpected.Load())
	}
}

func TestDirectMoveNewNetworkChecksAllChannelKeys(t *testing.T) {
	s, server, login := directFixture(t)
	ctx := t.Context()
	d := reviewedDirect(reviewDirect(t, s, login))
	missing := d
	missing.Channels = []DirectChannel{{Name: "#open"}, {Name: "#locked"}}
	if _, err := s.bouncer.MoveSoju(ctx, missing); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "could not join #locked") {
		t.Fatalf("want a refused join to #locked, got %v", err)
	}
	snap, err := s.bouncer.Snapshot(ctx)
	if err != nil || len(snap.Networks) != 1 || len(snap.Buffers) != 2 {
		t.Fatal("failed trial created a network or a buffer")
	}
	waitForMemberToLeave(t, server, "#open", d.Nick)
	moved, err := s.bouncer.MoveSoju(ctx, d)
	if err != nil || moved.ID == 0 || moved.Name != "Example" || moved.Nick != d.Nick || !slices.Contains(server.Members("#locked"), d.Nick) {
		t.Fatalf("create %+v %v", moved, err)
	}
	snap, err = s.bouncer.Snapshot(ctx)
	if err != nil || len(snap.Networks) != 2 || len(snap.Buffers) != 5 {
		t.Fatal("missing network or channel")
	}
}

func TestDirectMoveRespectsTheServersCaseMapping(t *testing.T) {
	for _, test := range []struct {
		name, mapping, nick, part, last string
		failure                         string
	}{
		{"another user parts", "ascii", "reader[a]", "reader{a}", "#invite[a]", ""},
		{"accepted spelling", "ascii", "Reader[a]", "other", "#invite[a]", ""},
		{"self parts", "ascii", "reader[a]", "READER[a]", "#invite[a]", "membership changed"},
		{"equivalent user parts", "rfc1459", "reader[a]", "reader{a}", "#invite[a]", "membership changed"},
		{"different nick", "ascii", "reader{a}", "other", "#invite[a]", "nick is unavailable"},
		{"different channel", "ascii", "reader[a]", "other", "#invite{a}", "could not join #invite[a]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
			defer cancel()
			s, _, login := directFixture(t)
			server, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				conn, err := server.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				lines := bufio.NewScanner(conn)
				for lines.Scan() {
					line := lines.Text()
					switch {
					case strings.HasPrefix(line, "QUIT") && test.failure == "":
						return
					case strings.HasPrefix(line, "CAP LS"):
						fmt.Fprint(conn, ":server CAP * LS :\r\n")
					case strings.HasPrefix(line, "CAP REQ "):
						fmt.Fprintf(conn, ":server CAP * NAK :%s\r\n", strings.TrimPrefix(line, "CAP REQ "))
					case line == "CAP END":
						fmt.Fprintf(conn, ":server 001 %[1]s :Welcome\r\n:server 005 %[1]s CASEMAPPING=%[2]s :supported\r\n:server 422 %[1]s :no MOTD\r\n", test.nick, test.mapping)
					case strings.HasPrefix(line, "JOIN #open"):
						fmt.Fprintf(conn, ":%s!u@host JOIN #open\r\n", test.nick)
					case strings.HasPrefix(line, "JOIN #invite"):
						fmt.Fprintf(conn, ":%s!u@host PART #open\r\n:%s!u@host JOIN %s\r\n", test.part, test.nick, test.last)
						if test.last != "#invite[a]" {
							fmt.Fprint(conn, ":server 475 reader[a] #invite[a] :Bad key\r\n")
						}
					}
				}
			}()
			d := reviewedDirect(reviewDirect(t, s, login))
			d.Address, d.Nick, d.Account, d.AccountPassword = server.Addr().String(), "reader[a]", "", ""
			d.Channels = []DirectChannel{{Name: "#open"}, {Name: "#invite[a]"}}
			moved, err := s.bouncer.MoveSoju(ctx, d)
			if test.failure == "" && err != nil || test.failure != "" && (!errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), test.failure)) {
				t.Fatalf("switch returned %v, want %q", err, test.failure)
			}
			if err != nil {
				select {
				case <-closed:
				case <-time.After(500 * time.Millisecond):
					t.Fatal("the failed trial left the socket open when the server ignored QUIT")
				}
				return
			}
			event := s.waitFor(t, "the direct connection", func(event domain.Event) bool {
				change, ok := event.(domain.NetworkChanged)
				return ok && change.Status.ID == moved.ID && change.Status.Phase == domain.PhaseReady
			})
			published := event.(domain.NetworkChanged).Status
			if test.mapping == "ascii" {
				room, err := s.bouncer.joinChannel(ctx, moved.ID, "#invite{a}", "", true)
				if room != 0 || !errors.Is(err, ErrRefused) {
					t.Fatalf("distinct channel colliding with #invite[a] opened %d with error %v", room, err)
				}
			}
			saved, err := s.bouncer.NetworkSettings(ctx, moved.ID)
			if err != nil || moved.Nick != test.nick || published.Nick != test.nick || saved.Nick != d.Nick {
				t.Fatalf("nick in response %q, event %q, settings %q: %v", moved.Nick, published.Nick, saved.Nick, err)
			}
		})
	}
}

type hostChangeCase struct {
	name           string
	hostChanges    []string
	early          string
	serverJoins    bool
	serverJoinsOne bool
	refuseForever  bool
	invites        []string
	refusal        int
}

const servicesLogin = ":server 900 tester tester!u@cloaked.example.org tester :You are now logged in as tester\r\n:server 396 tester cloaked.example.org :is now your displayed host\r\n"

var hostChangeCases = []hostChangeCase{
	{name: "server joins after a displayed host", hostChanges: []string{":server 396 tester cloaked.example.org :is now your displayed host\r\n"}, serverJoins: true},
	{name: "join accepted after a host change", hostChanges: []string{":tester!u@host CHGHOST u cloaked.example.org\r\n"}, serverJoins: false},
	{name: "server joins after the ident and then the host change", hostChanges: []string{":tester!u@host CHGHOST ident host\r\n", ":tester!ident@host CHGHOST ident cloaked.example.org\r\n"}, serverJoins: true},
	{name: "join accepted after the ident and then the host change", hostChanges: []string{":tester!u@host CHGHOST u2 host\r\n", ":tester!u2@host CHGHOST u2 cloaked.example.org\r\n"}, serverJoins: false},
	{name: "join accepted after a services login on an invite-command network", hostChanges: []string{servicesLogin}, invites: []string{"Services identify fixture-only"}, refusal: 477},
	{name: "invite-only refusal before a services login on an invite-command network", hostChanges: []string{servicesLogin}, invites: []string{"Services identify fixture-only"}, refusal: 473},
	{name: "server joins one channel and the retry the other after a cloak and then the account host", early: ":server 396 tester generic.example.org :is now your displayed host\r\n", hostChanges: []string{":server 396 tester cloaked.example.org :is now your displayed host\r\n"}, serverJoinsOne: true, invites: []string{"Bot invite fixture-only"}, refusal: 473},
}

type hostChangeServer struct {
	hostChange hostChangeCase
	channels   []string
	joinDelay  time.Duration
	listener   net.Listener
	joins      atomic.Int32
	refusals   atomic.Int32
	mu         guard.Mutex
	current    *hostChangeConn
}

type hostChangeConn struct {
	conn     net.Conn
	mu       guard.Mutex
	stage    int
	refused  int
	joined   map[string]bool
	refusals int
}

func listenHostChange(t *testing.T, hostChange hostChangeCase, joinDelay time.Duration, channels ...string) *hostChangeServer {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server := &hostChangeServer{hostChange: hostChange, channels: channels, joinDelay: joinDelay, listener: listener}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			c := &hostChangeConn{conn: conn, joined: make(map[string]bool)}
			server.mu.Lock()
			server.current = c
			server.mu.Unlock()
			go server.serve(c)
		}
	}()
	return server
}

func (s *hostChangeServer) write(line string) {
	s.mu.Lock()
	c := s.current
	s.mu.Unlock()
	if c != nil {
		c.mu.Lock()
		fmt.Fprint(c.conn, line)
		c.mu.Unlock()
	}
}

func (s *hostChangeServer) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil {
		_ = s.current.conn.Close()
	}
}

func (s *hostChangeServer) joinLocked(c *hostChangeConn, channel string) {
	if c.joined[channel] {
		return
	}
	c.joined[channel] = true
	fmt.Fprintf(c.conn, ":tester!u@cloaked.example.org JOIN %[1]s\r\n:server 353 tester = %[1]s :tester Announcer\r\n:server 366 tester %[1]s :End of /NAMES list.\r\n", channel)
}

func (s *hostChangeServer) serverJoinLocked(c *hostChangeConn) {
	s.joinLocked(c, "#lobby")
	channels := s.channels
	if s.hostChange.serverJoinsOne {
		channels = channels[len(channels)-1:]
	}
	for _, channel := range channels {
		s.joinLocked(c, channel)
	}
}

func (s *hostChangeServer) serverJoin(c *hostChangeConn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.serverJoinLocked(c)
}

func (s *hostChangeServer) serve(c *hostChangeConn) {
	defer c.conn.Close()
	lines := bufio.NewScanner(c.conn)
	for lines.Scan() {
		line := lines.Text()
		c.mu.Lock()
		switch {
		case strings.HasPrefix(line, "CAP LS"):
			fmt.Fprint(c.conn, ":server CAP * LS :chghost\r\n")
		case strings.HasPrefix(line, "CAP REQ "):
			fmt.Fprintf(c.conn, ":server CAP * ACK :%s\r\n", strings.TrimPrefix(line, "CAP REQ :"))
		case line == "CAP END":
			fmt.Fprint(c.conn, ":server 001 tester :Welcome\r\n:server 422 tester :no MOTD\r\n")
		case strings.HasPrefix(line, "PING "):
			fmt.Fprintf(c.conn, ":server PONG server %s\r\n", strings.TrimPrefix(line, "PING "))
		case strings.HasPrefix(line, "JOIN "):
			s.joins.Add(1)
			channel := strings.Fields(line)[1]
			changes := s.hostChange.hostChanges
			switch {
			case c.joined[channel]:
				fmt.Fprintf(c.conn, ":server 443 tester tester %s :is already on channel\r\n", channel)
			case c.stage == len(changes) && !s.hostChange.serverJoins && !s.hostChange.refuseForever:
				s.joinLocked(c, channel)
			default:
				if c.refusals == 0 {
					fmt.Fprint(c.conn, s.hostChange.early)
				}
				s.refusals.Add(1)
				c.refusals++
				fmt.Fprintf(c.conn, ":server %d tester %s :Cannot join channel yet\r\n", cmp.Or(s.hostChange.refusal, []int{474, 477, 475}[c.refusals%3]), channel)
				if c.stage == len(changes) {
					break
				}
				if c.refused++; c.refused < len(s.channels) {
					break
				}
				fmt.Fprint(c.conn, changes[c.stage])
				c.stage, c.refused = c.stage+1, 0
				if c.stage == len(changes) && (s.hostChange.serverJoins || s.hostChange.serverJoinsOne) {
					if s.joinDelay == 0 {
						s.serverJoinLocked(c)
					} else {
						time.AfterFunc(s.joinDelay, func() { s.serverJoin(c) })
					}
				}
			}
		}
		c.mu.Unlock()
	}
}

func TestDirectMoveWaitsForJoinsAfterAHostChange(t *testing.T) {
	for _, test := range hostChangeCases {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
			defer cancel()
			s, _, login := directFixture(t)
			server := listenHostChange(t, test, 0, "#announce", "#chat")
			d := reviewedDirect(reviewDirect(t, s, login))
			d.Address, d.Account, d.AccountPassword = server.listener.Addr().String(), "", ""
			d.Channels = []DirectChannel{{Name: "#announce"}, {Name: "#chat"}}
			d.InviteCommands = test.invites
			moved, err := s.bouncer.MoveSoju(ctx, d)
			if err != nil || moved.Phase != domain.PhaseReady {
				t.Fatalf("switch returned %+v: %v", moved, err)
			}
			want := int32(2 * (1 + len(test.hostChanges)))
			for server.joins.Load() < want {
				select {
				case <-ctx.Done():
					t.Fatalf("sent %d joins, want %d: one refused and one retried after each host change per channel", server.joins.Load(), want)
				case <-time.After(5 * time.Millisecond):
				}
			}
		})
	}
}

func TestDirectMoveFailsAfterTheWaitWhenEveryRetryIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	s, _, login := directFixture(t)
	refusing := hostChangeCases[3]
	refusing.refuseForever = true
	server := listenHostChange(t, refusing, 0, "#announce", "#chat")
	d := reviewedDirect(reviewDirect(t, s, login))
	d.Address, d.Account, d.AccountPassword = server.listener.Addr().String(), "", ""
	d.Channels = []DirectChannel{{Name: "#announce"}, {Name: "#chat"}}
	started := time.Now()
	if _, err := s.bouncer.MoveSoju(ctx, d); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "could not join #announce, #chat") {
		t.Fatalf("want both channels named, got %v", err)
	}
	if waited := time.Since(started); waited < refusedJoinWait {
		t.Fatalf("failed after %v, before the wait of %v", waited, refusedJoinWait)
	}
	if joins := server.joins.Load(); joins != 6 {
		t.Fatalf("sent %d joins, want one refused and one retried after each host change per channel", joins)
	}
}

func TestServerJoinsRestoreMembershipAndTheFeedAfterEachReconnect(t *testing.T) {
	for _, test := range hostChangeCases {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*waitLimit)
			defer cancel()
			s, _, login := directFixtureWith(t, Options{Autobrr: true})
			server := listenHostChange(t, test, 150*time.Millisecond, "#announce", "#chat")
			d := reviewedDirect(reviewDirect(t, s, login))
			d.Address, d.Account, d.AccountPassword = server.listener.Addr().String(), "", ""
			d.Channels = []DirectChannel{{Name: "#announce"}, {Name: "#chat"}}
			d.InviteCommands = test.invites
			moved, err := s.bouncer.MoveSoju(ctx, d)
			if err != nil {
				t.Fatalf("switch: %v", err)
			}
			password, err := IssueAutobrrGrant(ctx, s.bouncer.store, moved.Name, []string{"#announce"})
			if err != nil {
				t.Fatalf("grant for the switched channel: %v", err)
			}
			buffers, err := s.reader.Buffers(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var rooms []domain.BufferID
			for _, name := range []string{"#announce", "#chat"} {
				index := slices.IndexFunc(buffers, func(b domain.Buffer) bool { return b.Network == moved.ID && b.Name == name })
				if index < 0 {
					t.Fatalf("the switched channel %s has no room", name)
				}
				rooms = append(rooms, buffers[index].ID)
			}
			for round := range 3 {
				var feed *Feed
				for feed == nil {
					feed, err = s.bouncer.OpenFeed(ctx, password)
					if errors.Is(err, ErrOffline) {
						select {
						case <-ctx.Done():
							t.Fatalf("round %d: the feed never found the channel after %d refused joins", round, server.refusals.Load())
						case <-time.After(10 * time.Millisecond):
						}
						continue
					}
					if err != nil {
						t.Fatalf("round %d: open feed: %v", round, err)
					}
				}
				for _, room := range rooms {
					for {
						members, err := s.bouncer.Members(ctx, room)
						if err != nil {
							t.Fatal(err)
						}
						if slices.ContainsFunc(members, func(m domain.Member) bool { return m.Nick == "Announcer" }) {
							break
						}
						select {
						case <-ctx.Done():
							t.Fatalf("round %d: room %d members %+v", round, room, members)
						case <-time.After(10 * time.Millisecond):
						}
					}
				}
				if err := feed.Join(ctx, "#announce"); err != nil {
					t.Fatal(err)
				}
				text := fmt.Sprintf("release %d", round)
				server.write(":Announcer!a@example.org PRIVMSG #announce :" + text + "\r\n")
				select {
				case got := <-feed.Messages():
					if got.Text != text {
						t.Fatalf("round %d: announced %q", round, got.Text)
					}
				case <-ctx.Done():
					t.Fatalf("round %d: no announcement", round)
				}
				stored, _, err := s.reader.Since(ctx, 0, 1000)
				if err != nil {
					t.Fatal(err)
				}
				for _, room := range rooms {
					refusalLines := 0
					for _, m := range stored {
						if m.Buffer == room && m.Kind == domain.KindError {
							refusalLines++
						}
					}
					if refusalLines != round {
						t.Fatalf("round %d: %d refusal lines in room %d, want one per reconnect", round, refusalLines, room)
					}
				}
				server.drop()
				select {
				case <-feed.Done():
				case <-ctx.Done():
					t.Fatalf("round %d: the feed outlived the connection", round)
				}
				feed.Close()
			}
			if refusals := server.refusals.Load(); refusals < int32(3*len(test.hostChanges)) {
				t.Fatalf("%d refused joins over three connections, want the full order on every connection", refusals)
			}
		})
	}
}

func TestDirectMoveDeadlineNamesAChannelStillAwaitingItsInvite(t *testing.T) {
	s, _, login := directFixture(t)
	d := reviewedDirect(reviewDirect(t, s, login))
	d.Channels = []DirectChannel{{Name: "#invite"}}
	d.InviteCommands = []string{"Gate enter #invite tester wrong-key"}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := s.bouncer.MoveSoju(ctx, d); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "could not join #invite.") {
		t.Fatalf("want the missing channel named, got %v", err)
	}
}

func TestDirectMoveKickCancelsAnInProgressSave(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	trial := newDirectTrial(domain.NetworkConfig{Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#open"}}}, time.Minute, cancel)
	trial.Status(ircconn.Status{Phase: domain.PhaseReady, Nick: "reader"})
	trial.Line(ircconn.Line{Kind: domain.KindJoin, Self: true, Target: "#open"})
	select {
	case <-trial.done:
	default:
		t.Fatal("the selected join did not finish")
	}
	var callback sync.WaitGroup
	defer callback.Wait()
	trial.mu.Lock()
	defer trial.mu.Unlock()
	callback.Go(func() { trial.Line(ircconn.Line{Kind: domain.KindKick, Target: "#open", Left: true}) })
	select {
	case <-ctx.Done():
		if !errors.Is(context.Cause(ctx), ErrInvalid) {
			t.Fatalf("save failure: %v", context.Cause(ctx))
		}
	case <-time.After(time.Second):
		t.Fatal("the kick waited behind the save")
	}
}

func directAwayFixture(t *testing.T) (chat, *simnet.Server, DirectRequest) {
	t.Helper()
	ctx := t.Context()
	s := startChat(t)
	proxy, login := directProxy(t, s.server)
	old, err := s.bouncer.AddNetwork(ctx, domain.NetworkConfig{
		Name: "Old", Address: login.Address, Nick: "reader", Account: "reader/Example@blabbrr",
		Channels: []domain.ChannelConfig{{Name: "#previous"}}, Secrets: domain.NetworkSecrets{AccountPassword: login.Password},
	})
	if err != nil {
		t.Fatal(err)
	}
	previous := s.bufferNamed(t, "#previous")
	s.waitFor(t, "a member on the previous network", func(e domain.Event) bool {
		changed, ok := e.(domain.MembersChanged)
		return ok && changed.Buffer == previous.ID
	})
	if members, err := s.bouncer.Members(ctx, previous.ID); err != nil || len(members) == 0 {
		t.Fatalf("no members before the switch: %v", err)
	}
	buffers, err := s.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if buffer.Network == old.ID && buffer.Kind == domain.BufferServer {
			s.status = buffer.ID
		}
	}
	d := reviewedDirect(reviewDirect(t, s, login))
	d.Channels, d.Account, d.AccountPassword = []DirectChannel{{Name: "#open"}}, "", ""
	return s, proxy, d
}

func TestDirectMoveCarriesAwayAndClearsPreviousMembers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	s, _, d := directAwayFixture(t)
	previous := s.bufferNamed(t, "#previous")
	busy, resume := make(chan struct{}), make(chan struct{})
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{Registration: func(command string, _ []string) {
		if command == "JOIN" {
			close(busy)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	d.Address, d.Nick = server.Addr(), "reader"
	s.bouncer.options.Timing.AnswerWait = 250 * time.Millisecond
	server.HoldAnswers()
	result := moveWhileBusy(ctx, s.bouncer, d)
	select {
	case <-busy:
	case <-ctx.Done():
		t.Fatal("the direct trial never joined")
	}
	s.command(t, previous.ID, "/away at lunch")
	events := s.bouncer.hub.Subscribe(64)
	defer events.Close()
	close(resume)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	server.ReleaseAnswers()
	invalidated := false
	for len(events.Events()) > 0 {
		if changed, ok := (<-events.Events()).(domain.MembersChanged); ok && changed.Buffer == previous.ID {
			invalidated = true
		}
	}
	if members, err := s.bouncer.Members(ctx, previous.ID); err != nil || len(members) != 0 || !invalidated {
		t.Errorf("members after the switch: %v, invalidated: %t, error: %v", members, invalidated, err)
	}
	if got := s.awayReason(t); got != "at lunch" {
		t.Fatalf("away reason after switching = %q", got)
	}
}

func TestDirectMoveCancellationWhileAwayIsPending(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	s, proxy, d := directAwayFixture(t)
	var away sync.WaitGroup
	defer away.Wait()
	proxy.HoldAnswers()
	defer proxy.ReleaseAnswers()
	away.Go(func() {
		if _, err := s.bouncer.Send(ctx, SendRequest{Buffer: s.status, Text: "/away at lunch", ClientTag: "away"}); err != nil {
			t.Error(err)
		}
	})
	for s.awayReason(t) != "at lunch" {
		if ctx.Err() != nil {
			t.Fatal("the away request never reached soju")
		}
	}
	request, abort := context.WithCancel(ctx)
	defer abort()
	result := moveWhileBusy(request, s.bouncer, d)
	for !slices.Contains(s.server.Members("#open"), d.Nick) {
		select {
		case <-ctx.Done():
			t.Fatal("the direct trial never joined")
		case <-time.After(time.Millisecond):
		}
	}
	abort()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled switch succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled switch waited for the away request")
	}
}

func moveWhileBusy(ctx context.Context, b *Bouncer, d DirectRequest) <-chan error {
	result := make(chan error, 1)
	go func() {
		_, err := b.MoveSoju(ctx, d)
		select {
		case result <- err:
		default:
		}
	}()
	return result
}

func TestDirectMoveReturnsWhenCancelledInTheQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	s, _, login := directFixture(t)
	d := reviewedDirect(reviewDirect(t, s, login))
	busy := make(chan struct{})
	if err := s.bouncer.enqueue(ctx, func(context.Context) {
		close(busy)
		<-ctx.Done()
	}); err != nil {
		t.Fatal(err)
	}
	<-busy
	request, abort := context.WithCancel(ctx)
	defer abort()
	result := moveWhileBusy(request, s.bouncer, d)
	for len(s.bouncer.ops) == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("the switch never queued")
		case <-time.After(time.Millisecond):
		}
	}
	abort()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled while queued: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the cancelled request waited for the worker")
	}
	cancel()
	if snapshot, err := s.bouncer.Snapshot(t.Context()); err != nil || len(snapshot.Networks) != 1 {
		t.Fatalf("cancelled switch took effect: %v", err)
	}
}

func TestDirectMoveReturnsBeforeACommittedReplayDrains(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	_, server, login := directFixture(t)
	committed, resume := make(chan struct{}), make(chan struct{})
	b, _, _ := queuedWithOptions(t, 1, Options{Timing: fastTiming, Websites: func(name, address string) string {
		if name == "Example" {
			close(committed)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
		return address
	}})
	chat := chat{bouncer: b, events: b.hub.Subscribe(64)}
	defer chat.events.Close()
	d := reviewedDirect(reviewDirect(t, chat, login))
	result := moveWhileBusy(ctx, b, d)
	select {
	case <-committed:
	case <-ctx.Done():
		t.Fatal("the switch never committed")
	}
	if err := b.enqueue(ctx, func(context.Context) { <-ctx.Done() }); err != nil {
		t.Fatal(err)
	}
	close(resume)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("the committed switch waited for its held events")
	}
	server.Say("tester2", "#open", "after the switch")
	cancel()
	joined := false
	chat.waitFor(t, "a live line after the held joins", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		if ok && line.Message.Kind == domain.KindJoin && line.Message.Self {
			joined = true
		}
		return ok && line.Message.Text == "after the switch"
	})
	if !joined {
		t.Fatal("live lines overtook the held joins")
	}
}

func TestDirectMoveCancellationWhileAnInviteIsPending(t *testing.T) {
	s, server, login := directFixture(t)
	d := reviewedDirect(reviewDirect(t, s, login))
	d.Channels = append(d.Channels, DirectChannel{Name: "#invite"})
	d.InviteCommands = []string{"Gate enter #invite tester wrong-key"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := moveWhileBusy(ctx, s.bouncer, d)
	timeout := time.NewTimer(waitLimit)
	defer timeout.Stop()
	for !slices.Contains(server.Members("#open"), "tester") {
		select {
		case err := <-result:
			t.Fatalf("ended early: %v", err)
		case <-timeout.C:
			t.Fatal("never started the direct trial")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if _, err := s.bouncer.MoveSoju(t.Context(), d); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "finish switching") {
		t.Fatalf("a second attempt started: %v", err)
	}
	server.Say("a", "#open", "must stay in the trial")
	s.server.Say("b", "#lounge", "still here")
	s.waitFor(t, "normal delivery on the other network", func(ev domain.Event) bool {
		line, ok := ev.(domain.MessageAppended)
		return ok && line.Message.Text == "still here"
	})
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled move succeeded")
		}
	case <-time.After(waitLimit):
		t.Fatal("cancelled move did not stop")
	}
	state, err := s.bouncer.Snapshot(t.Context())
	if err != nil || len(state.Networks) != 1 || len(state.Buffers) != 2 {
		t.Fatalf("failed trial published changes: %v", err)
	}
	d.InviteCommands = []string{"Gate enter #invite retried ok-crystal"}
	d.Nick = "retried"
	if _, err := s.bouncer.MoveSoju(t.Context(), d); err != nil {
		t.Fatalf("retry with an invite: %v", err)
	}
	if !slices.Contains(server.Members("#invite"), d.Nick) {
		t.Fatal("not joined to invite-only channel")
	}
}
