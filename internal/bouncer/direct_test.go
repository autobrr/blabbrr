package bouncer

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func directFixture(t *testing.T) (chat, *simnet.Server, SojuLogin) {
	t.Helper()
	started := startChat(t)
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts:  map[string]string{"upstream": "different"},
		InviteBot: "Gate", InviteKey: "ok-crystal",
		Channels: []simnet.ChannelOptions{{Name: "#open"}, {Name: "#invite", InviteOnly: true}, {Name: "#locked", Key: "new-key"}},
	})
	if err != nil {
		t.Fatal(err)
	}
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
	return started, server, SojuLogin{Address: proxy.Addr(), Username: "reader", Password: "for-soju-only"}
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
		Ignored: []string{"bots"}, Secrets: domain.NetworkSecrets{AccountPassword: login.Password, ServerPassword: "old-pass", InviteCommands: []string{"OldBot do-not-copy"}, OnceCommands: []string{"do-not-send"}, ChannelKeys: map[string]string{"#locked": "old-key"}},
		Channels: []domain.ChannelConfig{{Name: "#OPEN", Muted: true}, {Name: "#closed"}, {Name: "#local"}}}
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
	if !slices.Equal(joins, []string{"#locked", "#open"}) || len(review.Targets[0].Channels) != 6 {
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
	for _, check := range []struct {
		name   string
		change func(*DirectRequest)
	}{
		{"backup", func(d *DirectRequest) { d.BackedUp = false }},
		{"paused", func(d *DirectRequest) { d.Paused = false }},
		{"scope", func(d *DirectRequest) { d.Target = 0 }},
		{"login", func(d *DirectRequest) { d.AccountPassword = "invalid" }},
		{"missing key", func(d *DirectRequest) { d.Channels[1].Key = "" }},
		{"missing key despite invite", func(d *DirectRequest) {
			d.InviteCommands = []string{"Gate enter #open tester ok-crystal"}
			d.Channels[1].Key = ""
		}},
		{"invite to a channel", func(d *DirectRequest) { d.InviteCommands = []string{"#channel enter #invite tester IRCKEY"} }},
		{"partially joined", func(d *DirectRequest) { d.Channels[1].Name = "#invite" }},
	} {
		t.Run(check.name, func(t *testing.T) {
			d := request
			d.Channels = slices.Clone(d.Channels)
			check.change(&d)
			if _, err := s.bouncer.MoveSoju(ctx, d); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "for-soju-only") {
				t.Fatalf("want a refused move, got %v", err)
			}
			if !reflect.DeepEqual(old, savedConfig()) {
				t.Fatal("a failed check changed the saved binding")
			}
			current, err := s.reader.Buffer(ctx, room.ID)
			if err != nil || current.Newest != id || current.ReadUpTo != id {
				t.Fatal("failed attempt wrote to history")
			}
		})
	}
	status, err := s.bouncer.MoveSoju(ctx, request)
	if err != nil || status.ID != saved.ID || status.Name != old.Name || status.Phase != domain.PhaseReady {
		t.Fatalf("move %+v: %v", status, err)
	}
	direct := savedConfig()
	if direct.Address != server.Addr() || direct.Upstream != "" || direct.Disabled || direct.Username != "ident" || direct.Realname != "Test Reader" || direct.Account != "upstream" || !slices.Equal(direct.Ignored, old.Ignored) || direct.Secrets.AccountPassword != "different" || direct.Secrets.ServerPassword != "" || len(direct.Secrets.InviteCommands)+len(direct.Secrets.OnceCommands) != 0 || len(direct.Secrets.ChannelKeys) != 1 || direct.Secrets.ChannelKeys["#locked"] != "new-key" {
		t.Fatal("direct settings missing or old credentials retained")
	}
	if _, err := s.bouncer.MoveSoju(ctx, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("replayed move: %v", err)
	}
	if again, err := s.bouncer.ImportSoju(ctx, login, []string{"Example"}); err != nil || len(again) > 0 {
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
	for _, on := range []bool{false, true} {
		if _, err := s.bouncer.SetConnected(ctx, saved.ID, on); err != nil {
			t.Fatal(err)
		}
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
				statuses, err := b.ImportSoju(ctx, login, []string{"Example"})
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
	s, _, login := directFixture(t)
	ctx := t.Context()
	d := reviewedDirect(reviewDirect(t, s, login))
	missing := d
	missing.Channels = []DirectChannel{{Name: "#open"}, {Name: "#locked"}}
	if _, err := s.bouncer.MoveSoju(ctx, missing); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted missing key: %v", err)
	}
	snap, err := s.bouncer.Snapshot(ctx)
	if err != nil || len(snap.Networks) != 1 || len(snap.Buffers) != 2 {
		t.Fatal("failed trial created a network or a buffer")
	}
	moved, err := s.bouncer.MoveSoju(ctx, d)
	if err != nil || moved.ID == 0 || moved.Name != "Example" {
		t.Fatalf("create %+v %v", moved, err)
	}
	snap, err = s.bouncer.Snapshot(ctx)
	if err != nil || len(snap.Networks) != 2 || len(snap.Buffers) != 5 {
		t.Fatal("missing network or channel")
	}
}

func TestDirectMoveCancellationWhileAnInviteIsPending(t *testing.T) {
	s, server, login := directFixture(t)
	d := reviewedDirect(reviewDirect(t, s, login))
	d.Channels = append(d.Channels, DirectChannel{Name: "#invite"})
	d.InviteCommands = []string{"Gate enter #invite tester wrong-key"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := s.bouncer.MoveSoju(ctx, d)
		select {
		case result <- err:
		case <-t.Context().Done():
		}
	}()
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
