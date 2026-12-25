package bouncer

import (
	"context"
	"maps"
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

func TestEventLoggingFiltersEachDestinationBeforeBatching(t *testing.T) {
	b, first, _ := queuedWithOptions(t, operationQueue, Options{Autobrr: true})
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	other, err := b.AddNetwork(ctx, domain.NetworkConfig{Name: "second", Address: "127.0.0.1:1", Nick: "reader", Disabled: true, Channels: []domain.ChannelConfig{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	before := savedHead(t, b)
	second := networkSink{ctx: ctx, bouncer: b, id: other.ID}
	send := func(s networkSink, target string, k domain.MessageKind, text string) {
		s.Line(ircconn.Line{Target: target, Kind: k, Nick: "ivy", Text: text, Time: time.Now()})
	}
	send(first, "#lounge", domain.KindJoin, "before")
	send(first, "#other", domain.KindJoin, "before")
	if err := b.SetLogging(ctx, history.LoggingChange{Rule: history.EventRule{"join": "skip", "quit": "skip", "nick": "skip", "part": "skip", "mode": "skip", "topic": "skip", "kick": "skip"}}); err != nil {
		t.Fatal(err)
	}
	rooms, err := b.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var lounge, otherRoom domain.BufferID
	for _, room := range rooms {
		if room.Network != first.id {
			continue
		}
		switch room.Name {
		case "#lounge":
			lounge = room.ID
		case "#other":
			otherRoom = room.ID
		}
	}
	if lounge == 0 || otherRoom == 0 {
		t.Fatal(rooms)
	}
	if err := b.SetLogging(ctx, history.LoggingChange{Network: second.id, Revision: 1, Rule: history.EventRule{"quit": "save", "nick": "save"}}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetLogging(ctx, history.LoggingChange{Buffer: otherRoom, Revision: 2, Rule: history.EventRule{"quit": "save"}}); err != nil {
		t.Fatal(err)
	}
	events := b.hub.Subscribe(1024)
	defer events.Close()
	for i := range 33 {
		for _, kind := range []domain.MessageKind{"join", "mode", "topic", "quit", "part", "nick", "kick"} {
			send(first, "#lounge", kind, "not-saved")
		}
		send(first, "#other", "quit", "one room")
		send(second, "#lounge", "quit", "other network")
		send(first, "#lounge", "message", "preserved chat")
		if i%2 == 0 {
			send(first, "#lounge", "notice", "preserved notice")
		} else {
			send(first, "#lounge", "action", "preserved action")
		}
	}
	send(first, "#lounge", "error", "preserved error")
	if err := b.SetLogging(ctx, history.LoggingChange{Revision: 3, Rule: history.EventRule{}}); err != nil {
		t.Fatal(err)
	}
	send(first, "#lounge", "join", "after")
	head, err := perform(ctx, b, b.reader.Head)
	if err != nil || head != before+136 {
		t.Fatal(head, err)
	}
	sent := before + 2
	unlogged := make(map[domain.MessageKind]int)
	for len(events.Events()) > 0 {
		switch item := (<-events.Events()).(type) {
		case domain.MessageAppended:
			sent++
			if item.Message.ID != sent || item.Message.Text == "not-saved" {
				t.Fatal(item)
			}
		case domain.ActivityUnlogged:
			// Live IRC clients still hear the skipped lines, once each.
			if item.Message.ID != 0 || item.Message.Text != "not-saved" || item.Message.Buffer != lounge || item.Message.Origin.Command == "" {
				t.Fatal(item)
			}
			unlogged[item.Message.Kind]++
		}
	}
	if sent != head {
		t.Fatal("missing or duplicate stream events", sent)
	}
	if len(unlogged) != 7 || slices.ContainsFunc(slices.Collect(maps.Values(unlogged)), func(n int) bool { return n != 33 }) {
		t.Fatal("skipped lines did not reach the live stream once each", unlogged)
	}
	page, err := b.reader.Page(ctx, lounge, history.Latest(), 100)
	if err != nil || len(page.Messages) != 69 || page.Messages[0].Text != "before" || page.Messages[68].Text != "after" {
		t.Fatal(len(page.Messages), err)
	}
	otherPage, err := b.reader.Page(ctx, otherRoom, history.Latest(), 100)
	if err != nil || len(otherPage.Messages) != 34 || slices.ContainsFunc(otherPage.Messages[1:], func(m domain.Message) bool { return m.Text != "one room" }) {
		t.Fatal(len(otherPage.Messages), err)
	}
	hits, err := b.reader.Search(ctx, history.SearchRequest{Text: "preserved chat", Scope: lounge, Limit: 100})
	if err != nil || len(hits.Hits) != 33 {
		t.Fatal(len(hits.Hits), err)
	}
	if stats := b.Ingestion(); stats.Interruptions != 0 || stats.Failures != 0 {
		t.Fatal(stats)
	}
}

func TestSkippedEventsPreserveJoinedFeedAndLiveOrder(t *testing.T) {
	b, sink, password := feedFixture(t)
	before := savedHead(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	if err := b.SetLogging(ctx, history.LoggingChange{Rule: history.EventRule{"join": "skip", "quit": "skip", "kick": "skip"}}); err != nil {
		t.Fatal(err)
	}
	feed := openFeedFixture(t, b, sink, password)
	if err := feed.Join(ctx, "#lounge"); err != nil {
		t.Fatal(err)
	}
	for i := range 96 {
		sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindQuit, Nick: "someone", Text: "noise", Time: time.Now()})
		line := "announce " + strconv.Itoa(i)
		sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "bot", Text: line, LiveText: line, Time: time.Now(), Received: time.Now()})
	}
	for i := range 96 {
		select {
		case got := <-feed.Messages():
			if got.Text != "announce "+strconv.Itoa(i) {
				t.Fatal(i, got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindKick, Left: true, Nick: "operator", Text: "removed", Time: time.Now()})
	select {
	case <-feed.Done():
	case <-ctx.Done():
		t.Fatal("skipping the kick retained a live feed")
	}
	page, complete, err := b.reader.Since(ctx, 0, 100)
	if err != nil || !complete || len(page) != 96 {
		t.Fatal(len(page), complete, err)
	}
	for i, got := range page {
		if got.ID != before+domain.MessageID(i+1) || got.Text != "announce "+strconv.Itoa(i) {
			t.Fatal(i, got)
		}
	}
}

func TestEventRuleSurvivesRestartWithoutSavingPlayback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	var id domain.NetworkID
	var before domain.MessageID
	for pass := range 3 {
		if !t.Run(strconv.Itoa(pass), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
			defer cancel()
			store, err := history.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := store.Close(context.WithoutCancel(ctx)); err != nil {
					t.Error(err)
				}
			}()
			b := New(store, hub.New(), zerolog.Nop(), Options{})
			run, stop := context.WithCancel(ctx)
			go func() {
				if err := b.Run(run); err != nil {
					t.Error(err)
				}
			}()
			defer func() { stop(); <-b.stopped }()
			if pass == 0 {
				n, err := b.AddNetwork(ctx, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:1", Nick: "reader", Disabled: true})
				if err != nil {
					t.Fatal(err)
				}
				id, before = n.ID, savedHead(t, b)
				if err := b.SetLogging(ctx, history.LoggingChange{Network: id, Rule: history.EventRule{"part": "skip"}}); err != nil {
					t.Fatal(err)
				}
				return
			}
			if _, err := perform(ctx, b, b.reader.Head); err != nil {
				t.Fatal(err)
			}
			sink := networkSink{ctx: ctx, bouncer: b, id: id}
			sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindPart, Nick: "ivy", Text: "unrecorded", Time: time.Unix(42, 0), Quiet: true})
			sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindNotice, Nick: "ivy", Text: "recorded", Time: time.Unix(43, 0), Quiet: true})
			head, err := perform(ctx, b, b.reader.Head)
			if err != nil || head != before+domain.MessageID(pass) {
				t.Fatal(head, err)
			}
			hits, err := b.reader.Search(ctx, history.SearchRequest{Text: "unrecorded", Limit: 10})
			if err != nil || len(hits.Hits) != 0 {
				t.Fatal(len(hits.Hits), err)
			}
		}) {
			return
		}
	}
}
