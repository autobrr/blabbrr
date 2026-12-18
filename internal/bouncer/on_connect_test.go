package bouncer

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOnConnectRestartsWithoutAClientAndKeepsNetworksSeparate(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	sent := make(chan string, 16)
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		Operators: map[string]string{"alex": "disposable-password"},
		Received: func(line string) {
			verb, _, _ := strings.Cut(line, " ")
			if verb == "OPER" || verb == "SAJOIN" || verb == "MODE" || verb == "VERSION" {
				select {
				case sent <- verb:
				case <-ctx.Done():
				}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := func(t *testing.T) *Bouncer {
		store, err := history.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := store.Close(ctx); err != nil {
				t.Error(err)
			}
		})
		b := New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
		run, cancel := context.WithCancel(t.Context())
		go func() {
			if err := b.Run(run); err != nil {
				t.Error(err)
			}
		}()
		t.Cleanup(func() { cancel(); <-b.stopped })
		return b
	}
	expect := func(t *testing.T, verbs ...string) {
		t.Helper()
		for _, want := range verbs {
			select {
			case got := <-sent:
				if got != want {
					t.Fatalf("got %s, expected %s", got, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("missing %s", want)
			}
		}
	}
	var id domain.NetworkID
	t.Run("save", func(t *testing.T) {
		b := start(t)
		for _, nick := range []string{"reader", "guest"} {
			status, err := b.AddNetwork(ctx, domain.NetworkConfig{Address: server.Addr(), Name: nick, Nick: nick})
			if err != nil {
				t.Fatal(err)
			}
			id = status.ID
		}
		_, err := b.EditNetwork(ctx, id, NetworkEdit{Address: server.Addr(), Nick: "guest", OnConnect: &ConnectEdit{
			Enabled: true, SaveOperator: true, OperatorPassword: new("disposable-password"),
			Rows: []ConnectRowEdit{{Text: new("/mode +R")}, {Text: new("/oper alex ${secret:oper_password}")}, {Text: new("/sajoin #staff")}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		expect(t, "MODE", "OPER", "SAJOIN")
	})
	if t.Failed() {
		return
	}
	if _, err := history.RotateKeys(ctx, path, ""); err != nil {
		t.Fatal(err)
	}
	t.Run("restart", func(t *testing.T) {
		b := start(t)
		expect(t, "MODE", "OPER", "SAJOIN")
		other, err := b.NetworkSettings(ctx, 1)
		if err != nil || other.OnConnect.Enabled || other.OnConnect.Operator != domain.SecretNone {
			t.Fatal("the first network inherited automatic sign-in")
		}
		settings, err := b.NetworkSettings(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		edit := NetworkEdit{Address: server.Addr(), Nick: "guest", OnConnect: &ConnectEdit{Revision: settings.OnConnect.Revision, Rows: []ConnectRowEdit{{ID: settings.OnConnect.Rows[0].ID}}}}
		if _, err = b.EditNetwork(ctx, id, edit); err != nil {
			t.Fatal(err)
		}
		if _, err = b.EditNetwork(ctx, id, NetworkEdit{Address: server.Addr(), Nick: "guest", OnConnect: &ConnectEdit{Enabled: true, Rows: []ConnectRowEdit{{Text: new("/mode +i")}}}}); err == nil {
			t.Fatal("stale edit accepted")
		}
	})
	t.Run("disabled", func(t *testing.T) {
		b := start(t)
		snapshot, events, err := b.Watch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer events.Close()
		for _, network := range snapshot.Networks {
			if network.ID != id {
				continue
			}
			if network.Phase != domain.PhaseReady {
			ready:
				for {
					select {
					case event := <-events.Events():
						if update, ok := event.(domain.NetworkChanged); ok && update.Status.ID == id && update.Status.Phase == domain.PhaseReady {
							break ready
						}
					case <-time.After(5 * time.Second):
						t.Fatal("disabled network did not connect")
					}
				}
			}
		}
		for _, buffer := range snapshot.Buffers {
			if buffer.Network == id && buffer.Kind == domain.BufferServer {
				if _, err := b.Send(ctx, SendRequest{Buffer: buffer.ID, Text: "/version", ClientTag: "end"}); err != nil {
					t.Fatal(err)
				}
			}
		}
		expect(t, "VERSION")
	})
}
