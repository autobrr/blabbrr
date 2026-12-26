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
	base.InviteRevision = settings.InviteRevision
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
	updated := sentAfter(replaced, "Gate enter #chat reader disposable-next", "Gate  enter #announce reader disposable-next", "Odd unlock disposable-whole")
	stale := base
	stale.InviteBase = []string{chat, announce, whole}
	stale.InviteSecrets = map[string]*string{"irc_key": nil}
	if _, err := started.bouncer.EditNetwork(ctx, id, stale); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a stale editor removed the replacement: %v", err)
	}
	base.InviteRevision = updated.InviteRevision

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
	base.InviteRevision = settings.InviteRevision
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
		bad.InviteRevision = settings.InviteRevision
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

func TestDeletedInviteCannotBeEditedThroughAnOldID(t *testing.T) {
	started := startChat(t)
	b, ctx := started.bouncer, t.Context()
	id := started.bufferNamed(t, "#lounge").Network
	if _, err := b.SetConnected(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	edit := NetworkEdit{Address: started.server.Addr(), Nick: "reader"}
	save := func(rows ...InviteEdit) []InviteSetting {
		t.Helper()
		edit.Invites = rows
		if _, err := b.EditNetwork(ctx, id, edit); err != nil {
			t.Fatal(err)
		}
		view, err := b.NetworkSettings(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return view.Invites
	}
	initial := save(InviteEdit{Text: new("Gate first")}, InviteEdit{Text: new("Gate second")})
	keep := InviteEdit{ID: initial[0].ID}
	save(keep)
	replacement := save(keep, InviteEdit{Text: new("Gate successor")})
	if replacement[1].ID == initial[1].ID {
		t.Error("the replacement reused the ID of the deleted command")
	}
	edit.InviteBase = []string{keep.ID, initial[1].ID}
	edit.Invites = []InviteEdit{keep}
	if _, err := b.EditNetwork(ctx, id, edit); !errors.Is(err, ErrInvalid) {
		t.Errorf("stale removal returned %v", err)
	}
	edit.InviteBase = nil
	edit.Invites = []InviteEdit{keep, {ID: initial[1].ID, Text: new("Gate stale")}}
	if _, err := b.EditNetwork(ctx, id, edit); !errors.Is(err, ErrInvalid) {
		t.Errorf("stale edit returned %v", err)
	}
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if lines, _ := networks[0].Config.InviteLines(false); !slices.Equal(lines, []string{"Gate first", "Gate successor"}) {
		t.Error("the saved successor did not survive the stale edit")
	}
}

func TestOneTimeCompletionAndKeyReplacementStayInOrder(t *testing.T) {
	b, sink, _ := queuedChat(t, operationQueue)
	ctx := t.Context()
	config := domain.NetworkConfig{Name: "other", Address: "127.0.0.1:1", Nick: "reader", Disabled: true}
	config.Secrets.Put(domain.InviteSecretField("key"), "disposable-before")
	regular := config.AddInvite("Gate enter ${secret:key}", false)
	sent := config.AddInvite("Gate link ${secret:key}", true)
	retry := config.AddInvite("Gate verify ${secret:key}", true)
	network, err := b.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	sink.id = network.ID
	if !sink.beginOnce() || sink.beginOnce() {
		t.Fatal("expected exactly one sender for the pending commands")
	}
	edit := NetworkEdit{Address: config.Address, Nick: config.Nick, InviteSecrets: map[string]*string{"key": new("disposable-after")}}
	if _, err := b.EditNetwork(ctx, network.ID, edit); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the edit replaced a key while the previous connection was sending: %v", err)
	}
	if _, err := b.SetConnected(ctx, network.ID, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a successor started before pending commands were recorded: %v", err)
	}
	if err := b.RemoveNetwork(ctx, network.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the connection was removed mid-send: %v", err)
	}
	sink.onceSent([]string{sent.ID})
	if _, err := b.EditNetwork(ctx, network.ID, edit); err != nil {
		t.Fatal(err)
	}
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := networks[1].Config
	if !slices.Equal(saved.Invites, []domain.InviteCommand{regular, retry}) {
		t.Error("the completion must forget only the successful command")
	}
	if lines, problems := saved.InviteLines(true); !slices.Equal(lines, []string{"Gate verify disposable-after"}) || len(problems) != 0 {
		t.Error("a completed command would be replayed with the new key")
	}
}

func TestPendingInvitesStayEditableUntilSent(t *testing.T) {
	started := startChat(t)
	b, ctx := started.bouncer, t.Context()
	config := domain.NetworkConfig{Name: "other", Address: started.server.Addr(), Nick: "reader", Disabled: true}
	config.AddInvite("Gate enter ${secret:irc_key}", false)
	config.AddInvite("Gate link ${secret:irc_key}", true)
	config.AddInvite("Gate disposable-whole", true)
	config.Secrets.Put(domain.InviteSecretField("irc_key"), "disposable-pass")
	status, err := b.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	id := status.ID
	settings, err := b.NetworkSettings(ctx, id)
	if err != nil || len(settings.Invites) != 3 || len(settings.InviteSecrets) != 1 {
		t.Fatalf("got %d commands and %d values, want all three commands and one shared value: %v", len(settings.Invites), len(settings.InviteSecrets), err)
	}
	rows := settings.Invites
	data, err := json.Marshal(settings)
	if err != nil || strings.Contains(string(data), "disposable-") || strings.Count(string(data), `"once":true`) != 2 || !slices.Equal(settings.InviteSecrets[0].UsedBy, []string{rows[0].ID, rows[1].ID}) {
		t.Fatal("wanted only safe templates, both one-time markers and both uses of the same key")
	}
	edit := NetworkEdit{Address: started.server.Addr(), Nick: "reader",
		Invites:       []InviteEdit{{ID: rows[0].ID}, {ID: rows[1].ID}, {ID: rows[2].ID, Text: new("Gate replacement")}},
		InviteSecrets: map[string]*string{"irc_key": new("disposable-repaired")},
	}
	if _, err := b.EditNetwork(ctx, id, edit); err != nil {
		t.Fatal(err)
	}
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if lines, problems := networks[1].Config.InviteLines(true); !slices.Equal(lines, []string{"Gate link disposable-repaired", "Gate replacement"}) || len(problems) != 0 {
		t.Fatal("the pending commands did not keep their one-time behavior")
	}
	edit.Invites, edit.InviteSecrets = edit.Invites[:1], nil
	edit.InviteRevision = networks[1].Config.InviteRevision
	edit.InviteBase = []string{rows[0].ID, rows[1].ID, rows[2].ID}
	if _, err := b.EditNetwork(ctx, id, edit); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the old editor could remove the replaced one-time command: %v", err)
	}
	edit.InviteBase[2] = networks[1].Config.Invites[2].ID
	if _, err := b.EditNetwork(ctx, id, edit); err != nil {
		t.Fatal(err)
	}
	networks, err = b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := networks[1].Config
	if len(c.Invites) != 1 || c.Invites[0].Once || len(c.Secrets.Commands) != 0 || c.Secrets.InviteSecrets["irc_key"] != "disposable-repaired" {
		t.Fatal("removing the pending commands should leave only the regular command and its key")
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
		Channels: []domain.ChannelConfig{{Name: "#lounge"}, {Name: "#legacy"}}, Secrets: domain.NetworkSecrets{AccountPassword: "disposable-account", ChannelKeys: map[string]string{"#lounge": "disposable-key", "#LEGACY": "disposable-mixed"}}}); err != nil {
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
	if err := b.partChannels(ctx, status.ID, []string{"#Legacy"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if saved, err := store.Networks(ctx); err != nil || !saved[0].Config.Secrets.Readable(domain.ChannelKeyField("#LEGACY")) ||
		saved[0].Config.Secrets.Readable(domain.ChannelKeyField("#lounge")) {
		t.Fatalf("part did not remove only the unreadable alias: %v", err)
	}
	if err := b.rememberKey(ctx, status.ID, "#LOUNGE", ""); err != nil {
		t.Fatal(err)
	}
	networks, err := store.Networks(ctx)
	if err != nil || !networks[0].Config.Secrets.Readable(domain.ChannelKeyField("#lounge")) {
		t.Fatalf("the removed channel key is still stored as unreadable: %v", err)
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
