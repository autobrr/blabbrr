package bouncer

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func queuedChat(t testing.TB, capacity int) (*Bouncer, networkSink, context.CancelFunc) {
	t.Helper()
	return queuedWithOptions(t, capacity, Options{})
}

func queuedWithOptions(t testing.TB, capacity int, options Options) (*Bouncer, networkSink, context.CancelFunc) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "incoming.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	b := New(store, hub.New(), zerolog.Nop(), options)
	b.ops = make(chan operation, capacity)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := b.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(waitLimit):
			t.Error("bouncer did not stop")
		}
	})
	network, err := b.AddNetwork(ctx, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:1", Nick: "reader", Disabled: true, Channels: []domain.ChannelConfig{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	return b, networkSink{ctx: ctx, bouncer: b, id: network.ID}, stop
}

func savedHead(t testing.TB, b *Bouncer) domain.MessageID {
	t.Helper()
	head, err := b.reader.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return head
}

func BenchmarkIncoming(b *testing.B) {
	for _, size := range []int{1, 256} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			chat, sink, _ := queuedChat(b, operationQueue)
			line := ircconn.Line{Target: "#lounge", Nick: "ivy", Kind: domain.KindMessage, Text: "Anyone else seeing slow announces today?", Time: time.Now()}
			expected := savedHead(b, chat)
			for b.Loop() {
				for range size {
					sink.Line(line)
				}
				expected += domain.MessageID(size)
				head, err := perform(b.Context(), chat, chat.reader.Head)
				if err != nil || head != expected {
					b.Fatalf("stored %d of %d lines, err %v", head, expected, err)
				}
			}
		})
	}
}

func TestQueuedLinesKeepHistoryAndEventsInOrder(t *testing.T) {
	b, sink, _ := queuedChat(t, operationQueue)
	before := savedHead(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	events := b.hub.Subscribe(256)
	defer events.Close()
	start := make(chan struct{})
	if err := b.enqueue(ctx, func(context.Context) {
		select {
		case <-start:
		case <-ctx.Done():
		}
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range burstLimit + 1 {
		sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: strconv.Itoa(i), Time: now})
	}
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: "first", MsgID: "original", Time: now})
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "oak", Text: "second", ReplyTo: "original", Time: now})
	sink.Members("#lounge", domain.NickChange{})
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: "third", Time: now})
	sink.Line(ircconn.Line{Target: "visitor", Kind: domain.KindMessage, Nick: "visitor", Text: "new query", Time: now})
	for _, text := range []string{"[ivy] one", "[oak] two", "[ivy] three", "[elm] four", "[oak] five"} {
		sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "Bridge", Text: text, Time: now})
	}
	close(start)
	next := func() domain.Event {
		t.Helper()
		select {
		case event := <-events.Events():
			return event
		case <-ctx.Done():
			t.Fatal("missing queued event")
			return nil
		}
	}
	expect := func(text string) domain.Message {
		t.Helper()
		event := next()
		got, ok := event.(domain.MessageAppended)
		if !ok || got.Message.Text != text {
			t.Fatalf("want %q, got %+v", text, event)
		}
		return got.Message
	}
	for i := range burstLimit + 1 {
		if got := expect(strconv.Itoa(i)); got.ID != before+domain.MessageID(i+1) {
			t.Fatalf("line %d has ID %d", i, got.ID)
		}
	}
	first := expect("first")
	second := expect("second")
	if second.Reply == nil || second.Reply.To != first.ID {
		t.Fatalf("missing in-batch reply: %+v", second)
	}
	if members, ok := next().(domain.MembersChanged); !ok || members.Buffer != first.Buffer {
		t.Fatal("membership overtook a line")
	}
	expect("third")
	if created, ok := next().(domain.BufferChanged); !ok || created.Buffer.Name != "visitor" {
		t.Fatal("expected the new private chat before its first line")
	}
	expect("new query")
	for _, text := range []string{"[ivy] one", "[oak] two", "[ivy] three", "[elm] four"} {
		expect(text)
	}
	if revised, ok := next().(domain.MessagesRevised); !ok || len(revised.Messages) != 4 {
		t.Fatalf("relay detection missed earlier lines: %+v", revised)
	}
	if last := expect("five"); last.Nick != "oak" || last.Via != "Bridge" {
		t.Fatalf("unexpected relayed message: %+v", last)
	}
}

func TestFailedLineDoesNotLoseOrRepublishItsNeighbours(t *testing.T) {
	b, sink, _ := queuedChat(t, operationQueue)
	before := savedHead(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	events := b.hub.Subscribe(10)
	defer events.Close()
	_, err := perform(ctx, b, func(context.Context) (struct{}, error) {
		for _, text := range []string{"one", "invalid", "two"} {
			line := ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: text, Time: time.Now()}
			if text == "invalid" {
				line.Style = []domain.Span{{Text: "\xff"}}
			}
			sink.Line(line)
		}
		return struct{}{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	head, err := perform(ctx, b, b.reader.Head)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for len(events.Events()) > 0 {
		got = append(got, (<-events.Events()).(domain.MessageAppended).Message.Text)
	}
	if head != before+2 || !slices.Equal(got, []string{"one", "two"}) {
		t.Fatalf("after rollback at %d, published %v", head, got)
	}
}

func TestShutdownFinishesTheLineTakenFromTheQueue(t *testing.T) {
	b, sink, stop := queuedChat(t, 0)
	before := savedHead(t, b)
	b.mu.Lock()
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: "last", Time: time.Now()})
	stop()
	b.mu.Unlock()
	select {
	case <-b.stopped:
	case <-time.After(waitLimit):
		t.Fatal("bouncer did not stop")
	}
	head, err := b.reader.Head(t.Context())
	if err != nil || head != before+1 {
		t.Fatalf("after shutdown, got head %d, err %v", head, err)
	}
}

func TestReplacedConnectionCannotChangeTheNewSession(t *testing.T) {
	b, old, _ := queuedChat(t, operationQueue)
	before := savedHead(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	post := func(s networkSink, text string) {
		s.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: text, Time: time.Now()})
	}
	post(old, "before")
	current, err := perform(ctx, b, func(runCtx context.Context) (networkSink, error) {
		running, err := b.running(old.id)
		if err != nil {
			return networkSink{}, err
		}
		b.disconnect(running)
		config := b.configOf(running)
		config.AddInvite("helper new connection", true)
		if err := b.save(runCtx, running, config); err != nil {
			return networkSink{}, err
		}
		next := old
		next.generation = running.generation
		return next, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	events := b.hub.Subscribe(10)
	defer events.Close()
	post(old, "late")
	old.Topic("#lounge", domain.Topic{Text: "stale topic"})
	old.Members("#lounge", domain.NickChange{})
	if old.beginOnce() {
		t.Error("the previous connection can still start a one-time command")
	}
	old.onceSent([]string{"c1"})
	old.Status(ircconn.Status{Phase: domain.PhaseStopped, Nick: "old"})
	post(current, "after")
	head, err := perform(ctx, b, b.reader.Head)
	if err != nil {
		t.Fatal(err)
	}
	got, complete, err := b.reader.Since(ctx, 0, 10)
	if err != nil || !complete || head != before+2 || len(got) != 2 || got[0].Text != "before" || got[1].Text != "after" {
		t.Fatalf("reconnected history at %d: %+v (complete %v, %v)", head, got, complete, err)
	}
	networks, err := b.store.Networks(ctx)
	if err != nil || len(networks) != 1 || len(networks[0].Config.Invites) != 1 {
		t.Fatalf("the old connection cleared a new one-time command (%v)", err)
	}
	if n := len(events.Events()); n != 1 {
		t.Fatalf("received %d events, want just the new message", n)
	}
	appended, ok := (<-events.Events()).(domain.MessageAppended)
	if !ok || appended.Message.Text != "after" {
		t.Fatalf("wrong event %+v", appended)
	}
}

func TestNetsplitDoesNotDisconnectABusyClient(t *testing.T) {
	const members = 747
	chat, sink, _ := queuedChat(t, operationQueue)
	_, client, err := chat.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, kind := range []domain.MessageKind{domain.KindQuit, domain.KindJoin} {
		for i := range members {
			nick := "member" + strconv.Itoa(i)
			sink.Line(ircconn.Line{Target: "#lounge", Nick: nick, Kind: kind, Time: time.Now()})
			sink.Members("#lounge", domain.NickChange{})
		}
	}
	if _, err := perform(t.Context(), chat, chat.reader.Head); err != nil {
		t.Fatal(err)
	}
	select {
	case <-client.Lagged():
		t.Fatalf("the client was disconnected with %d events waiting", len(client.Events()))
	default:
	}
	if got := len(client.Events()); got != 4*members {
		t.Fatalf("the client has %d events waiting, want %d", got, 4*members)
	}
}

func TestShutdownFinishesMessagesAlreadyQueued(t *testing.T) {
	b, sink, stop := queuedChat(t, operationQueue)
	before := savedHead(t, b)
	entered, release := make(chan struct{}), make(chan struct{})
	if err := b.enqueue(t.Context(), func(context.Context) { close(entered); <-release }); err != nil {
		t.Fatal(err)
	}
	<-entered
	for i := range burstLimit + 9 {
		sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: strconv.Itoa(i), Time: time.Now()})
	}
	stop()
	close(release)
	select {
	case <-b.stopped:
	case <-time.After(waitLimit):
		t.Fatal("bouncer did not stop")
	}
	head, err := b.reader.Head(t.Context())
	if err != nil || head != before+burstLimit+9 {
		t.Fatalf("after shutdown, got head %d, err %v", head, err)
	}
	for i := range burstLimit + 9 {
		got, err := b.reader.Message(t.Context(), before+domain.MessageID(i+1))
		if err != nil || got.Text != strconv.Itoa(i) {
			t.Fatalf("line %d after shutdown: %+v %v", i, got, err)
		}
	}
}

func TestShutdownAppliesQueuedNickChangesBeforeCheckingMentions(t *testing.T) {
	b, sink, stop := queuedChat(t, operationQueue)
	if err := b.enqueue(t.Context(), func(ctx context.Context) {
		post := func(text string) {
			sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: text, Time: time.Now()})
		}
		post("hello reader")
		sink.Status(ircconn.Status{Phase: domain.PhaseReady, Nick: "new"})
		sink.Topic("#lounge", domain.Topic{Text: "updated"})
		if err := b.enqueue(ctx, func(context.Context) { t.Error("ran a user command during shutdown") }); err != nil {
			t.Error(err)
		}
		post("hello new")
		post("hello reader")
		stop()
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.stopped:
	case <-time.After(waitLimit):
		t.Fatal("bouncer did not stop")
	}
	got, complete, err := b.reader.Since(t.Context(), 0, 3)
	if err != nil || !complete || len(got) != 3 {
		t.Fatalf("queued messages: %+v (complete %v, %v)", got, complete, err)
	}
	if !got[0].Highlight || !got[1].Highlight || got[2].Highlight {
		t.Errorf("mentions before and after the nick change: %v, %v, %v", got[0].Highlight, got[1].Highlight, got[2].Highlight)
	}
	room, err := b.reader.Buffer(t.Context(), got[0].Buffer)
	if err != nil || room.Topic.Text != "updated" {
		t.Errorf("queued topic: %q, err %v", room.Topic.Text, err)
	}
}

func TestFullQueueStopsAcceptingMessagesAndReleasesBlockedSenders(t *testing.T) {
	b, sink, stop := queuedChat(t, 1)
	before := savedHead(t, b)
	busy, release := make(chan struct{}), make(chan struct{})
	if err := b.enqueue(t.Context(), func(context.Context) { close(busy); <-release }); err != nil {
		t.Fatal(err)
	}
	<-busy
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "ivy", Text: "before shutdown", Time: time.Now()})
	var senders sync.WaitGroup
	ready := make(chan struct{})
	for range 64 {
		senders.Go(func() {
			<-ready
			if err := b.queue(t.Context(), operation{run: func(context.Context) { t.Error("ran during shutdown") }}); !errors.Is(err, ErrStopped) {
				t.Errorf("full queue allowed an event after cancellation: %v", err)
			}
		})
	}
	close(ready)
	stop()
	close(release)
	senders.Wait()
	select {
	case <-b.stopped:
	case <-time.After(waitLimit):
		t.Fatal("shutdown stalled with a full queue")
	}
	if err := b.enqueue(t.Context(), func(context.Context) { t.Error("ran after shutdown") }); !errors.Is(err, ErrStopped) {
		t.Fatal(err)
	}
	got, err := b.reader.Message(t.Context(), before+1)
	if err != nil || got.Text != "before shutdown" {
		t.Fatalf("queued message: %+v %v", got, err)
	}
}

func TestShortBurstsCommitTogetherWithoutDelayingAnIsolatedLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat, sink, _ := queuedChat(t, operationQueue)
		before := savedHead(t, chat)
		ctx := t.Context()
		send := func(s string) {
			t.Helper()
			sink.Line(ircconn.Line{Target: "#lounge", Nick: "ivy", Kind: domain.KindMessage, Text: s, Time: time.Now(), Received: time.Now()})
			synctest.Wait()
		}
		check := func(want domain.MessageID) {
			t.Helper()
			id, err := chat.reader.Head(ctx)
			if err != nil || id != before+want {
				t.Fatalf("expected %d committed messages, got %d: %v", want, id-before, err)
			}
		}
		send("first")
		check(1)
		for _, text := range []string{"second", "third", "fourth"} {
			<-time.After(4 * time.Millisecond)
			send(text)
			check(1)
		}
		<-time.After(5 * time.Millisecond)
		synctest.Wait()
		check(4)
		<-time.After(time.Second)
		send("after the burst")
		check(5)
	})
}

func TestNetsplitCommitsTogetherAndKeepsMemberChangesInOrder(t *testing.T) {
	for name, invalid := range map[string]bool{"stored": false, "rolled back": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				chat, sink, _ := queuedChat(t, operationQueue)
				before := savedHead(t, chat)
				events := chat.hub.Subscribe(256)
				defer events.Close()
				sink.Line(ircconn.Line{Target: "#lounge", Nick: "oak", Kind: domain.KindMessage, Text: "before", Time: time.Now()})
				synctest.Wait()
				<-events.Events()
				var want []string
				for i := range 40 {
					nick := "member" + strconv.Itoa(i)
					line := ircconn.Line{Target: "#lounge", Nick: nick, Kind: domain.KindQuit, Text: "*.net *.split", Time: time.Now()}
					if invalid && i == 20 {
						line.Style = []domain.Span{{Text: "\xff"}}
					} else {
						want = append(want, "quit "+nick)
					}
					sink.Line(line)
					sink.Members("#lounge", domain.NickChange{Removed: nick})
					want = append(want, "left "+nick)
				}
				synctest.Wait()
				if head, err := chat.reader.Head(t.Context()); err != nil || head != before+1 {
					t.Fatalf("the quits were committed separately up to %d: %v", head, err)
				}
				<-time.After(burstDelay)
				synctest.Wait()
				var got []string
				for len(events.Events()) > 0 {
					switch event := (<-events.Events()).(type) {
					case domain.MessageAppended:
						got = append(got, "quit "+event.Message.Nick)
					case domain.MembersChanged:
						got = append(got, "left "+event.Removed)
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("got %v, want %v", got, want)
				}
			})
		})
	}
}

func BenchmarkNetsplit(b *testing.B) {
	const members = 747
	chat, sink, _ := queuedChat(b, operationQueue)
	line := ircconn.Line{Target: "#lounge", Nick: "ivy", Kind: domain.KindQuit, Text: "*.net *.split", Time: time.Now()}
	expected := savedHead(b, chat)
	for b.Loop() {
		for range members {
			sink.Line(line)
			sink.Members("#lounge", domain.NickChange{Removed: line.Nick})
		}
		expected += members
		head, err := perform(b.Context(), chat, chat.reader.Head)
		if err != nil || head != expected {
			b.Fatalf("stored %d of %d lines, err %v", head, expected, err)
		}
	}
}

func TestAStopLetsAStepFinishThatHasBegun(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	_, err := finish(t.Context(), s.b, func(ctx context.Context) (struct{}, error) {
		go s.stop()
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
		return struct{}{}, ctx.Err()
	})
	if err != nil {
		t.Errorf("the stop interrupted the step: %v", err)
	}
}
