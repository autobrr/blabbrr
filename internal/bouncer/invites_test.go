package bouncer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestInviteTemplatesShareASecretThatOnlyTheBotSees(t *testing.T) {
	var mu guard.Mutex
	var heard []string
	started := startChatOn(t, simnet.Options{InviteBot: "Gate", InviteKey: "unused", Registration: func(command string, params []string) {
		if command == "PRIVMSG" && len(params) == 2 {
			mu.Lock()
			heard = append(heard, params[0]+" "+params[1])
			mu.Unlock()
		}
	}})
	ctx := t.Context()
	id := started.bufferNamed(t, "#lounge").Network
	base := NetworkEdit{Address: started.server.Addr(), Nick: "reader"}
	sentAfter := func(edit NetworkEdit, want ...string) NetworkSettings {
		t.Helper()
		mu.Lock()
		heard = nil
		mu.Unlock()
		if _, err := started.bouncer.EditNetwork(ctx, id, edit); err != nil {
			t.Fatal(err)
		}
		started.waitFor(t, "ready after the edit", func(event domain.Event) bool {
			changed, ok := event.(domain.NetworkChanged)
			return ok && changed.Status.Phase == domain.PhaseReady && changed.Status.Nick == edit.Nick
		})
		mu.Lock()
		got := slices.Clone(heard)
		mu.Unlock()
		if !slices.Equal(got, want) {
			t.Fatalf("the bot heard %q, want %q", got, want)
		}
		settings, err := started.bouncer.NetworkSettings(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if shown, err := json.Marshal(settings); err != nil || strings.Contains(string(shown), "disposable-") {
			t.Fatalf("the settings a client reads are %s (%v), want no saved value in them", shown, err)
		}
		return settings
	}

	first := base
	first.Invites = []InviteEdit{
		{Text: new("Gate enter #chat reader ${secret:irc_key}")},
		{Text: new("Gate  enter #announce reader ${secret:irc_key}")},
		{Text: new("Odd unlock disposable-whole")},
	}
	first.InviteSecrets = map[string]*string{"irc_key": new("disposable-key")}
	settings := sentAfter(first, "Gate enter #chat reader disposable-key", "Gate  enter #announce reader disposable-key", "Odd unlock disposable-whole")
	if len(settings.Invites) != 3 || settings.Invites[0].Template != "Gate enter #chat reader ${secret:irc_key}" || settings.Invites[2].Template != "" || settings.Invites[2].State != domain.SecretSaved {
		t.Fatalf("the settings list the commands %+v, want two templates and a saved whole command", settings.Invites)
	}
	chat, announce, whole := settings.Invites[0].ID, settings.Invites[1].ID, settings.Invites[2].ID
	if len(settings.InviteSecrets) != 1 || settings.InviteSecrets[0].Name != "irc_key" || settings.InviteSecrets[0].State != domain.SecretSaved || !slices.Equal(settings.InviteSecrets[0].UsedBy, []string{chat, announce}) {
		t.Fatalf("the settings list the values %+v, want the one key that both templates use", settings.InviteSecrets)
	}

	renamed := base
	renamed.Nick = "renamed"
	renamed.Invites = []InviteEdit{{ID: chat, Text: new(settings.Invites[0].Template)}, {ID: announce, Text: new(settings.Invites[1].Template)}, {ID: whole}}
	settings = sentAfter(renamed, "Gate enter #chat reader disposable-key", "Gate  enter #announce reader disposable-key", "Odd unlock disposable-whole")
	if settings.Invites[0].ID != chat || settings.Invites[2].ID != whole {
		t.Fatalf("an edit of the nick renumbered the commands to %+v", settings.Invites)
	}

	older := base
	older.Nick = "older"
	sentAfter(older, "Gate enter #chat reader disposable-key", "Gate  enter #announce reader disposable-key", "Odd unlock disposable-whole")

	replaced := base
	replaced.InviteSecrets = map[string]*string{"irc_key": new("disposable-next")}
	sentAfter(replaced, "Gate enter #chat reader disposable-next", "Gate  enter #announce reader disposable-next", "Odd unlock disposable-whole")

	networks, err := started.bouncer.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if lines, _ := networks[0].Config.InviteLines(false); len(lines) != 3 || lines[0] != "Gate enter #chat reader disposable-next" {
		t.Fatalf("after a restart the network would send %q, want the replaced key", lines)
	}

	removed := base
	removed.Nick = "keyless"
	removed.InviteSecrets = map[string]*string{"irc_key": nil}
	settings = sentAfter(removed, "Odd unlock disposable-whole")
	if len(settings.Invites) != 3 || len(settings.InviteSecrets) != 1 || settings.InviteSecrets[0].State != domain.SecretNone || len(settings.InviteSecrets[0].UsedBy) != 2 {
		t.Fatalf("after removing the key the settings read %+v and %+v, want both templates kept and named as still needing it", settings.Invites, settings.InviteSecrets)
	}

	lines, _, err := started.reader.Since(ctx, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	problems := 0
	for _, line := range lines {
		if strings.Contains(line.Text, "disposable-") {
			t.Fatalf("the history holds %q, want no saved value in a message", line.Text)
		}
		if line.Kind == domain.KindError && strings.Contains(line.Text, "was not sent: the value of irc_key is missing") {
			problems++
		}
	}
	if problems != 2 {
		t.Fatalf("the server buffer explains %d unsent commands, want both templates named", problems)
	}

	for _, bad := range []NetworkEdit{
		{Address: base.Address, Nick: "keyless", InviteSecrets: map[string]*string{"IRC KEY": new("x")}},
		{Address: base.Address, Nick: "keyless", Invites: []InviteEdit{{ID: "c99"}}},
		{Address: base.Address, Nick: "keyless", Invites: []InviteEdit{{Text: new("${secret:irc_key} enter")}}},
		{Address: base.Address, Nick: "keyless", Invites: []InviteEdit{{Text: new("Gate enter ${secret:Bad Name}")}}},
	} {
		if _, err := started.bouncer.EditNetwork(ctx, id, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("the edit %+v gave %v, want a refusal", bad, err)
		}
	}
	after, err := started.bouncer.NetworkSettings(ctx, id)
	if err != nil || len(after.Invites) != 3 {
		t.Fatalf("a refused edit left %+v (%v), want the saved commands untouched", after.Invites, err)
	}

	cleared := base
	cleared.Nick = "cleared"
	cleared.Invites = []InviteEdit{}
	if settings = sentAfter(cleared); len(settings.Invites) != 0 || len(settings.InviteSecrets) != 0 {
		t.Fatalf("after removing every command the settings read %+v and %+v", settings.Invites, settings.InviteSecrets)
	}
	networks, err = started.bouncer.store.Networks(ctx)
	if err != nil || len(networks[0].Config.Secrets.Fields()) != 0 {
		t.Fatalf("the store still keeps %d values of removed commands (%v)", len(networks[0].Config.Secrets.Fields()), err)
	}
}

func TestInsertingAnInvitePreservesTheHiddenCommandAndItsIdentity(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	id := started.bufferNamed(t, "#lounge").Network
	if _, err := started.bouncer.SetConnected(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	edit := NetworkEdit{Address: started.server.Addr(), Nick: "reader", Invites: []InviteEdit{{Text: new("Gate saved disposable-original")}}}
	if _, err := started.bouncer.EditNetwork(ctx, id, edit); err != nil {
		t.Fatal(err)
	}
	saved, err := started.bouncer.NetworkSettings(ctx, id)
	if err != nil || len(saved.Invites) != 1 {
		t.Fatalf("read saved command: %v", err)
	}
	keep := InviteEdit{ID: saved.Invites[0].ID}
	edit.Invites = []InviteEdit{{Text: new("Gate first disposable-new")}, keep}
	if _, err := started.bouncer.EditNetwork(ctx, id, edit); err != nil {
		t.Fatal(err)
	}
	settings, err := started.bouncer.NetworkSettings(ctx, id)
	if err != nil || len(settings.Invites) != 2 || settings.Invites[0].ID == keep.ID || settings.Invites[1].ID != keep.ID {
		t.Fatalf("wanted independent commands and a stable ID for the retained one: %v", err)
	}
	networks, err := started.bouncer.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Gate first disposable-new", "Gate saved disposable-original"}
	if lines, problems := networks[0].Config.InviteLines(false); !slices.Equal(lines, want) || len(problems) != 0 {
		t.Fatal("the commands would be sent with different content or in the wrong order")
	}
}

func TestANetworkWithAnUnreadablePasswordWaitsForAReplacement(t *testing.T) {
	ctx := t.Context()
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{Accounts: map[string]string{"reader": "disposable-account"}, Channels: []simnet.ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "chat.db")
	first, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.SaveNetwork(ctx, domain.NetworkConfig{Name: "simnet", Address: server.Addr(), Nick: "reader", Account: "reader",
		Channels: []domain.ChannelConfig{{Name: "#lounge"}}, Secrets: domain.NetworkSecrets{AccountPassword: "disposable-account"}}); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other.key")
	if _, err := encryption.CreateKeyFile(other); err != nil {
		t.Fatal(err)
	}
	store, err := history.OpenWith(ctx, path, history.Options{KeyFile: other})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
	b := New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
	runCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = b.Run(runCtx)
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})
	snapshot, events, err := b.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(events.Close)
	started := chat{bouncer: b, server: server, reader: store.Reader(), events: events}
	status := snapshot.Networks[0]
	if status.Phase != domain.PhaseStopped || !strings.Contains(status.Detail, "the account password") || !strings.Contains(status.Detail, "encryption key") {
		t.Fatalf("with an unreadable password the network is %+v, want it stopped and the password named", status)
	}
	settings, err := b.NetworkSettings(ctx, status.ID)
	if err != nil || settings.AccountPasswordState != domain.SecretUnreadable || !settings.HasAccountPassword {
		t.Fatalf("the settings read %+v (%v), want the account password reported unreadable", settings, err)
	}
	if _, err := b.EditNetwork(ctx, status.ID, NetworkEdit{Address: server.Addr(), Nick: "reader", Account: "reader", Website: "example.org"}); err != nil {
		t.Fatal(err)
	}
	if kept, err := b.NetworkSettings(ctx, status.ID); err != nil || kept.AccountPasswordState != domain.SecretUnreadable {
		t.Fatalf("an unrelated edit left the password %q (%v), want it kept as it was", kept.AccountPasswordState, err)
	}
	if _, err := b.EditNetwork(ctx, status.ID, NetworkEdit{Address: server.Addr(), Nick: "reader", Account: "reader", AccountPassword: new("disposable-account")}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "ready with the replaced password", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady
	})
	if replaced, err := b.NetworkSettings(ctx, status.ID); err != nil || replaced.AccountPasswordState != domain.SecretSaved {
		t.Fatalf("after the replacement the password is %q (%v), want saved", replaced.AccountPasswordState, err)
	}
}
