package presets

import (
	"encoding/json/v2"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func filled(preset Preset) map[string]string {
	values := map[string]string{}
	for _, field := range preset.Fields {
		if field.Required {
			values[field.Name] = "value-for-" + field.Name
			if len(field.Fill) > 0 {
				values[field.Name] = "Bot value-for-" + field.Name
			}
		}
	}
	if preset.field(FieldAnnounceInvite).Default != "" {
		values[FieldAnnounceInvite] = "Bot value-for-" + FieldAnnounceInvite
	}
	values[FieldNick] = "reader"
	return values
}

func TestEveryPresetPlansItsNetworkFromTheRequiredFieldsAlone(t *testing.T) {
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Presets) < 100 {
		t.Fatalf("the catalog holds %d presets, so the generated file is missing or cut short", len(catalog.Presets))
	}
	for _, preset := range catalog.Presets {
		config, err := preset.Plan(Setup{Values: filled(preset), JoinAnnounce: true})
		if err != nil {
			t.Errorf("%s: %v", preset.ID, err)
			continue
		}
		if config.Address != preset.Address || config.TLS != preset.TLS || config.Nick != "reader" || config.Name != preset.Name {
			t.Errorf("%s: planned %s tls=%v as %q, want the preset's %s tls=%v", preset.ID, config.Address, config.TLS, config.Nick, preset.Address, preset.TLS)
		}
		if len(config.Channels) != len(preset.Announce) || len(preset.Announce) == 0 {
			t.Errorf("%s: planned %d channels for %d announce channels", preset.ID, len(config.Channels), len(preset.Announce))
		}
		for _, channel := range config.Channels {
			if !channel.Muted {
				t.Errorf("%s: the announce channel %s is not muted, so its bot would fill the unread counts", preset.ID, channel.Name)
			}
		}
		for _, field := range preset.Fields {
			if !field.Required {
				continue
			}
			missing := filled(preset)
			delete(missing, field.Name)
			if _, err := preset.Plan(Setup{Values: missing}); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: a setup without %s gave %v, want a refusal", preset.ID, field.Name, err)
			}
		}
	}
}

func TestInviteCommandGoesOutOncePerAnnounceChannelWithTheUsersOwnValues(t *testing.T) {
	preset, err := Find("animebytes")
	if err != nil {
		t.Fatal(err)
	}
	template := preset.field(FieldInviteCommand).Default
	values := filled(preset)

	values[FieldInviteCommand] = template
	if _, err := preset.Plan(Setup{Values: values, JoinAnnounce: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the untouched example %q gave %v, want a refusal: it would send USERNAME to the bot", template, err)
	}

	values[FieldInviteCommand] = strings.NewReplacer("USERNAME", "reader", "IRCKEY", "s3cret").Replace(template)
	config, err := preset.Plan(Setup{Values: values, JoinAnnounce: true, Channels: []string{"#lounge"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Satsuki enter #lounge reader s3cret", "Satsuki enter #announce reader s3cret"}
	if got := sent(config, false); !slices.Equal(got, want) {
		t.Fatalf("planned the invite commands %q, want %q", got, want)
	}
	for _, invite := range config.Invites {
		if invite.Template != "" {
			t.Fatalf("a command typed whole is stored as the template %q, want all of it kept secret", invite.Template)
		}
	}

	values[FieldInviteCommand] = strings.NewReplacer("USERNAME", "reader", "IRCKEY", "${secret:irc_key}").Replace(template)
	if _, err := preset.Plan(Setup{Values: values, JoinAnnounce: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a template without the value of its key gave %v, want a refusal", err)
	}
	config, err = preset.Plan(Setup{Values: values, Secrets: map[string]string{"irc_key": "s3cret", "unused": "x"}, JoinAnnounce: true, Channels: []string{"#lounge"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := sent(config, false); !slices.Equal(got, want) {
		t.Fatalf("the templates send %q, want %q", got, want)
	}
	if len(config.Secrets.InviteSecrets) != 1 || config.Secrets.InviteSecrets["irc_key"] != "s3cret" || len(config.Secrets.Commands) != 0 {
		t.Fatalf("the plan keeps %d values and %d whole commands, want the one key that both commands share", len(config.Secrets.InviteSecrets), len(config.Secrets.Commands))
	}
	for _, invite := range config.Invites {
		if strings.Contains(invite.Template, "s3cret") || !strings.Contains(invite.Template, "${secret:irc_key}") {
			t.Fatalf("the stored template is %q, want it to name the key and not hold it", invite.Template)
		}
	}
}

func sent(config domain.NetworkConfig, once bool) []string {
	lines, _ := config.InviteLines(once)
	return lines
}

func TestChannelsAreCheckedAndNeverJoinedTwice(t *testing.T) {
	preset, err := Find("animebytes")
	if err != nil {
		t.Fatal(err)
	}
	values := filled(preset)
	config, err := preset.Plan(Setup{Values: values, JoinAnnounce: true, Channels: []string{"#Lounge", " #lounge ", "", "#ANNOUNCE"}})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(config.Channels))
	for index, channel := range config.Channels {
		names[index] = channel.Name
	}
	if !slices.Equal(names, []string{"#Lounge", "#ANNOUNCE"}) {
		t.Fatalf("planned the channels %q, want each channel once", names)
	}
	if config.Channels[1].Muted {
		t.Fatal("a channel that the user asked for by name came out muted")
	}
	if _, err := preset.Plan(Setup{Values: values, Channels: []string{"lounge"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a channel without # gave %v, want a refusal", err)
	}
	if empty, err := preset.Plan(Setup{Values: values}); err != nil || len(empty.Channels) != 0 {
		t.Fatalf("a setup that joins nothing planned %d channels (%v)", len(empty.Channels), err)
	}
}

func TestAChannelPasswordReachesEveryPlannedChannel(t *testing.T) {
	preset, err := Find("0dayfiles")
	if err != nil {
		t.Fatal(err)
	}
	values := filled(preset)
	values[FieldChannelKey] = "open-sesame"
	config, err := preset.Plan(Setup{Values: values, JoinAnnounce: true})
	if err != nil {
		t.Fatal(err)
	}
	keys := slices.Collect(maps.Keys(config.Secrets.ChannelKeys))
	if len(keys) != len(preset.Announce) || config.Secrets.ChannelKeys[preset.Announce[0]] != "open-sesame" {
		t.Fatalf("planned the channel keys %v, want one for each of %v", config.Secrets.ChannelKeys, preset.Announce)
	}
}

func TestAnUnknownPresetIsRefused(t *testing.T) {
	if _, err := Find("no-such-tracker"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v, want a refusal", err)
	}
	if _, err := (Preset{Name: "bare"}).Plan(Setup{Values: map[string]string{}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a preset with no fields planned a network without a nick: %v", err)
	}
}

func TestAnotherNetworkIsPlannedFromAServerAndANick(t *testing.T) {
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Custom.ID != CustomID || catalog.Custom.Address != "" {
		t.Fatalf("the catalog offers %q at %q for a network that is not in the list, want %q with no server yet", catalog.Custom.ID, catalog.Custom.Address, CustomID)
	}
	if slices.ContainsFunc(catalog.Presets, func(p Preset) bool { return p.ID == CustomID }) {
		t.Fatal("the tracker list holds the entry for another network, so it would show twice")
	}
	custom, err := Find(CustomID)
	if err != nil {
		t.Fatal(err)
	}
	custom.Address = "irc.example.invalid:6697"
	config, err := custom.Plan(Setup{Values: map[string]string{FieldNick: "reader", FieldAccount: "reader", FieldPassword: "secret"}, Channels: []string{"#blabbrr"}})
	if err != nil {
		t.Fatal(err)
	}
	if config.Name != "irc.example.invalid" || config.Address != "irc.example.invalid:6697" || !config.TLS || config.Nick != "reader" {
		t.Errorf("planned %q at %s tls=%v as %q, want the host as the name, the server as given, TLS on", config.Name, config.Address, config.TLS, config.Nick)
	}
	if config.Account != "reader" || config.Secrets.AccountPassword != "secret" || len(config.Channels) != 1 || config.Channels[0].Muted {
		t.Errorf("planned account %q and channels %v, want the account and one channel that is not muted", config.Account, config.Channels)
	}
	for _, address := range []string{"", "irc.example.invalid", ":6697", "irc.example.invalid:", "irc.example.invalid:port", "irc.example.invalid:0", "irc.example.invalid:70000"} {
		custom.Address = address
		if _, err := custom.Plan(Setup{Values: map[string]string{FieldNick: "reader"}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("a setup with the server %q gave %v, want a refusal", address, err)
		}
	}
	custom.Address = "irc.example.invalid:6697"
	named, err := custom.Plan(Setup{Name: "  Friends  ", Values: map[string]string{FieldNick: "reader"}})
	if err != nil || named.Name != "Friends" {
		t.Errorf("a setup named Friends planned %q (%v), want the typed name without the padding", named.Name, err)
	}
	for _, name := range []string{"two\nlines", "two\u2028lines", "two\u2029paragraphs", strings.Repeat("n", 65)} {
		if _, err := custom.Plan(Setup{Name: name, Values: map[string]string{FieldNick: "reader"}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("a setup named %q gave %v, want a refusal", name, err)
		}
	}
	listed, err := Find(catalog.Presets[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, field := range listed.Fields {
		values[field.Name] = "reader"
	}
	if kept, err := listed.Plan(Setup{Name: "Friends", Values: values}); err != nil || kept.Name != listed.Name {
		t.Errorf("a listed tracker set up with a name planned %q (%v), want its own name %q", kept.Name, err, listed.Name)
	}
	if _, err := custom.Plan(Setup{Values: map[string]string{}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a setup without a nick gave %v, want a refusal", err)
	}
}

func TestTheTrackerListSpeaksToAPersonNotToABot(t *testing.T) {
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	for _, preset := range catalog.Presets {
		for _, field := range preset.Fields {
			help := strings.ToLower(field.Help)
			for _, botWord := range []string{"autodl", "autobrr", "group your", "bot nick", "|bot", "_bot"} {
				if strings.Contains(help, botWord) {
					t.Errorf("%s: the help of %s tells a bot what to do: %q", preset.ID, field.Name, field.Help)
				}
			}
		}
	}
}

func TestAnInviteCommandNamesThePartsThatThePersonFillsIn(t *testing.T) {
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	invites := 0
	for _, preset := range catalog.Presets {
		field := preset.field(FieldInviteCommand)
		if field.Name == "" {
			continue
		}
		invites++
		if len(field.Fill) == 0 || !slices.Equal(field.Fill, Placeholders(field.Default)) {
			t.Errorf("%s: the invite command %q asks for %v, want %v", preset.ID, field.Default, field.Fill, Placeholders(field.Default))
		}
	}
	if invites < 20 {
		t.Fatalf("only %d presets have an invite command, so the generated file is cut short", invites)
	}
}

func TestPlaceholdersAreTheCapitalWordsToReplaceEachNamedOnce(t *testing.T) {
	cases := map[string][]string{
		"Voyager autobot USERNAME IRCKEY":            {"USERNAME", "IRCKEY"},
		"LiMEY_ !invite IRCKEY SITEUSERNAME":         {"IRCKEY", "SITEUSERNAME"},
		"OldSchool invite USERNAME PID":              {"USERNAME", "PID"},
		"Bot enter #announce IRCKEY IRCKEY":          {"IRCKEY"},
		"Hummingbird ENTER USERNAME IRCKEY #ptp-ann": {"USERNAME", "IRCKEY"},
		"Millie announce mykey":                      nil,
	}
	for template, want := range cases {
		if got := Placeholders(template); !slices.Equal(got, want) {
			t.Errorf("Placeholders(%q) = %v, want %v", template, got, want)
		}
	}
}

func TestEveryTrackerAMemberCheckedIsInTheListWithItsChatChannelsAndWhoCheckedIt(t *testing.T) {
	var chat map[string]chatEntry
	if err := json.Unmarshal(embeddedChat, &chat); err != nil {
		t.Fatal(err)
	}
	if len(chat) == 0 {
		t.Fatal("no tracker has its chat channels, so the file is empty or cut short")
	}
	for id, entry := range chat {
		preset, err := Find(id)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		if len(entry.Channels) == 0 || slices.ContainsFunc(entry.Channels, func(name string) bool { return !domain.IsChannelName(name) }) {
			t.Errorf("%s: the chat channels %q are missing or not channel names", id, entry.Channels)
		}
		if day, err := time.ParseInLocation(time.DateOnly, entry.Checked, time.Local); err != nil || day.After(time.Now()) {
			t.Errorf("%s: checked on %q, want the day as 2006-01-02, not in the future", id, entry.Checked)
		}
		if page, err := url.Parse(entry.KeyPage); entry.KeyPage != "" && (err != nil || page.Scheme != "https" || page.Host == "") {
			t.Errorf("%s: the key page %q is not an https address", id, entry.KeyPage)
		}
		if strings.TrimSpace(entry.By) == "" {
			t.Errorf("%s: nobody is named as the member who checked it", id)
		}
		for word := range strings.FieldsSeq(entry.Invite) {
			if domain.IsChannelName(word) && !slices.Contains(entry.Channels, word) {
				t.Errorf("%s: the invite %q names %s, which is not one of its chat channels %q", id, entry.Invite, word, entry.Channels)
			}
		}
		if announce := preset.field(FieldAnnounceInvite).Default; entry.Invite != "" && strings.EqualFold(strings.Join(strings.Fields(entry.Invite), " "), strings.Join(strings.Fields(announce), " ")) {
			t.Errorf("%s: the chat invite %q is the announce invite, so it gets the person into the bot feed, not the chat", id, entry.Invite)
		}
		for name := range entry.Help {
			if preset.field(name).Name == "" {
				t.Errorf("%s: the help names the field %q, which the tracker does not ask for", id, name)
			}
		}
		for _, name := range preset.Announce {
			if slices.ContainsFunc(entry.Channels, func(chat string) bool { return domain.Fold(chat) == domain.Fold(name) }) {
				t.Errorf("%s: the chat channels %q hold the announce channel %s", id, entry.Channels, name)
			}
		}
	}
}

func TestATrackerAMemberCheckedAsksForItsChatInviteAndSendsTheAnnounceOneOnlyForTheAnnounceChannels(t *testing.T) {
	preset, err := Find("red")
	if err != nil {
		t.Fatal(err)
	}
	invite, announce := preset.field(FieldInviteCommand), preset.field(FieldAnnounceInvite)
	if !slices.Equal(preset.Chat, []string{"#redacted"}) || preset.Checked == "" {
		t.Fatalf("offers the chat channels %q checked on %q, want #redacted and the day it was checked", preset.Chat, preset.Checked)
	}
	if invite.Default != "Drone enter #redacted USERNAME IRCKEY" || !invite.Required || !invite.Secret || !slices.Equal(invite.Fill, []string{"USERNAME", "IRCKEY"}) {
		t.Fatalf("the invite field is %+v, want the chat invite, required and hidden, with USERNAME and IRCKEY to fill in", invite)
	}
	if announce.Default != "Drone enter #red-announce USERNAME IRCKEY" || announce.Required {
		t.Fatalf("the announce invite field is %+v, want autobrr's command, needed only for the announce channels", announce)
	}
	if !strings.Contains(invite.Help, "#redacted") || !strings.Contains(announce.Help, "announce channels") {
		t.Fatalf("the help reads %q and %q, want it to name the chat channel and the announce channels", invite.Help, announce.Help)
	}

	values := filled(preset)
	values[FieldInviteCommand] = "Drone enter #redacted reader s3cret"
	values[FieldAnnounceInvite] = "Drone enter #red-announce reader s3cret"
	chatOnly, err := preset.Plan(Setup{Values: values, Channels: preset.Chat})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Drone enter #redacted reader s3cret"}; !slices.Equal(sent(chatOnly, false), want) {
		t.Fatalf("without the announce channels it plans %q, want only %q", sent(chatOnly, false), want)
	}
	both, err := preset.Plan(Setup{Values: values, Channels: preset.Chat, JoinAnnounce: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Drone enter #redacted reader s3cret", "Drone enter #red-announce reader s3cret"}; !slices.Equal(sent(both, false), want) {
		t.Fatalf("with the announce channels it plans %q, want %q", sent(both, false), want)
	}

	missing := maps.Clone(values)
	delete(missing, FieldAnnounceInvite)
	if _, err := preset.Plan(Setup{Values: missing, JoinAnnounce: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("joining the announce channels without their invite gave %v, want a refusal", err)
	}
	untouched := maps.Clone(values)
	untouched[FieldAnnounceInvite] = announce.Default
	if _, err := preset.Plan(Setup{Values: untouched, JoinAnnounce: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the untouched announce invite gave %v, want a refusal: it would send IRCKEY to the bot", err)
	}
}

func TestATrackerWhoseChatNeedsNoInviteAsksForNone(t *testing.T) {
	preset, err := Find("seedpool")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(preset.Chat, []string{"#seedpool"}) || preset.field(FieldInviteCommand).Name != "" || preset.field(FieldOnceCommand).Name != "" {
		t.Fatalf("offers %q with the invite field %+v, want #seedpool and no invite", preset.Chat, preset.field(FieldInviteCommand))
	}
}

func TestATrackerThatLinksTheNickOnceAsksForTheLinkWithoutRequiringIt(t *testing.T) {
	preset, err := Find("btn")
	if err != nil {
		t.Fatal(err)
	}
	link := preset.field(FieldOnceCommand)
	if link.Required || !link.Secret || link.Default != "CableGuy IDENTIFY USERNAME IRCKEY" || !slices.Equal(link.Fill, []string{"USERNAME", "IRCKEY"}) {
		t.Fatalf("the link field is %+v, want an optional, hidden CableGuy command with the username and key to fill in", link)
	}
	if preset.field(FieldInviteCommand).Name != "" || !strings.Contains(preset.field(FieldNick).Help, "BTN username") {
		t.Fatalf("the fields are %+v, want no invite sent on every connect and the nick help from the chat map", preset.Fields)
	}
	values := filled(preset)
	config, err := preset.Plan(Setup{Values: values, Channels: preset.Chat})
	if err != nil || len(config.Invites) != 0 {
		t.Fatalf("a returning member got %+v (%v), want nothing sent to CableGuy", config.Secrets, err)
	}
	values[FieldOnceCommand] = "CableGuy IDENTIFY reader k3y"
	config, err = preset.Plan(Setup{Values: values, Channels: preset.Chat})
	if err != nil || !slices.Equal(sent(config, true), []string{"CableGuy IDENTIFY reader k3y"}) || len(sent(config, false)) != 0 {
		t.Fatalf("a new member got %+v (%v), want the link sent once and not on every connect", config.Secrets, err)
	}
	for _, bad := range []string{"CableGuy IDENTIFY reader IRCKEY", "CableGuy", "CableGuy IDENTIFY reader k3y\r\nQUIT"} {
		values[FieldOnceCommand] = bad
		if _, err := preset.Plan(Setup{Values: values}); !errors.Is(err, ErrInvalid) {
			t.Errorf("the link %q gave %v, want a refusal", bad, err)
		}
	}
}

func TestATrackerWithAKeyOnlyForItsChatChannelAsksForThatKeyAndKeepsTheAnnounceKeyApart(t *testing.T) {
	preset, err := Find("hdb")
	if err != nil {
		t.Fatal(err)
	}
	invite, announce := preset.field(FieldInviteCommand), preset.field(FieldAnnounceInvite)
	if !slices.Equal(invite.Fill, []string{"INVITEKEY"}) || !slices.Equal(announce.Fill, []string{"IRCKEY"}) {
		t.Fatalf("the chat invite asks for %v and the announce invite for %v, want two different keys", invite.Fill, announce.Fill)
	}
	if preset.KeyPage != "https://hdbits.org/bot_invite.php" {
		t.Fatalf("points to %q for the keys, want the bot invite page", preset.KeyPage)
	}
	values := filled(preset)
	values[FieldInviteCommand] = invite.Default
	if _, err := preset.Plan(Setup{Values: values}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the untouched chat invite gave %v, want a refusal: it would send INVITEKEY to the bot", err)
	}
}

func TestATrackerOnASharedServerTakesItsIconFromItsOwnWebsite(t *testing.T) {
	for _, each := range []struct{ name, server, want string }{
		{"HDB", "irc.p2p-network.net:6697", "hdbits.org"},
		{"HDBits", "irc.p2p-network.net", "hdbits.org"},
		{"RED", "irc.scratch-network.net:6697", "redacted.sh"},
		{"Rastastugan", "irc.rizon.net:6697", "rastastugan.org"},
		{"Rizon", "irc.rizon.net:6697", "irc.rizon.net"},
		{"SP", "irc.seedpool.org:6697", "seedpool.org"},
		{"my tracker", "irc.p2p-network.net:6697", ""},
		{"BrRNet", "irc.autobrr.com:6697", "irc.autobrr.com"},
		{"MySpleen", "31.70.145.57:6697", "31.70.145.57"},
		{"anything", "", ""},
	} {
		if got := Website(each.name, each.server); got != each.want {
			t.Errorf("Website(%q, %q) = %q, want %q", each.name, each.server, got, each.want)
		}
	}
}

func TestDirectInviteSuggestionsStayWithTheMatchingServer(t *testing.T) {
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range catalog.Presets {
		if template := p.field(FieldInviteCommand).Default; template != "" {
			got := InviteTemplates(p.Name, p.Address)
			if !slices.Contains(got, template) {
				t.Fatalf("missing invite on %s", p.Name)
			}
			if len(InviteTemplates(p.Name, "unrelated.example.invalid:6697")) != 0 {
				t.Fatal("suggested an invite on an unrelated server")
			}
			return
		}
	}
	t.Fatal("no invite template in the embedded catalog")
}
