package bouncer

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func startSoju(t *testing.T) (*simnet.Server, SojuLogin) {
	t.Helper()
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts: map[string]string{"silt": "hunter2"},
		Upstreams: []simnet.Upstream{
			{Name: "BTN", Host: "irc.btn.test", Port: 6697, TLS: true, Nick: "pip7", State: "connected"},
			{Name: "Libera", Host: "irc.libera.test", Port: 6697, TLS: true, Nick: "lib", State: "connected"},
			{Name: "simnet", Host: "irc.sim.test", Port: 6667, State: "disconnected"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return server, SojuLogin{Address: server.Addr(), Username: "silt", Password: "hunter2"}
}

func TestImportingFromSojuAddsEachPickedNetworkSignedInThroughSoju(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	_, login := startSoju(t)
	if _, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "old BTN", Address: "127.0.0.1:1", Nick: "pip7", Account: "silt/BTN@thelounge", Disabled: true}); err != nil {
		t.Fatal(err)
	}

	found, err := started.bouncer.SojuNetworks(ctx, login)
	if err != nil {
		t.Fatal(err)
	}
	want := []SojuNetwork{
		{ID: "1", Name: "BTN", Host: "irc.btn.test:6697", Nick: "pip7", State: "connected", Added: true, Network: 2, History: SojuHistoryAvailable},
		{ID: "2", Name: "Libera", Host: "irc.libera.test:6697", Nick: "lib", State: "connected"},
		{ID: "3", Name: "simnet", Host: "irc.sim.test:6667", State: "disconnected"},
	}
	if !slices.Equal(found, want) {
		t.Fatalf("want %+v, got %+v", want, found)
	}

	imported, err := started.bouncer.ImportSoju(ctx, login, []string{"btn", "Libera", "simnet"}, false)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(imported))
	for _, status := range imported {
		names = append(names, status.Name)
	}
	if !slices.Equal(names, []string{"Libera", "simnet (soju)"}) {
		t.Fatalf("want Libera and a renamed simnet, with BTN left alone because blabbrr has it, got %v", names)
	}
	saved, err := started.bouncer.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	configs := make(map[string]domain.NetworkConfig, len(saved))
	for _, network := range saved {
		configs[network.Config.Name] = network.Config
	}
	libera, renamed := configs["Libera"], configs["simnet (soju)"]
	if libera.Address != login.Address || libera.Account != "silt/Libera@blabbrr" || libera.Nick != "lib" || libera.Secrets.AccountPassword != "hunter2" || len(libera.Channels) != 0 || libera.Upstream != "irc.libera.test" {
		t.Errorf("Libera is saved as %+v, want it to sign in to soju as silt/Libera@blabbrr with nick lib, no channels of its own, and the server behind soju kept", libera)
	}
	if renamed.Account != "silt/simnet@blabbrr" || renamed.Nick != "silt" {
		t.Errorf("the renamed network is saved as %+v, want soju's own name in the account and the username as the nick", renamed)
	}
	started.waitFor(t, "the imported network to sign in through soju", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == imported[0].ID && changed.Status.Phase == domain.PhaseReady
	})

	again, err := started.bouncer.ImportSoju(ctx, login, []string{"Libera"}, false)
	if err != nil || len(again) != 0 {
		t.Fatalf("importing a network blabbrr has should add nothing, got %v, %v", again, err)
	}
}

func TestImportingFromSojuSaysPlainlyWhatWentWrong(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	_, login := startSoju(t)
	wrong := login
	wrong.Password = "nope"
	bound := login
	bound.Username = "silt/BTN@thelounge"
	portless := login
	portless.Address = "127.0.0.1"
	cases := []struct {
		name  string
		run   func() error
		wants string
	}{
		{"an unknown network", func() error { _, err := started.bouncer.ImportSoju(ctx, login, []string{"Rizon"}, false); return err }, `soju has no network named "Rizon"`},
		{"no network picked", func() error { _, err := started.bouncer.ImportSoju(ctx, login, nil, false); return err }, "pick at least one network"},
		{"a wrong password", func() error { _, err := started.bouncer.SojuNetworks(ctx, wrong); return err }, "did not accept that username and password"},
		{"a username with a network", func() error { _, err := started.bouncer.SojuNetworks(ctx, bound); return err }, "username alone"},
		{"an address without a port", func() error { _, err := started.bouncer.SojuNetworks(ctx, portless); return err }, "an address and a port"},
	}
	for _, check := range cases {
		err := check.run()
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), check.wants) {
			t.Errorf("%s: want an invalid request that says %q, got %v", check.name, check.wants, err)
		}
	}
}
