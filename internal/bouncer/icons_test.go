package bouncer

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/icons"
	"github.com/s0up4200/blabbrr/internal/presets"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type fakeIcons struct {
	mu      guard.Mutex
	icons   map[string]icons.Icon
	calls   map[string]int
	fetched chan string
}

func newFakeIcons(known map[string]icons.Icon) *fakeIcons {
	return &fakeIcons{icons: known, calls: map[string]int{}, fetched: make(chan string, 64)}
}

func (f *fakeIcons) Fetch(_ context.Context, site string) (icons.Icon, error) {
	f.mu.Lock()
	f.calls[site]++
	icon, found := f.icons[site]
	f.mu.Unlock()
	select {
	case f.fetched <- site:
	default:
	}
	if !found {
		return icons.Icon{}, fmt.Errorf("%w for %s", icons.ErrNoIcon, site)
	}
	return icon, nil
}

func (f *fakeIcons) asked(site string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[site]
}

func (f *fakeIcons) waitFor(t *testing.T, site string) {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case fetched := <-f.fetched:
			if fetched == site {
				return
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for the icon of %s to be fetched", site)
		}
	}
}

func openStore(t *testing.T) *history.Store {
	t.Helper()
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	return store
}

func runWithIcons(t *testing.T, store *history.Store, source IconSource) chat {
	t.Helper()
	return runWith(t, store, Options{Icons: source})
}

func runWith(t *testing.T, store *history.Store, options Options) chat {
	t.Helper()
	options.Timing = fastTiming
	started := chat{bouncer: New(store, hub.New(), zerolog.Nop(), options), reader: store.Reader()}
	runCtx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := started.bouncer.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})
	var err error
	if _, started.events, err = started.bouncer.Watch(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(started.events.Close)
	return started
}

func quietNetwork(name, upstream string) domain.NetworkConfig {
	return domain.NetworkConfig{Name: name, Address: "127.0.0.1:1", Nick: "me", Upstream: upstream, Disabled: true}
}

func TestANetworkWearsItsWebsiteIconAndKeepsItAfterARestart(t *testing.T) {
	ctx := t.Context()
	store := openStore(t)
	mark := icons.Icon{PNG: []byte("a png"), Hash: "abc123abc123", Tone: icons.Dark}
	fake := newFakeIcons(map[string]icons.Icon{"example.org": mark})
	started := runWithIcons(t, store, fake)

	tracker, err := started.bouncer.AddNetwork(ctx, quietNetwork("tracker", "irc.example.org"))
	if err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the network to wear its icon", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == tracker.ID && changed.Status.Icon == mark.Hash && changed.Status.IconTone == "dark"
	})
	picture, hash, err := started.bouncer.NetworkIcon(ctx, tracker.ID)
	if err != nil || string(picture) != "a png" || hash != mark.Hash {
		t.Fatalf("the icon reads %q %q (%v), want the fetched picture", picture, hash, err)
	}

	if _, err := started.bouncer.AddNetwork(ctx, quietNetwork("broken", "irc.broken.org")); err != nil {
		t.Fatal(err)
	}
	fake.waitFor(t, "broken.org")
	sibling, err := started.bouncer.AddNetwork(ctx, quietNetwork("sibling", "chat.example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if sibling.Icon != mark.Hash {
		t.Errorf("a second network on the same site starts as %+v, want the icon at once", sibling)
	}
	settled := time.Now().Add(waitLimit)
	for site, due := started.bouncer.dueSite(time.Now()); due; site, due = started.bouncer.dueSite(time.Now()) {
		if time.Now().After(settled) {
			t.Fatalf("%s stays due after every site was tried: a failed site waits before it is asked again", site)
		}
		runtime.Gosched()
	}
	if _, due := started.bouncer.dueSite(time.Now().Add(iconRetryFirst + time.Second)); !due {
		t.Errorf("the failed site is not tried again after %v", iconRetryFirst)
	}
	if fake.asked("example.org") != 1 || fake.asked("broken.org") != 1 {
		t.Errorf("asked %v, want each site once", fake.calls)
	}

	reopened := runWithIcons(t, store, nil)
	snapshot, err := reopened.bouncer.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for len(snapshot.Networks) < 3 {
		reopened.waitFor(t, "the networks to start again", func(event domain.Event) bool {
			_, ok := event.(domain.NetworkChanged)
			return ok
		})
		if snapshot, err = reopened.bouncer.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, status := range snapshot.Networks {
		if want := map[string]string{"tracker": mark.Hash, "sibling": mark.Hash}[status.Name]; status.Icon != want {
			t.Errorf("after a restart %s wears %q, want %q", status.Name, status.Icon, want)
		}
	}
	if _, due := reopened.bouncer.dueSite(time.Now()); due {
		t.Errorf("after a restart a site is due again: a fresh icon and a waiting failure both last across a restart")
	}
	if _, due := reopened.bouncer.dueSite(time.Now().Add(iconRetryFirst + time.Second)); !due {
		t.Errorf("after a restart the failed site is not tried again after %v", iconRetryFirst)
	}
}

func TestTurningIconsOffStopsEveryFetchUntilTheyAreOnAgain(t *testing.T) {
	ctx := t.Context()
	fake := newFakeIcons(map[string]icons.Icon{"example.org": {PNG: []byte("png"), Hash: "ffffffffffff"}})
	started := runWithIcons(t, openStore(t), fake)
	off, on := false, true
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{NetworkIcons: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.AddNetwork(ctx, quietNetwork("tracker", "irc.example.org")); err != nil {
		t.Fatal(err)
	}
	if site, due := started.bouncer.dueSite(time.Now()); due {
		t.Fatalf("%s is due while icons are off", site)
	}
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{NetworkIcons: &on}); err != nil {
		t.Fatal(err)
	}
	fake.waitFor(t, "example.org")
	settled := time.Now().Add(waitLimit)
	for _, due := started.bouncer.dueSite(time.Now()); due; _, due = started.bouncer.dueSite(time.Now()) {
		if time.Now().After(settled) {
			t.Fatal("example.org stays due after its icon was fetched")
		}
		runtime.Gosched()
	}
	if site, due := started.bouncer.dueSite(time.Now().Add(iconKept - time.Hour)); due {
		t.Errorf("%s is fetched again before %v", site, iconKept)
	}
	if site, due := started.bouncer.dueSite(time.Now().Add(iconKept + time.Hour)); !due || site != "example.org" {
		t.Errorf("an icon older than %v is never fetched again, got %q %v", iconKept, site, due)
	}
}

func TestASojuNetworkFromBeforeIconsLearnsItsServerFromSoju(t *testing.T) {
	for name, outdated := range map[string]bool{"supported": false, "older than imports need": true} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
				Outdated:  outdated,
				Accounts:  map[string]string{"silt": "hunter2"},
				Upstreams: []simnet.Upstream{{Name: "BTN", Host: "irc.broadcasthe.net", Port: 6697, TLS: true, Nick: "pip7", State: "connected"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			store := openStore(t)
			before := runWithIcons(t, store, nil)
			old := domain.NetworkConfig{Name: "BTN", Address: server.Addr(), Nick: "pip7", Account: "silt/BTN@blabbrr", Disabled: true, Secrets: domain.NetworkSecrets{AccountPassword: "hunter2"}}
			if _, err := before.bouncer.AddNetwork(ctx, old); err != nil {
				t.Fatal(err)
			}

			fake := newFakeIcons(map[string]icons.Icon{"broadcasthe.net": {PNG: []byte("png"), Hash: "0123456789ab"}})
			after := runWithIcons(t, store, fake)
			fake.waitFor(t, "broadcasthe.net")
			after.waitFor(t, "the network to wear the icon of the server behind soju", func(event domain.Event) bool {
				changed, ok := event.(domain.NetworkChanged)
				return ok && changed.Status.Name == "BTN" && changed.Status.Icon == "0123456789ab"
			})
			saved, err := store.Networks(ctx)
			if err != nil || len(saved) != 1 || saved[0].Config.Upstream != "irc.broadcasthe.net" {
				t.Fatalf("the stored network is %+v (%v), want the server behind soju kept", saved, err)
			}
		})
	}
}

func TestAFailedSiteWaitsLongerEachTimeUpToADay(t *testing.T) {
	for failures, want := range map[int]time.Duration{1: 30 * time.Minute, 2: time.Hour, 3: 2 * time.Hour, 6: 16 * time.Hour, 7: 24 * time.Hour, 40: 24 * time.Hour} {
		if got := iconRetry(failures); got != want {
			t.Errorf("after %d failures the wait is %v, want %v", failures, got, want)
		}
	}
}

func TestATrackerOnASharedServerWearsTheIconOfItsOwnWebsiteOrTheOneYouGive(t *testing.T) {
	ctx := t.Context()
	fake := newFakeIcons(map[string]icons.Icon{
		"hdbits.org":      {PNG: []byte("hdb"), Hash: "aaaaaaaaaaaa"},
		"redacted.sh":     {PNG: []byte("red"), Hash: "bbbbbbbbbbbb"},
		"p2p-network.net": {PNG: []byte("irc"), Hash: "cccccccccccc"},
	})
	guess := func(name, server string) string {
		if name == "HDB" && server == "irc.p2p-network.net" {
			return "hdbits.org"
		}
		return ""
	}
	started := runWith(t, openStore(t), Options{Icons: fake, Websites: guess})
	hdb, err := started.bouncer.AddNetwork(ctx, quietNetwork("HDB", "irc.p2p-network.net"))
	if err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "HDB to wear the icon of hdbits.org", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == hdb.ID && changed.Status.Icon == "aaaaaaaaaaaa"
	})
	other, err := started.bouncer.AddNetwork(ctx, quietNetwork("mine", "irc.p2p-network.net"))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := started.bouncer.NetworkSettings(ctx, other.ID)
	if err != nil || settings.GuessedWebsite != "" || other.Icon != "" {
		t.Fatalf("a network blabbrr cannot place on a shared server reads %+v, %+v (%v), want no website and no icon", settings, other, err)
	}
	if _, err := started.bouncer.EditNetwork(ctx, other.ID, NetworkEdit{Address: settings.Address, Nick: settings.Nick, Website: "redacted.sh"}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the network to wear the icon of the website it was given", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == other.ID && changed.Status.Icon == "bbbbbbbbbbbb"
	})
	if fake.asked("p2p-network.net") != 0 {
		t.Errorf("blabbrr fetched the icon of the shared IRC network, want only the trackers' own websites")
	}
}

func TestANetworkAddedByHandWearsTheIconOfTheWebsiteInTheCatalog(t *testing.T) {
	ctx := t.Context()
	mark := icons.Icon{PNG: []byte("ab"), Hash: "dddddddddddd"}
	fake := newFakeIcons(map[string]icons.Icon{"animebytes.tv": mark})
	started := runWith(t, openStore(t), Options{Icons: fake, Websites: presets.Website})
	custom, err := presets.Find(presets.CustomID)
	if err != nil {
		t.Fatal(err)
	}
	custom.Address = "irc.animefriends.moe:6697"
	for _, typed := range []string{"", "My chat"} {
		config, err := custom.Plan(presets.Setup{Name: typed, Values: map[string]string{presets.FieldNick: "reader"}})
		if err != nil {
			t.Fatal(err)
		}
		if config.Website != "" {
			t.Fatalf("a network added by hand starts with the website %q, want none", config.Website)
		}
		config.Disabled = true
		added, err := started.bouncer.AddNetwork(ctx, config)
		if err != nil {
			t.Fatal(err)
		}
		if added.Icon == mark.Hash {
			continue
		}
		started.waitFor(t, "the network added by hand to wear its icon", func(event domain.Event) bool {
			changed, ok := event.(domain.NetworkChanged)
			return ok && changed.Status.ID == added.ID && changed.Status.Icon == mark.Hash
		})
	}
}

func TestASojuNetworkWaitsForItsServerBeforeItLooksForAnIcon(t *testing.T) {
	fake := newFakeIcons(nil)
	started := runWith(t, openStore(t), Options{Icons: fake, Websites: func(_, server string) string { return server }})
	behind := domain.NetworkConfig{Name: "BTN", Address: "soju.example.org:6697", Nick: "me", Account: "silt/BTN@blabbrr", Disabled: true, Secrets: domain.NetworkSecrets{AccountPassword: "hunter2"}}
	network, err := started.bouncer.AddNetwork(t.Context(), behind)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := started.bouncer.NetworkSettings(t.Context(), network.ID)
	if err != nil || settings.GuessedWebsite != "" {
		t.Fatalf("a network behind soju guesses %q (%v) before soju names its server, want nothing", settings.GuessedWebsite, err)
	}
	if site, due := started.bouncer.dueSite(time.Now()); due {
		t.Errorf("%s is due, want no icon looked for until soju names the server", site)
	}
}
