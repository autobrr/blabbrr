package bouncer

import (
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestTrustCertificateChecksCurrentNetworkAndReconnects(t *testing.T) {
	c := startChat(t)
	ctx := t.Context()
	cert, err := simnet.Certificate(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(cert.Certificate[0]))
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{TLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}})
	if err != nil {
		t.Fatal(err)
	}
	config := domain.NetworkConfig{Name: "Example", Address: server.Addr(), TLS: true, Nick: "reader"}
	status, err := c.bouncer.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	c.waitFor(t, "certificate", func(event domain.Event) bool {
		e, ok := event.(domain.NetworkChanged)
		return ok && e.Status.ID == status.ID && e.Status.Untrusted == pin
	})
	edit := NetworkEdit{Address: config.Address, Nick: config.Nick, TLS: true, Trust: pin}
	wrong := edit
	wrong.Trust = fmt.Sprintf("%064x", 1)
	changed := edit
	changed.Address = "irc.example.test:6697"
	for _, invalid := range []NetworkEdit{wrong, changed} {
		if _, err := c.bouncer.EditNetwork(ctx, status.ID, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid trust: %v", err)
		}
	}
	if _, err := c.bouncer.EditNetwork(ctx, 1, edit); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-network trust: %v", err)
	}
	if _, err := c.bouncer.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	c.waitFor(t, "pinned connection", func(event domain.Event) bool {
		e, ok := event.(domain.NetworkChanged)
		return ok && e.Status.ID == status.ID && e.Status.Phase == domain.PhaseReady && e.Status.Untrusted == ""
	})
	saved, err := c.bouncer.store.Networks(ctx)
	if err != nil || len(saved) != 2 || len(saved[0].Config.Pins) != 0 || !slices.Equal(saved[1].Config.Pins, []string{pin}) {
		t.Fatalf("unexpected saved trust: %v", err)
	}
}

func TestPinEditsKeepTrustUnlessExplicitlyRemoved(t *testing.T) {
	c := startChat(t)
	ctx := t.Context()
	pin := fmt.Sprintf("%064x", 1)
	config := domain.NetworkConfig{Name: "Example", Address: "127.0.0.1:0", Nick: "reader", Pins: []string{pin}}
	if _, err := c.bouncer.AddNetwork(ctx, config); !errors.Is(err, ErrInvalid) {
		t.Fatalf("pin on plaintext connection: %v", err)
	}
	config.TLS = true
	config.Pins = []string{pin, "invalid"}
	if _, err := c.bouncer.AddNetwork(ctx, config); !errors.Is(err, ErrInvalid) {
		t.Fatalf("partial pin list: %v", err)
	}
	config.Pins = []string{pin}
	status, err := c.bouncer.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	edit := NetworkEdit{Address: config.Address, Nick: "renamed", TLS: true}
	if _, err := c.bouncer.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	assertPins := func(want []string) {
		t.Helper()
		settings, err := c.bouncer.NetworkSettings(ctx, status.ID)
		if err != nil || !slices.Equal(settings.Pins, want) {
			t.Fatalf("saved pins %v, want %v: %v", settings.Pins, want, err)
		}
	}
	assertPins(config.Pins)
	edit.Pins = []string{}
	if _, err := c.bouncer.EditNetwork(ctx, status.ID, edit); !errors.Is(err, ErrInvalid) {
		t.Fatalf("stale edit: %v", err)
	}
	assertPins(config.Pins)
	edit.PinBase = config.Pins
	if _, err := c.bouncer.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	assertPins(nil)
}
