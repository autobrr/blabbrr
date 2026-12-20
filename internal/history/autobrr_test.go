package history

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestAutobrrGrantAcrossNetworkChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*domain.NetworkConfig)
		revoke bool
	}{
		{"nick", func(c *domain.NetworkConfig) { c.Nick = "new" }, false},
		{"add NickServ password", func(c *domain.NetworkConfig) { c.Secrets.AccountPassword = "new" }, false},
		{"register and rename", func(c *domain.NetworkConfig) { c.Nick = "new"; c.Secrets.AccountPassword = "new" }, false},
		{"name", func(c *domain.NetworkConfig) { c.Name = "Local" }, false},
		{"invite", func(c *domain.NetworkConfig) { c.AddPrivateInvite("Gate join #other", false) }, false},
		{"other channel", func(c *domain.NetworkConfig) { c.Channels = c.Channels[:1] }, false},
		{"same server password", func(c *domain.NetworkConfig) { c.Secrets.ServerPassword = "original" }, false},
		{"server password", func(c *domain.NetworkConfig) { c.Secrets.ServerPassword = "changed" }, true},
		{"remove server password", func(c *domain.NetworkConfig) { c.Secrets.ServerPassword = "" }, true},
		{"both passwords", func(c *domain.NetworkConfig) { c.Secrets.AccountPassword = "new"; c.Secrets.ServerPassword = "new" }, true},
		{"account", func(c *domain.NetworkConfig) { c.Account = "new" }, true},
		{"server", func(c *domain.NetworkConfig) { c.Address = "irc.other.test" }, true},
		{"TLS", func(c *domain.NetworkConfig) { c.TLS = true }, true},
		{"upstream", func(c *domain.NetworkConfig) { c.Upstream = "other" }, true},
		{"granted channel", func(c *domain.NetworkConfig) { c.Channels = c.Channels[1:] }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "history.db")
			store := openStore(t, path, Options{})
			saved, err := store.SaveNetwork(ctx, domain.NetworkConfig{
				Name: "Test", Address: "irc.example.test", Nick: "reader",
				Secrets:  domain.NetworkSecrets{ServerPassword: "original"},
				Channels: []domain.ChannelConfig{{Name: "#feed"}, {Name: "#other"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			grant := AutobrrGrant{Network: saved.ID, Channels: []string{"#feed"}}
			if err := store.GrantAutobrr(ctx, grant, grantVerifier, saved.Config); err != nil {
				t.Fatal(err)
			}
			test.change(&saved.Config)
			if err := store.UpdateNetwork(ctx, saved); err != nil {
				t.Fatal(err)
			}
			closeStore(t, store)
			reopened := openStore(t, path, Options{})
			if active, err := reopened.AutobrrActive(ctx, grantVerifier); err != nil || active == test.revoke {
				t.Fatalf("grant active after restart = %v (%v), want %v", active, err, !test.revoke)
			}
			if !test.revoke {
				if got, err := reopened.AutobrrGrant(ctx, grantVerifier); err != nil || got.Network != grant.Network || !slices.Equal(got.Channels, grant.Channels) {
					t.Fatalf("grant after restart = %+v (%v), want %+v", got, err, grant)
				}
			}
		})
	}
}
