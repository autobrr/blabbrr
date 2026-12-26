package bouncer

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func counted(text string) bool {
	_, err := strconv.Atoi(text)
	return err == nil
}

func TestAStopConfirmsToSojuExactlyWhatItSaved(t *testing.T) {
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Receipts: true, Accounts: map[string]string{"silt": "hunter2"}})
	if err != nil {
		t.Fatal(err)
	}
	server.Join("zeph", "#lounge")
	ctx, quiet := context.WithCancel(t.Context())
	defer quiet()
	go func() {
		for i := 0; rest(ctx, 200*time.Microsecond); i++ {
			server.Say("zeph", "#lounge", strconv.Itoa(i))
		}
	}()
	path := filepath.Join(t.TempDir(), "chat.db")
	for start := range 12 {
		store, err := history.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		b := New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
		ctx, stop := context.WithCancel(t.Context())
		var running sync.WaitGroup
		running.Go(func() {
			if err := b.Run(ctx); err != nil {
				t.Error(err)
			}
		})
		if start == 0 {
			network := domain.NetworkConfig{Name: "sim", Address: server.Addr(), Nick: "silt", Account: "silt/sim", Channels: []domain.ChannelConfig{{Name: "#lounge"}}}
			network.Secrets.AccountPassword = "hunter2"
			if _, err := b.AddNetwork(t.Context(), network); err != nil {
				t.Fatal(err)
			}
		}
		before := len(server.Confirmed())
		for expired := time.After(waitLimit); len(server.Confirmed()) < before+20; {
			select {
			case <-time.After(time.Millisecond):
			case <-expired:
				t.Fatal("no message was confirmed")
			}
		}
		stop()
		running.Wait()
		saved, _, err := store.Reader().Since(t.Context(), 0, 100_000)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, message := range saved {
			if message.Kind == domain.KindMessage {
				texts = append(texts, message.Text)
			}
		}
		confirmed := slices.DeleteFunc(server.Confirmed(), func(text string) bool { return !counted(text) })
		if texts = slices.DeleteFunc(texts, func(text string) bool { return !counted(text) }); !slices.Equal(confirmed, texts) {
			t.Fatalf("stop %d: %d messages confirmed and %d saved", start, len(confirmed), len(texts))
		}
	}
}

func throughSoju(t *testing.T) (*simnet.Server, *history.Store, *Bouncer, domain.BufferID, func()) {
	t.Helper()
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Receipts: true, Accounts: map[string]string{"silt": "hunter2"}})
	if err != nil {
		t.Fatal(err)
	}
	server.Join("zeph", "#lounge")
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	b := New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() {
		if err := b.Run(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() {
		cancel()
		running.Wait()
		_ = store.Close(context.WithoutCancel(t.Context()))
	})
	network := domain.NetworkConfig{Name: "sim", Address: server.Addr(), Nick: "silt", Account: "silt/sim", Channels: []domain.ChannelConfig{{Name: "#lounge"}}}
	network.Secrets.AccountPassword = "hunter2"
	added, err := b.AddNetwork(t.Context(), network)
	if err != nil {
		t.Fatal(err)
	}
	holds(t, "the join", func() bool { return slices.Contains(server.Members("#lounge"), "silt") })
	server.Say("zeph", "silt", "hello")
	holds(t, "the first receipt", func() bool { return slices.Contains(server.Confirmed(), "hello") })
	room, err := store.Reader().BufferNamed(t.Context(), added.ID, "zeph")
	if err != nil {
		t.Fatal(err)
	}
	return server, store, b, room.ID, func() {
		cancel()
		running.Wait()
	}
}

func holds(t *testing.T, what string, met func() bool) {
	t.Helper()
	for expired := time.After(waitLimit); !met(); {
		select {
		case <-time.After(time.Millisecond):
		case <-expired:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestSojuGetsNoReceiptForAMessageTheDatabaseRefused(t *testing.T) {
	server, store, b, room, _ := throughSoju(t)
	buffer, err := store.Reader().BufferMeta(t.Context(), room)
	if err != nil {
		t.Fatal(err)
	}
	network := buffer.Network
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.mu.RLock()
	sink := networkSink{bouncer: b, ctx: t.Context(), id: network, generation: b.networks[network].generation}
	b.mu.RUnlock()
	sink.Line(ircconn.Line{Target: "zeph", Kind: domain.KindMessage, Nick: "zeph", Text: "alone", Time: time.Now()})
	holds(t, "the first failure", func() bool { return b.ingestStats.failures.Load() > 0 })
	outcome := make(chan bool, 1)
	sink.AfterSaved(func(saved bool) {
		select {
		case outcome <- saved:
		default:
		}
	})
	if <-outcome {
		t.Fatal("a receipt after the failed write counted the message as saved")
	}
	failed := b.ingestStats.failures.Load()
	server.Say("zeph", "silt", "refused")
	holds(t, "the failure", func() bool { return b.ingestStats.failures.Load() > failed })
	rest(t.Context(), 300*time.Millisecond)
	if confirmed := server.Confirmed(); slices.Contains(confirmed, "refused") {
		t.Fatalf("confirmed %q", confirmed)
	}
}

func TestAStopSavesYourOwnMessageAndConfirmsIt(t *testing.T) {
	server, store, b, room, stop := throughSoju(t)
	busy, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = b.enqueue(t.Context(), func(context.Context) {
			close(busy)
			<-release
		})
	}()
	<-busy
	sent := make(chan error, 1)
	go func() {
		_, err := b.Send(t.Context(), SendRequest{Buffer: room, Text: "mine", ClientTag: "one"})
		select {
		case sent <- err:
		case <-t.Context().Done():
		}
	}()
	holds(t, "the message", func() bool { return len(b.ops) > 0 })
	rest(t.Context(), 100*time.Millisecond)
	started := time.Now()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		stop()
	}()
	rest(t.Context(), 100*time.Millisecond)
	close(release)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	<-stopped
	if took := time.Since(started); took >= sojuGoodbye {
		t.Fatalf("the stop took %s", took)
	}
	if !slices.Contains(server.Confirmed(), "mine") {
		t.Fatalf("confirmed %q", server.Confirmed())
	}
	saved, err := store.Reader().ByClientTag(t.Context(), "one")
	if err != nil || len(saved) != 1 {
		t.Fatalf("saved %d, %v", len(saved), err)
	}
}
