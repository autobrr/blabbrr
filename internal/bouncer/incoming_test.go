package bouncer

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

func queuedChat(t testing.TB, capacity int) (*Bouncer, networkSink, context.CancelFunc) {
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
	b := New(store, hub.New(), zerolog.Nop(), Options{})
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

func BenchmarkIncoming(b *testing.B) {
	for _, size := range []int{1, 256} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			chat, sink, _ := queuedChat(b, operationQueue)
			line := ircconn.Line{Target: "#lounge", Nick: "ivy", Kind: domain.KindMessage, Text: "Anyone else seeing slow announces today?", Time: time.Now()}
			var expected domain.MessageID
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
	sink.Members("#lounge")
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
		if got := expect(strconv.Itoa(i)); got.ID != domain.MessageID(i+1) {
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
	if head != 2 || !slices.Equal(got, []string{"one", "two"}) {
		t.Fatalf("after rollback at %d, published %v", head, got)
	}
}

func TestShutdownFinishesTheLineTakenFromTheQueue(t *testing.T) {
	b, sink, stop := queuedChat(t, 0)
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
	if err != nil || head != 1 {
		t.Fatalf("after shutdown, got head %d, err %v", head, err)
	}
}
