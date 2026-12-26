package history

import (
	"errors"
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
			err = store.UpdateNetwork(ctx, saved, "")
			if test.revoke {
				warning, ok := errors.AsType[*AutobrrRevocationError](err)
				if !ok || warning.Revision == "" {
					t.Fatalf("expected a warning before revocation, got %v", err)
				}
				if active, err := store.AutobrrActive(ctx, grantVerifier); err != nil || !active {
					t.Fatalf("grant lost before confirmation (%v)", err)
				}
				err = store.UpdateNetwork(ctx, saved, warning.Revision)
			}
			if err != nil {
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

func TestLeavingAGrantedChannelRollsBackWhenClosingFails(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	saved := network(t, r.store, "testnet")
	saved.Config.Channels = []domain.ChannelConfig{{Name: "#lounge"}}
	if err := r.store.UpdateNetwork(ctx, saved, ""); err != nil {
		t.Fatal(err)
	}
	grant := AutobrrGrant{Network: saved.ID, Channels: []string{"#lounge"}}
	if err := r.store.GrantAutobrr(ctx, grant, grantVerifier, saved.Config); err != nil {
		t.Fatal(err)
	}
	saved.Config.Channels = nil
	_, err := r.store.LeaveChannels(ctx, saved, []string{"#lounge"}, "")
	warning, ok := errors.AsType[*AutobrrRevocationError](err)
	if !ok {
		t.Fatalf("expected a warning before leaving, got %v", err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER stop_close BEFORE UPDATE OF closed ON buffers
		WHEN NEW.closed = 1 BEGIN SELECT RAISE(ABORT, 'disk error fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.LeaveChannels(ctx, saved, []string{"#lounge"}, warning.Revision); err == nil {
		t.Fatal("leaving succeeded despite the failed write")
	}
	if active, err := r.store.AutobrrActive(ctx, grantVerifier); err != nil || !active {
		t.Fatalf("grant lost after a failed leave: %v", err)
	}
	if len(network(t, r.store, "testnet").Config.Channels) != 1 {
		t.Fatal("the failed leave removed the saved channel")
	}
	if room, err := r.reader.Buffer(ctx, r.lounge); err != nil || room.Closed {
		t.Fatalf("the failed leave closed the channel: %v", err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "DROP TRIGGER stop_close"); err != nil {
		t.Fatal(err)
	}
	closed, err := r.store.LeaveChannels(ctx, saved, []string{"#lounge"}, warning.Revision)
	if err != nil || len(closed) != 1 || closed[0].ID != r.lounge || !closed[0].Closed {
		t.Fatalf("could not retry the same confirmation: %v", err)
	}
	if active, err := r.store.AutobrrActive(ctx, grantVerifier); err != nil || active {
		t.Fatalf("grant survived the confirmed leave: %v", err)
	}
}

func TestAutobrrUpgradePreservesOnlyActiveGrants(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "revoked"}[revoked], func(t *testing.T) {
			ctx := t.Context()
			path := openPlaintextHistory(t)
			if revoked {
				db, err := openWriter(dsn(path, "NORMAL"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.ExecContext(ctx, `UPDATE networks SET config=json_set(config,'$.config.nick','new') WHERE id=1`)
				if err := errors.Join(err, db.Close()); err != nil {
					t.Fatal(err)
				}
			}
			store := openStore(t, path, Options{})
			saved := network(t, store, "Tracker")
			saved.Config.Nick = "registered"
			saved.Config.Secrets.AccountPassword = "new-password"
			if err := store.UpdateNetwork(ctx, saved, ""); err != nil {
				t.Fatal(err)
			}
			closeStore(t, store)
			reopened := openStore(t, path, Options{})
			if active, err := reopened.AutobrrActive(ctx, grantVerifier); err != nil || active == revoked {
				t.Fatalf("grant active after upgrade and restart = %v (%v), want %v", active, err, !revoked)
			}
			saved.Config.Account = "other"
			err := reopened.UpdateNetwork(ctx, saved, "")
			if revoked {
				if err != nil {
					t.Fatalf("unexpected warning for revoked grant: %v", err)
				}
				return
			}
			warning, ok := errors.AsType[*AutobrrRevocationError](err)
			if !ok || warning.Revision == "" {
				t.Fatalf("expected a warning for the upgraded grant, got %v", err)
			}
			if err := reopened.RevokeAutobrr(ctx, saved.Config.Name); err != nil {
				t.Fatal(err)
			}
			if err := reopened.UpdateNetwork(ctx, saved, warning.Revision); !errors.Is(err, ErrStaleAutobrr) {
				t.Fatalf("stale confirmation after revoke: %v", err)
			}
			if network(t, reopened, "Tracker").Config.Account == saved.Config.Account {
				t.Fatal("a stale confirmation changed the account")
			}
		})
	}
}
