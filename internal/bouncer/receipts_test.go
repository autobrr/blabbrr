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
