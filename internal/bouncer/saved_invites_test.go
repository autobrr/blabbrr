package bouncer

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/presets"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func startPTPChat(t *testing.T) chat {
	t.Helper()
	preset, err := presets.Find("ptp")
	if err != nil {
		t.Fatal(err)
	}
	return startChatWith(t, simnet.Options{}, Options{InviteEditor: func(c domain.NetworkConfig) domain.NetworkConfig {
		local := c.Address
		c.Address = preset.Address
		view := presets.InviteEditor(c)
		view.Address = local
		return view
	}})
}

func TestSplitSavedInviteWithoutRetypingTheKey(t *testing.T) {
	started := startPTPChat(t)
	ctx, b := t.Context(), started.bouncer
	config := domain.NetworkConfig{Name: "PTP", Address: started.server.Addr(), Nick: "reader", Disabled: true}
	row := config.AddPrivateInvite("Hummingbird eNtEr reader disposable-key #passthepopcorn,#ptp-announce", false)
	status, err := b.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := b.NetworkSettings(ctx, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "Hummingbird eNtEr reader ${secret:irc_key} "
	if len(settings.Invites) != 1 || settings.Invites[0].Template != prefix+"#passthepopcorn,#ptp-announce" {
		t.Fatal("expected one editable invite with the key hidden")
	}
	edit := NetworkEdit{Nick: config.Nick, Address: config.Address, InviteRevision: settings.InviteRevision,
		InviteBase: []string{row.ID}, Invites: []InviteEdit{
			{ID: row.ID, Text: new(prefix + "#passthepopcorn")},
			{Text: new(prefix + "#ptp-announce")},
		}}
	if _, err := b.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	settings, err = b.NetworkSettings(ctx, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Invites) != 2 || len(settings.InviteSecrets) != 1 || settings.InviteSecrets[0].State != domain.SecretSaved ||
		!slices.Equal(settings.InviteSecrets[0].UsedBy, []string{settings.Invites[0].ID, settings.Invites[1].ID}) {
		t.Fatal("both commands should share one key when reopened")
	}
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Hummingbird eNtEr reader disposable-key #passthepopcorn", "Hummingbird eNtEr reader disposable-key #ptp-announce"}
	if lines, problems := networks[1].Config.InviteLines(false); len(problems) != 0 || !slices.Equal(lines, want) {
		t.Fatal("both messages should still use the original key")
	}
}

func TestEditSavedInvitesWithoutRetypingTheKey(t *testing.T) {
	started := startPTPChat(t)
	ctx, b := t.Context(), started.bouncer
	config := domain.NetworkConfig{Name: "PTP", Address: started.server.Addr(), Nick: "reader", Disabled: true}
	chat := config.AddPrivateInvite("Hummingbird ENTER reader disposable-key #passthepopcorn", false)
	announce := config.AddPrivateInvite("Hummingbird ENTER reader disposable-key #ptp-announce", false)
	custom := config.AddPrivateInvite("Other invite disposable-private", false)
	pending := config.AddPrivateInvite("Hummingbird ENTER reader disposable-once #ptp-announce", true)
	status, err := b.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := b.NetworkSettings(ctx, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(settings)
	if err != nil || strings.Contains(string(raw), "disposable-") {
		t.Fatal("network settings exposed an invite secret")
	}
	rows := settings.Invites
	if len(rows) != 4 || rows[0].Template != "Hummingbird ENTER reader ${secret:irc_key} #passthepopcorn" ||
		rows[1].Template != "Hummingbird ENTER reader ${secret:irc_key} #ptp-announce" ||
		rows[2].Template != "" || rows[3].Template != "" || !rows[3].Once {
		t.Fatal("want templates for chat and announcements, with custom and one-time commands kept private")
	}
	if len(settings.InviteSecrets) != 1 || settings.InviteSecrets[0].State != domain.SecretSaved ||
		!slices.Equal(settings.InviteSecrets[0].UsedBy, []string{chat.ID, announce.ID}) {
		t.Fatal("want one saved key shared by both recognized commands")
	}
	edit := NetworkEdit{Nick: config.Nick, Address: config.Address, Website: "example.org",
		InviteRevision: settings.InviteRevision, InviteBase: []string{chat.ID, announce.ID, custom.ID, pending.ID},
		Invites: []InviteEdit{{ID: chat.ID, Text: &rows[0].Template}, {ID: announce.ID, Text: &rows[1].Template}, {ID: custom.ID}, {ID: pending.ID}},
	}
	saved := func() domain.NetworkConfig {
		t.Helper()
		networks, err := b.store.Networks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return networks[1].Config
	}
	if _, err := b.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	if got := saved(); got.Website != edit.Website || !slices.Equal(got.Invites, config.Invites) || !got.Secrets.Equal(config.Secrets) || got.InviteRevision != config.InviteRevision {
		t.Fatal("an unrelated edit rewrote the original commands")
	}
	changed := edit
	changed.Invites = slices.Clone(edit.Invites)
	changed.Invites[0].Text = new("Other ENTER reader ${secret:irc_key} #other")
	if _, err := b.EditNetwork(ctx, status.ID, changed); !errors.Is(err, ErrInvalid) {
		t.Fatal("changing the bot must require entering the recognized key")
	}
	changed.Invites[0].Text = new("Hummingbird ENTER reader ${secret:irc_key} #other")
	if _, err := b.EditNetwork(ctx, status.ID, changed); err != nil {
		t.Fatal(err)
	}
	stored := saved()
	want := []string{"Hummingbird ENTER reader disposable-key #other", "Hummingbird ENTER reader disposable-key #ptp-announce", "Other invite disposable-private"}
	if lines, problems := stored.InviteLines(false); len(problems) != 0 || !slices.Equal(lines, want) || len(stored.Secrets.Commands) != 2 {
		t.Fatal("editing the channel should reuse the hidden key and leave every other message intact")
	}
	if _, err := b.EditNetwork(ctx, status.ID, edit); !errors.Is(err, ErrInvalid) {
		t.Fatal("a stale editor could undo the new template")
	}
	settings, err = b.NetworkSettings(ctx, status.ID)
	if err != nil || len(settings.Invites) != 4 || settings.Invites[1].ID != announce.ID {
		t.Fatal("saving the template changed the untouched rows")
	}
	added := NetworkEdit{Nick: config.Nick, Address: config.Address, InviteRevision: settings.InviteRevision,
		Invites: []InviteEdit{{ID: settings.Invites[0].ID}, {Text: new("Other enter ${secret:irc_key}")}}}
	if _, err := b.EditNetwork(ctx, status.ID, added); !errors.Is(err, ErrInvalid) {
		t.Fatal("a new command must not send the saved key to another bot")
	}
	edit = NetworkEdit{Nick: config.Nick, Address: config.Address, InviteRevision: settings.InviteRevision,
		InviteSecrets: map[string]*string{"irc_key": new("disposable-next")}}
	if _, err := b.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	got := saved()
	want[0], want[1] = "Hummingbird ENTER reader disposable-next #other", "Hummingbird ENTER reader disposable-next #ptp-announce"
	if lines, problems := got.InviteLines(false); len(problems) != 0 || !slices.Equal(lines, want) || len(got.Secrets.Commands) != 2 {
		t.Fatal("the key change must affect only the two recognized commands, in order")
	}
	if lines, problems := got.InviteLines(true); len(problems) != 0 || !slices.Equal(lines, []string{config.Secrets.Commands[pending.ID]}) {
		t.Fatal("the pending command changed")
	}
	if _, err := b.EditNetwork(ctx, status.ID, edit); !errors.Is(err, ErrInvalid) {
		t.Fatal("a stale editor could replace the new key")
	}
	added.InviteRevision = got.InviteRevision
	added.InviteSecrets = map[string]*string{"irc_key": new("disposable-reentered")}
	if _, err := b.EditNetwork(ctx, status.ID, added); err != nil {
		t.Fatalf("adding a new bot with an explicit key: %v", err)
	}
}

func TestRepairInviteWithUnchangedUnreadableOnConnect(t *testing.T) {
	started := startChat(t)
	ctx, b := t.Context(), started.bouncer
	config := domain.NetworkConfig{Name: "other", Address: started.server.Addr(), Nick: "reader", Disabled: true}
	config.AddInvite("Gate enter ${secret:irc_key}", false)
	config.OnConnect = domain.ConnectPlan{Revision: "original", Enabled: true,
		Rows: []domain.ConnectRow{{ID: "row", Template: "/msg Bot hi ${secret:bot_key}"}}}
	config.Secrets.Unreadable = []domain.SecretField{domain.InviteSecretField("irc_key"), domain.ConnectField("bot_key")}
	status, err := b.AddNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	edit := NetworkEdit{Nick: config.Nick, Address: config.Address,
		InviteSecrets: map[string]*string{"irc_key": new("disposable-repaired")},
		OnConnect:     &ConnectEdit{Revision: "original", Enabled: true, Rows: []ConnectRowEdit{{ID: "row"}}}}
	if _, err := b.EditNetwork(ctx, status.ID, edit); err != nil {
		t.Fatal(err)
	}
	settings, err := b.NetworkSettings(ctx, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if settings.OnConnect.Revision != "original" || settings.OnConnect.Secrets["bot_key"] != domain.SecretUnreadable ||
		len(settings.InviteSecrets) != 1 || settings.InviteSecrets[0].State != domain.SecretSaved {
		t.Fatal("the invite key should be repaired without changing the On connect list or its key")
	}
}
