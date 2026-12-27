package bouncer

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const waitLimit = 10 * time.Second

const refusedJoinWait = 500 * time.Millisecond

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

type chat struct {
	bouncer *Bouncer
	server  *simnet.Server
	reader  *history.Reader
	events  *hub.Subscription
	unwatch context.CancelFunc
	stop    func()
	lounge  domain.BufferID
	status  domain.BufferID
}

func startChat(t *testing.T) chat {
	t.Helper()
	return startChatOn(t, simnet.Options{})
}

func startChatOn(t *testing.T, network simnet.Options) chat {
	t.Helper()
	return startChatWith(t, network, Options{})
}

func startChatWith(t *testing.T, network simnet.Options, options Options) chat {
	t.Helper()
	echoWait := options.Timing.EchoWait
	options.Timing, options.RefusedJoinWait = fastTiming, cmp.Or(options.RefusedJoinWait, refusedJoinWait)
	options.Timing.EchoWait = echoWait
	ctx := t.Context()
	network.Channels = append(network.Channels, simnet.ChannelOptions{Name: "#lounge"})
	server, err := simnet.Listen(ctx, "127.0.0.1:0", network)
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	started := chat{bouncer: New(store, hub.New(), zerolog.Nop(), options), server: server, reader: store.Reader()}
	runCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := started.bouncer.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	started.stop = func() {
		t.Helper()
		stop()
		select {
		case <-stopped:
		case <-time.After(waitLimit):
			t.Fatal("blabbrr did not stop")
		}
	}
	t.Cleanup(started.stop)

	watching, unwatch := context.WithCancel(ctx)
	started.unwatch = unwatch
	_, started.events, err = started.bouncer.Watch(watching)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(started.events.Close)
	_, err = started.bouncer.AddNetwork(ctx, domain.NetworkConfig{
		Name: "simnet", Address: server.Addr(), Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#lounge"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the network to be ready", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady
	})
	buffers, err := started.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		switch buffer.Kind {
		case domain.BufferChannel:
			started.lounge = buffer.ID
		case domain.BufferServer:
			started.status = buffer.ID
		case domain.BufferQuery:
		}
	}
	if started.lounge == 0 || started.status == 0 {
		t.Fatalf("the network started without its buffers: %+v", buffers)
	}
	return started
}

func (c chat) waitFor(t *testing.T, what string, match func(domain.Event) bool) domain.Event {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event := <-c.events.Events():
			if match(event) {
				return event
			}
		case <-c.events.Lagged():
			t.Fatalf("the test fell behind while waiting for %s", what)
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (c chat) waitForOwnLine(t *testing.T, tag string, seen func(domain.Message)) domain.Message {
	t.Helper()
	event := c.waitFor(t, "the line tagged "+tag, func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		if ok && seen != nil {
			seen(appended.Message)
		}
		return ok && appended.Message.ClientTag == tag
	})
	return event.(domain.MessageAppended).Message
}

func TestAStopDuringStartupIsACleanStop(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	stoppedAlready, stop := context.WithCancel(t.Context())
	stop()
	if err := New(store, hub.New(), zerolog.Nop(), Options{}).Run(stoppedAlready); err != nil {
		t.Fatalf("a bouncer that was stopped while it started reported %v, want a clean stop", err)
	}
}

func TestMaintenanceKeepsTimeWhileAllRoomsKeepHistoryForever(t *testing.T) {
	b, _, _ := queuedChat(t, operationQueue)
	ctx := t.Context()
	now := time.Now()
	start := now.Add(-72 * time.Hour)
	limited := history.RetentionChange{Rule: &history.Retention{Days: 30}}
	if err := b.store.SetRetention(ctx, limited, 0, start); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SetRetention(ctx, history.RetentionChange{Rule: &history.Retention{}}, 1, start); err != nil {
		t.Fatal(err)
	}
	if err := b.expire(ctx, now); err != nil {
		t.Fatal(err)
	}
	if info, err := b.reader.Storage(ctx, nil); err != nil || !info.Paused {
		t.Fatalf("idle maintenance cleared an actual 72-hour gap: %+v (%v)", info, err)
	}
	for day := range 3 {
		if err := b.expire(ctx, start.Add(time.Duration(day+1)*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	info, err := b.reader.Storage(ctx, nil)
	if err != nil || info.Paused {
		t.Fatalf("continuous maintenance paused cleanup: %+v (%v)", info, err)
	}
	if err := b.store.SetRetention(ctx, limited, 2, now); err != nil {
		t.Fatal(err)
	}
	if jobs, err := b.reader.Due(ctx, now); err != nil || len(jobs) == 0 {
		t.Fatalf("restored limits produced %d jobs (%v)", len(jobs), err)
	}
}

func TestSendingTwiceWithOneTagSaysItOnce(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	heard := make(chan simnet.Heard, 64)
	started.server.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		default:
		}
	})

	request := SendRequest{Buffer: started.lounge, Text: "hello there", ClientTag: "tag-1"}
	results := make([][]domain.Message, 4)
	var together errgroup.Group
	for index := range results {
		together.Go(func() error {
			sent, err := started.bouncer.Send(ctx, request)
			results[index] = sent.Messages
			return err
		})
	}
	if err := together.Wait(); err != nil {
		t.Fatal(err)
	}
	repeated, err := started.bouncer.Send(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	again := repeated.Messages
	for _, messages := range append(results, again) {
		if len(messages) != 1 || messages[0].ID != again[0].ID || messages[0].Text != "hello there" {
			t.Fatalf("a repeated send gave %+v, want the one stored line %d every time", messages, again[0].ID)
		}
	}

	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "the line after", ClientTag: "tag-2"}); err != nil {
		t.Fatal(err)
	}
	said := 0
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for last := false; !last; {
		select {
		case line := <-heard:
			if line.Text == "hello there" {
				said++
			}
			last = line.Text == "the line after"
		case <-deadline.C:
			t.Fatal("the network never heard the line after")
		}
	}
	if said != 1 {
		t.Fatalf("the channel heard the line %d times, want once", said)
	}
	stored, err := started.reader.ByClientTag(ctx, "tag-1")
	if err != nil || len(stored) != 1 {
		t.Fatalf("the store holds %d lines for the tag (%v), want one", len(stored), err)
	}
}

func TestEventsComeInTheOrderOfTheStore(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.server.Join("zeph", "#lounge")
	for index := range 40 {
		started.server.Say("zeph", "#lounge", "their line "+strconv.Itoa(index))
		if index%4 == 0 {
			if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "my line " + strconv.Itoa(index), ClientTag: "mine-" + strconv.Itoa(index)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var announced []domain.MessageID
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "the last line", ClientTag: "last"}); err != nil {
		t.Fatal(err)
	}
	last := started.waitForOwnLine(t, "last", func(message domain.Message) { announced = append(announced, message.ID) })

	stored, complete, err := started.reader.Since(ctx, announced[0]-1, 10_000)
	if err != nil || !complete {
		t.Fatalf("reading the store back failed: complete=%v err=%v", complete, err)
	}
	var want []domain.MessageID
	for _, message := range stored {
		if message.ID <= last.ID {
			want = append(want, message.ID)
		}
	}
	if len(announced) < 12 {
		t.Fatalf("only %d lines were announced, so the order proves little", len(announced))
	}
	if len(announced) != len(want) {
		t.Fatalf("%d lines were announced, the store holds %d up to the last one", len(announced), len(want))
	}
	for index := range want {
		if announced[index] != want[index] {
			t.Fatalf("event %d announced line %d, the store has line %d there", index, announced[index], want[index])
		}
	}
}

func TestSendRefusesWhatItCannotDeliver(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	cases := []struct {
		name    string
		request SendRequest
		want    error
	}{
		{"no text", SendRequest{Buffer: started.lounge, Text: "   ", ClientTag: "a"}, ErrInvalid},
		{"no tag", SendRequest{Buffer: started.lounge, Text: "hello"}, ErrInvalid},
		{"a tag that could match other tags", SendRequest{Buffer: started.lounge, Text: "hello", ClientTag: "a#2"}, ErrInvalid},
		{"a command without a name", SendRequest{Buffer: started.lounge, Text: "/ irc.example", ClientTag: "b"}, ErrInvalid},
		{"the status buffer", SendRequest{Buffer: started.status, Text: "hello", ClientTag: "c"}, ErrNotSendable},
		{"a channel that does not exist", SendRequest{Buffer: 9999, Text: "hello", ClientTag: "d"}, history.ErrNotFound},
		{"a reply to a line that does not exist", SendRequest{Buffer: started.lounge, Text: "hello", ClientTag: "e", ReplyTo: 9999}, history.ErrNotFound},
	}
	for _, check := range cases {
		sent, err := started.bouncer.Send(ctx, check.request)
		if !errors.Is(err, check.want) || len(sent.Messages) != 0 {
			t.Errorf("%s: got %d lines and error %v, want no line and %v", check.name, len(sent.Messages), err, check.want)
		}
	}
	head, err := started.reader.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if own, err := started.reader.Page(ctx, started.lounge, history.Latest(), 50); err != nil || containsOwn(own.Messages) {
		t.Fatalf("a refused send still stored a line (head %d, %v)", head, err)
	}
}

func containsOwn(messages []domain.Message) bool {
	for _, message := range messages {
		if message.Self && message.Kind == domain.KindMessage {
			return true
		}
	}
	return false
}

func TestMarkingReadAnnouncesTheNewMarker(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	sent, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "hello", ClientTag: "tag-1"})
	if err != nil {
		t.Fatal(err)
	}
	newest := sent.Messages[0].ID
	state, err := started.bouncer.SetRead(ctx, started.lounge, domain.ReadChange{UpTo: newest})
	if err != nil || state.ReadUpTo != newest {
		t.Fatalf("marker is %d (%v), want %d", state.ReadUpTo, err, newest)
	}
	event := started.waitFor(t, "the read marker event", func(event domain.Event) bool {
		_, ok := event.(domain.ReadChanged)
		return ok
	})
	if got := event.(domain.ReadChanged).State; !reflect.DeepEqual(got, state) {
		t.Fatalf("announced %+v, want the stored %+v", got, state)
	}
}

func (c chat) bufferNamed(t *testing.T, name string) domain.Buffer {
	t.Helper()
	buffers, err := c.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if domain.Fold(buffer.Name) == domain.Fold(name) {
			return buffer
		}
	}
	t.Fatalf("no buffer named %s among %+v", name, buffers)
	return domain.Buffer{}
}

func (c chat) savedChannels(t *testing.T) []string {
	t.Helper()
	networks, err := c.bouncer.store.Networks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, channel := range networks[0].Config.Channels {
		names = append(names, channel.Name)
	}
	return names
}

func ownLine(kind domain.MessageKind, buffer domain.BufferID) func(domain.Event) bool {
	return func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Buffer == buffer && appended.Message.Self && appended.Message.Kind == kind
	}
}

func TestLeaveChannelWithHistoryButNoMembership(t *testing.T) {
	ctx := t.Context()
	c := startChat(t)
	c.waitFor(t, "own JOIN", ownLine(domain.KindJoin, c.lounge))
	help, _, err := c.bouncer.store.EnsureBuffer(ctx, c.bufferNamed(t, "#lounge").Network, "#help", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := c.bouncer.store.Append(ctx, history.Draft{Buffer: help.ID, Kind: domain.KindMessage, Nick: "ivy", Text: "old message", Time: 1})
	if err != nil {
		t.Fatal(err)
	}

	c.command(t, help.ID, "/part")
	if closed := c.bufferNamed(t, "#help"); !closed.Closed || closed.Newest != saved[0].ID {
		t.Errorf("#help after Leave: closed=%v, newest=%d, want closed with message %d", closed.Closed, closed.Newest, saved[0].ID)
	}
	if reopened := c.command(t, c.status, "/join #HELP"); reopened.Opened != help.ID {
		t.Fatalf("reopened %d, want the original conversation %d", reopened.Opened, help.ID)
	}
	var closedEvent bool
	c.waitFor(t, "rejoining #help", func(event domain.Event) bool {
		switch e := event.(type) {
		case domain.BufferChanged:
			if e.Buffer.ID == help.ID && e.Buffer.Closed {
				closedEvent = true
			}
		case domain.MessageAppended:
			if e.Message.Buffer == c.status && e.Message.Kind == domain.KindError {
				t.Errorf("unexpected server error: %s", e.Message.Text)
			}
		}
		return ownLine(domain.KindJoin, help.ID)(event)
	})
	if !closedEvent || c.bufferNamed(t, "#help").Closed {
		t.Fatal("expected a close event followed by an open channel")
	}
}

func TestTheServerBufferJoinsAndLeavesChannelsThatStayThatWay(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	joined, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/join help", ClientTag: "join-1"})
	if err != nil {
		t.Fatal(err)
	}
	help := started.bufferNamed(t, "#help")
	if joined.Opened != help.ID {
		t.Fatalf("/join opened buffer %d, want #help (%d) so the app can switch to it", joined.Opened, help.ID)
	}
	started.waitFor(t, "own join of #help", ownLine(domain.KindJoin, help.ID))
	if saved := started.savedChannels(t); !slices.Contains(saved, "#help") {
		t.Fatalf("saved channels are %v after /join, want #help kept for the next connect", saved)
	}

	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: help.ID, Text: "/part bye now", ClientTag: "part-1"}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "own part of #help", ownLine(domain.KindPart, help.ID))
	if closed := started.bufferNamed(t, "#help"); !closed.Closed {
		t.Fatalf("#help is %+v after /part, want it closed with its history kept", closed)
	}
	if saved := started.savedChannels(t); slices.Contains(saved, "#help") {
		t.Fatalf("saved channels are %v after /part, want #help gone so it is not joined again", saved)
	}

	rejoined, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/join #help", ClientTag: "join-2"})
	if err != nil {
		t.Fatal(err)
	}
	if reopened := started.bufferNamed(t, "#help"); reopened.Closed || reopened.ID != help.ID || rejoined.Opened != help.ID {
		t.Fatalf("#help is %+v after joining again (opened %d), want the same buffer open", reopened, rejoined.Opened)
	}
}

func TestAMessageToNickServKeepsThePasswordOutOfTheHistory(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	sent, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/msg NickServ IDENTIFY reader hunter2", ClientTag: "ns-1"})
	if err != nil {
		t.Fatal(err)
	}
	stored := sent.Messages
	if len(stored) != 1 || stored[0].Text != "IDENTIFY ••••••" || stored[0].Buffer != started.bufferNamed(t, "NickServ").ID || sent.Opened != 0 {
		t.Fatalf("stored %+v (opened %d), want one hidden line in the NickServ chat and the server buffer kept open", stored, sent.Opened)
	}
	styled, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/msg NickServ IDENTIFY \x02reader\x02 hunter2", ClientTag: "ns-2"})
	if err != nil || len(styled.Messages) != 1 || styled.Messages[0].Text != "IDENTIFY ••••••" || len(styled.Messages[0].Style) != 0 {
		t.Fatalf("stored %+v (%v), want the hidden line without the formatting of the text it replaced", styled.Messages, err)
	}
	started.server.Hold("zeph")
	queried, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/query zeph hi", ClientTag: "q-1"})
	if err != nil || queried.Opened != started.bufferNamed(t, "zeph").ID {
		t.Fatalf("/query opened %d (%v), want the chat with zeph", queried.Opened, err)
	}
	result, err := started.reader.Search(ctx, history.SearchRequest{Text: "hunter2", Limit: 5})
	if err != nil || len(result.Hits) != 0 {
		t.Fatalf("search for the password found %d lines (%v), want none", len(result.Hits), err)
	}
}

func TestARawLineGoesToTheServerAsTyped(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/quote JOIN #raw", ClientTag: "raw-1"}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "own join of #raw", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Self && appended.Message.Kind == domain.KindJoin
	})
}

func TestADisconnectedNetworkStaysQuietUntilItIsConnectedAgain(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	networks, err := started.bouncer.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := networks[0].ID
	status, err := started.bouncer.SetConnected(ctx, id, false)
	if err != nil || status.Phase != domain.PhaseStopped {
		t.Fatalf("disconnecting gave %+v (%v), want it stopped", status, err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "anyone?", ClientTag: "off-1"}); !errors.Is(err, ErrOffline) {
		t.Fatalf("sending while disconnected gave %v, want offline", err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/version", ClientTag: "off-2"}); !errors.Is(err, ErrOffline) {
		t.Fatalf("running a command while disconnected gave %v, want offline", err)
	}
	quiet := time.After(300 * time.Millisecond)
	for waiting := true; waiting; {
		select {
		case event := <-started.events.Events():
			if changed, ok := event.(domain.NetworkChanged); ok && changed.Status.Phase != domain.PhaseStopped {
				t.Fatalf("the old connection still reported %+v after the disconnect", changed.Status)
			}
		case <-quiet:
			waiting = false
		}
	}
	if saved, err := started.bouncer.store.Networks(ctx); err != nil || !saved[0].Config.Disabled {
		t.Fatalf("the store holds %+v (%v), want the network saved as disconnected", saved, err)
	}
	if _, err := started.bouncer.SetConnected(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "ready again", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady
	})
}

func TestEditingANetworkReconnectsWithTheNewSettings(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	settings, err := started.bouncer.NetworkSettings(ctx, started.bufferNamed(t, "#lounge").Network)
	if err != nil {
		t.Fatal(err)
	}
	empty := ""
	if _, err := started.bouncer.EditNetwork(ctx, settings.ID, NetworkEdit{Address: settings.Address, Nick: "renamed", AccountPassword: &empty}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "ready under the new nick", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady && changed.Status.Nick == "renamed"
	})
	if _, err := started.bouncer.EditNetwork(ctx, settings.ID, NetworkEdit{Address: settings.Address, Nick: "renamed", Website: "https://Example.org/rules"}); err != nil {
		t.Fatal(err)
	}
	quiet := time.After(300 * time.Millisecond)
	for waiting := true; waiting; {
		select {
		case event := <-started.events.Events():
			if changed, ok := event.(domain.NetworkChanged); ok && changed.Status.Phase != domain.PhaseReady {
				t.Fatalf("a new website alone reconnected the network: %+v", changed.Status)
			}
		case <-quiet:
			waiting = false
		}
	}
	if edited, err := started.bouncer.NetworkSettings(ctx, settings.ID); err != nil || edited.Website != "example.org" {
		t.Fatalf("the settings read %+v (%v), want the website kept as example.org", edited, err)
	}
	for _, bad := range []NetworkEdit{{Address: settings.Address}, {Nick: "x"}, {Address: settings.Address, Nick: "two words"}, {Address: settings.Address, Nick: "ok", Invites: []InviteEdit{{Text: new("nobotname")}}}, {Address: settings.Address, Nick: "ok", Website: "192.168.1.2"}} {
		if _, err := started.bouncer.EditNetwork(ctx, settings.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("the edit %+v gave %v, want a refusal", bad, err)
		}
	}
	_, err = started.bouncer.EditNetwork(ctx, settings.ID, NetworkEdit{Address: settings.Address, Nick: "ok", Website: "192.168.1.2"})
	if want := "the website needs a public address, such as example.org"; err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("a private website gave %v, want %q", err, want)
	}
}

func TestRenamingANetworkKeepsItConnectedAndRefusesATakenName(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	settings, err := started.bouncer.NetworkSettings(ctx, started.bufferNamed(t, "#lounge").Network)
	if err != nil {
		t.Fatal(err)
	}
	other, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "Second", Address: "127.0.0.1:1", Nick: "reader", Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	edit := NetworkEdit{Name: "  Friends  ", Address: settings.Address, Nick: settings.Nick}
	status, err := started.bouncer.EditNetwork(ctx, settings.ID, edit)
	if err != nil || status.Name != "Friends" {
		t.Fatalf("the rename answered %+v (%v), want the network called Friends", status, err)
	}
	started.waitFor(t, "the new name", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		if ok && changed.Status.ID == settings.ID && changed.Status.Phase != domain.PhaseReady {
			t.Errorf("a new name alone reconnected the network: %+v", changed.Status)
		}
		return ok && changed.Status.ID == settings.ID && changed.Status.Name == "Friends"
	})
	for _, blank := range []string{"", "   "} {
		edit.Name = blank
		if status, err := started.bouncer.EditNetwork(ctx, settings.ID, edit); err != nil || status.Name != "Friends" {
			t.Errorf("an edit named %q answered %+v (%v), want the name kept", blank, status, err)
		}
	}
	edit.Name = "friends"
	if status, err := started.bouncer.EditNetwork(ctx, settings.ID, edit); err != nil || status.Name != "friends" {
		t.Errorf("a change of capitals answered %+v (%v), want it saved", status, err)
	}
	for _, name := range []string{"second", "two\nlines", "two\u2028lines", "two\u2029paragraphs", strings.Repeat("n", 65)} {
		edit.Name = name
		if _, err := started.bouncer.EditNetwork(ctx, settings.ID, edit); !errors.Is(err, ErrInvalid) {
			t.Errorf("the name %q gave %v, want a refusal", name, err)
		}
	}
	if saved, err := started.bouncer.NetworkSettings(ctx, settings.ID); err != nil || saved.Name != "friends" {
		t.Errorf("the settings read %q (%v), want the last accepted name", saved.Name, err)
	}
	long := strings.Repeat("a", 40) + "." + strings.Repeat("b", 40) + ".test"
	lengthy, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: long, Address: long + ":6697", Nick: "reader", Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if status, err := started.bouncer.EditNetwork(ctx, lengthy.ID, NetworkEdit{Name: long, Address: long + ":6697", Nick: "other"}); err != nil || status.Name != long {
		t.Errorf("an edit that keeps a long server name answered %+v (%v), want the nick saved under the same name", status, err)
	}
	if kept, err := started.bouncer.NetworkSettings(ctx, other.ID); err != nil || kept.Name != "Second" {
		t.Errorf("the other network reads %q (%v), want it untouched", kept.Name, err)
	}
}

func TestRemovingANetworkTakesItAndItsChannelsAway(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	id := started.bufferNamed(t, "#lounge").Network
	if err := started.bouncer.RemoveNetwork(ctx, id); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the removal", func(event domain.Event) bool {
		removed, ok := event.(domain.NetworkRemoved)
		return ok && removed.ID == id
	})
	snapshot, err := started.bouncer.Snapshot(ctx)
	if err != nil || len(snapshot.Networks) != 0 || len(snapshot.Buffers) != 0 {
		t.Fatalf("after the removal the snapshot is %+v (%v), want nothing left", snapshot, err)
	}
	if err := started.bouncer.RemoveNetwork(ctx, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("removing it twice gave %v, want a refusal", err)
	}
}

func TestAOneTimeCommandIsForgottenOnceItWentOut(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{Accounts: map[string]string{"linker": "hunter2"}, InviteBot: "CableGuy", InviteKey: "k3y"})
	if err != nil {
		t.Fatal(err)
	}
	linked := domain.NetworkConfig{
		Name: "linked", Address: server.Addr(), Nick: "linker", Account: "linker",
		Secrets: domain.NetworkSecrets{AccountPassword: "hunter2", InviteSecrets: map[string]string{"irc_key": "k3y"}},
	}
	large := strings.Repeat("ø", 245)
	linked.Secrets.InviteSecrets["other"] = large
	overlong := linked.AddInvite("CableGuy link ${secret:other}", true)
	sent := linked.AddInvite("CableGuy IDENTIFY linker ${secret:irc_key}", true)
	malformed := linked.AddPrivateInvite("MissingMessage", true)
	added, err := started.bouncer.AddNetwork(ctx, linked)
	if err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "CableGuy's answer to the link", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Nick == "CableGuy"
	})
	deadline := time.Now().Add(waitLimit)
	for {
		networks, err := started.bouncer.store.Networks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		index := slices.IndexFunc(networks, func(network domain.Network) bool { return network.ID == added.ID })
		if index >= 0 && !slices.Contains(networks[index].Config.Invites, sent) {
			got := networks[index].Config
			if !slices.Equal(got.Invites, []domain.InviteCommand{overlong, malformed}) || got.Secrets.InviteSecrets["other"] != large || got.Secrets.Commands[malformed.ID] != "MissingMessage" {
				t.Fatal("sending the valid one-time command removed a rejected command or its saved value")
			}
			if len(got.Secrets.InviteSecrets) != 1 || got.Secrets.AccountPassword != "hunter2" {
				t.Fatal("wanted only the unused key of the sent command removed")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("network %d kept the one-time command that went out", added.ID)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestYourWordsPingAndThePreviewShowsWhatTheyWouldHaveCaught(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	say := func(text string) domain.Message {
		started.server.Say("friend", "#lounge", text)
		event := started.waitFor(t, "the line "+text, func(event domain.Event) bool {
			appended, ok := event.(domain.MessageAppended)
			return ok && appended.Message.Text == text
		})
		return event.(domain.MessageAppended).Message
	}
	long := strings.Repeat("é", 50) + " qui " + strings.Repeat("ø", 100)
	if say("qui is up again").Highlight {
		t.Fatal("a word you have not asked for does not ping")
	}
	say("nothing to see here")
	say(long)

	preview, err := started.bouncer.PreviewMentions(ctx, []string{"QUI"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Count != 2 || len(preview.Hits) != 2 || preview.Scanned < 3 {
		t.Fatalf("the preview should find both lines with qui among those scanned, got %+v", preview)
	}
	newest, older := preview.Hits[0], preview.Hits[1]
	for index := range previewShown {
		say("qui number " + strconv.Itoa(index))
	}
	if crowded, err := started.bouncer.PreviewMentions(ctx, []string{"qui"}); err != nil || crowded.Count != previewShown+2 || len(crowded.Hits) != previewShown {
		t.Errorf("the preview counts every line it would catch but shows only the newest few, got %d of %d (%v)", len(crowded.Hits), crowded.Count, err)
	}
	if older.Before != "" || older.Match != "qui" || older.After != " is up again" {
		t.Errorf("a short line is shown whole around the match, got %+v", older)
	}
	if !strings.HasPrefix(newest.Before, "…") || utf8.RuneCountInString(newest.Before) != previewBefore+1 ||
		!strings.HasSuffix(newest.After, "…") || utf8.RuneCountInString(newest.After) != previewAfter+1 || newest.Match != "qui" {
		t.Errorf("a long line is cut to the text around the match, got %q [%q] %q", newest.Before, newest.Match, newest.After)
	}

	words, err := started.bouncer.SetMentionWords(ctx, []string{" QUI ", "qui", "release  day"})
	if want := []string{"QUI", "release day"}; err != nil || !slices.Equal(words, want) {
		t.Fatalf("saving cleans the words: want %q, got %q (%v)", want, words, err)
	}
	if !say("is qui up?").Highlight {
		t.Error("a saved word pings")
	}
	if say("quiet please").Highlight {
		t.Error("a word pings only when it stands alone")
	}
	if !say("reader: hello").Highlight {
		t.Error("your nick still pings")
	}
	again, err := started.bouncer.PreviewMentions(ctx, words)
	if err != nil || again.Count != previewShown+2 {
		t.Errorf("lines that already pinged you are left out of the preview, got %+v (%v)", again, err)
	}

	if _, err := started.bouncer.SetMentionWords(ctx, []string{"x"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a word too short to use is refused as invalid, got %v", err)
	}
	if got, err := started.bouncer.MentionWords(ctx); err != nil || !slices.Equal(got, words) {
		t.Errorf("a refused change keeps the old words, got %q", got)
	}
	if got, err := restart(t, started).MentionWords(ctx); err != nil || !slices.Equal(got, words) {
		t.Errorf("the words outlive a restart, got %q (%v)", got, err)
	}
}

func TestTheNetworksComeInTheOrderTheyWereAdded(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	for index := range 7 {
		_, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "extra" + strconv.Itoa(index), Address: "127.0.0.1:1", Nick: "reader"})
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 20 {
		snapshot, err := started.bouncer.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(snapshot.Networks))
		for _, status := range snapshot.Networks {
			names = append(names, status.Name)
		}
		want := []string{"simnet", "extra0", "extra1", "extra2", "extra3", "extra4", "extra5", "extra6"}
		if !slices.Equal(names, want) {
			t.Fatalf("the snapshot lists the networks as %v, want %v", names, want)
		}
	}
}

func TestNetworksTakeTheOrderTheyAreGiven(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	ids := map[string]domain.NetworkID{}
	for _, name := range []string{"first", "second", "third"} {
		added, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: name, Address: "127.0.0.1:1", Nick: "reader"})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = added.ID
	}
	snapshot, err := started.bouncer.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids["simnet"] = snapshot.Networks[0].ID
	names := func() []string {
		t.Helper()
		snapshot, err := started.bouncer.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		listed := make([]string, 0, len(snapshot.Networks))
		for _, status := range snapshot.Networks {
			listed = append(listed, status.Name)
		}
		return listed
	}
	order, err := started.bouncer.OrderNetworks(ctx, []domain.NetworkID{ids["third"], 999, ids["simnet"], ids["third"]})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.NetworkID{ids["third"], ids["simnet"], ids["first"], ids["second"]}
	if !slices.Equal(order, want) {
		t.Fatalf("the order came back as %v, want the named ones first, unknown and repeated ones skipped, and the rest after in their old order %v", order, want)
	}
	started.waitFor(t, "the new order", func(event domain.Event) bool {
		ordered, ok := event.(domain.NetworksOrdered)
		return ok && slices.Equal(ordered.Networks, want)
	})
	if got := names(); !slices.Equal(got, []string{"third", "simnet", "first", "second"}) {
		t.Fatalf("the snapshot lists %v after the reorder", got)
	}
	if _, err := started.bouncer.OrderNetworks(ctx, want); err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.OrderNetworks(ctx, nil); err != nil {
		t.Fatal(err)
	}
	moved := []domain.NetworkID{ids["first"], ids["third"], ids["simnet"], ids["second"]}
	if _, err := started.bouncer.OrderNetworks(ctx, moved); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the next order", func(event domain.Event) bool {
		ordered, ok := event.(domain.NetworksOrdered)
		if ok && !slices.Equal(ordered.Networks, moved) {
			t.Fatalf("an order that changed nothing was still announced as %v", ordered.Networks)
		}
		return ok
	})
	if _, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "fourth", Address: "127.0.0.1:1", Nick: "reader"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"first", "third", "simnet", "second", "fourth"}) {
		t.Fatalf("after adding one the snapshot lists %v, want the new one last", got)
	}
}

func TestAWelcomeMessageInAnOldEncodingStillReachesEveryDevice(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		Motd:     []string{"//\xa0\xa0irc.p2p", "caf\xe9"},
		Channels: []simnet.ChannelOptions{{Name: "#rules", Topic: "\x93Be kind\x94", TopicBy: "ops"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	added, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "tracker", Address: server.Addr(), Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#rules"}}})
	if err != nil {
		t.Fatal(err)
	}
	var sawMotd, sawTopic bool
	started.waitFor(t, "the welcome message and the topic, both in proper characters", func(event domain.Event) bool {
		if changed, ok := event.(domain.BufferChanged); ok && changed.Buffer.Network == added.ID {
			sawMotd = sawMotd || changed.Buffer.Kind == domain.BufferServer && changed.Buffer.Topic.Text == "//\u00a0\u00a0irc.p2p\ncafé"
			sawTopic = sawTopic || changed.Buffer.Kind == domain.BufferChannel && changed.Buffer.Topic.Text == "“Be kind”"
		}
		return sawMotd && sawTopic
	})
	snapshot, err := started.bouncer.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(snapshot); err != nil {
		t.Fatalf("the start-up data cannot be sent to a device: %v", err)
	}
}

func TestTheMessageOfTheDayAndChannelTopicsReachTheirBuffers(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		Motd:      []string{"Welcome to the tracker", "Read the rules"},
		MotdOnAsk: true,
		Channels:  []simnet.ChannelOptions{{Name: "#rules", Topic: "Be kind", TopicBy: "ops"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	added, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "tracker", Address: server.Addr(), Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#rules"}}})
	if err != nil {
		t.Fatal(err)
	}
	topicOf := func(kind domain.BufferKind, text string) func(domain.Event) bool {
		return func(event domain.Event) bool {
			changed, ok := event.(domain.BufferChanged)
			return ok && changed.Buffer.Network == added.ID && changed.Buffer.Kind == kind && changed.Buffer.Topic.Text == text
		}
	}
	motd, topic := topicOf(domain.BufferServer, "Welcome to the tracker\nRead the rules"), topicOf(domain.BufferChannel, "Be kind")
	var sawMotd, sawTopic bool
	started.waitFor(t, "the message of the day on the server buffer and the channel topic", func(event domain.Event) bool {
		sawMotd = sawMotd || motd(event)
		sawTopic = sawTopic || topic(event)
		return sawMotd && sawTopic
	})
	server.SetTopic("ops", "#rules", "Be very kind")
	started.waitFor(t, "the new topic", topicOf(domain.BufferChannel, "Be very kind"))
	snapshot, err := started.bouncer.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range snapshot.Buffers {
		if buffer.Network == added.ID && buffer.Kind == domain.BufferChannel && (buffer.Topic.Text != "Be very kind" || buffer.Topic.By != "ops") {
			t.Fatalf("the snapshot shows #rules with %+v, want the new topic set by ops", buffer.Topic)
		}
	}
}
