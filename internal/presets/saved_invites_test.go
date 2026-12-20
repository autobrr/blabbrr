package presets

import (
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestRecognizedInvitesStillSendTheSameLines(t *testing.T) {
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	fill := strings.NewReplacer("SITEUSERNAME", "user", "USERNAME", "user", "IRCKEY", "disposable", "INVITEKEY", "disposable", "PASSKEY", "disposable", "PID", "disposable")
	for _, p := range catalog.Presets {
		for _, pattern := range InviteTemplates(p.Name, p.Address) {
			words := strings.SplitN(fill.Replace(pattern), " ", 3)
			for _, verb := range []string{strings.ToLower(words[1]), strings.ToUpper(words[1])} {
				whole := words[0] + " " + verb + " " + words[2]
				t.Run(p.ID+"/"+verb, func(t *testing.T) {
					c := domain.NetworkConfig{Name: p.Name, Address: p.Address, Nick: "reader", Account: "user"}
					row := c.AddPrivateInvite(whole, false)
					view := InviteEditor(c)
					if view.Invites[0].Template == "" || strings.Contains(view.Invites[0].Template, "disposable") || len(view.Secrets.InviteSecrets) != 1 {
						t.Fatal("wanted a template and a separate key")
					}
					if got, problems := view.InviteBatch(false); len(problems) != 0 || !slices.Equal(got, []domain.PreparedInvite{{ID: row.ID, Command: whole}}) {
						t.Fatal("the command to the bot changed")
					}
					if c.Invites[0] != row || c.Secrets.Commands[row.ID] != whole || len(c.Secrets.InviteSecrets) != 0 {
						t.Fatal("opening the editor changed the saved configuration")
					}
				})
			}
		}
	}
}

func TestInviteEditorRejectsKelvinSignInKeyVerb(t *testing.T) {
	p, err := Find("torrenthr")
	if err != nil {
		t.Fatal(err)
	}
	c := domain.NetworkConfig{Name: p.Name, Address: p.Address}
	c.AddPrivateInvite("THR \u212Aey disposable", false)
	if InviteEditor(c).Invites[0].Template != "" {
		t.Fatal("a Kelvin sign must not match the ASCII letter K")
	}
}

func TestInviteEditorPreservesCombinedChannels(t *testing.T) {
	p, err := Find("ptp")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		channels string
		visible  bool
	}{
		{"#passthepopcorn,#ptp-announce", true},
		{"#ptp-announce,#PassThePopcorn", true},
		{"#saved,#ptp-announce", true},
		{"#passthepopcorn,#unknown", false},
		{"#unknown,#ptp-announce", false},
		{"#passthepopcorn,,#ptp-announce", false},
		{"#passthepopcorn,", false},
		{",#ptp-announce", false},
		{"#passthepopcorn, #ptp-announce", false},
		{"#passthepopcorn,#disposable", false},
	} {
		t.Run(test.channels, func(t *testing.T) {
			config := domain.NetworkConfig{Name: p.Name, Address: p.Address, Nick: "reader",
				Channels: []domain.ChannelConfig{{Name: "#saved"}, {Name: "#disposable"}}}
			original := "Hummingbird ENTER reader disposable " + test.channels
			row := config.AddPrivateInvite(original, false)
			view := InviteEditor(config)
			if !test.visible {
				if view.Invites[0] != row || !view.Secrets.Equal(config.Secrets) {
					t.Fatal("an uncertain channel list must stay private")
				}
				return
			}
			if view.Invites[0].Template != "Hummingbird ENTER reader ${secret:irc_key} "+test.channels {
				t.Fatal("reopening the command should show both channels and hide just the key")
			}
			if lines, problems := view.InviteLines(false); len(problems) != 0 || !slices.Equal(lines, []string{original}) {
				t.Fatal("the bot should receive one unchanged command")
			}
		})
	}
}

func TestInviteEditorLeavesUncertainCommandsAlone(t *testing.T) {
	p, err := Find("animebytes")
	if err != nil {
		t.Fatal(err)
	}
	const original = "Satsuki enter #lounge reader disposable"
	makeConfig := func() domain.NetworkConfig {
		return domain.NetworkConfig{Name: p.Name, Address: p.Address, Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#lounge"}}}
	}
	known := makeConfig()
	known.AddPrivateInvite(original, false)
	if InviteEditor(known).Invites[0].Template != "Satsuki enter #lounge reader ${secret:irc_key}" {
		t.Fatal("expected the preset with a saved channel substituted")
	}
	for _, test := range []struct {
		name    string
		command string
	}{
		{"bot", "Other enter #lounge reader disposable"},
		{"bot case", "satsuki ENTER #lounge reader disposable"},
		{"verb", "Satsuki identify #lounge reader disposable"},
		{"username case", "Satsuki ENTER #lounge Reader disposable"},
		{"key within mixed-case verb", "Satsuki EnTeR #lounge reader nTe"},
		{"channel", "Satsuki enter #unknown reader disposable"},
		{"unknown username", "Satsuki enter #lounge hidden-user disposable"},
		{"extra argument", original + " another"},
		{"space", "Satsuki  enter #lounge reader disposable"},
		{"missing key", "Satsuki enter #lounge reader"},
		{"unfilled key", "Satsuki enter #lounge reader IRCKEY"},
		{"literal reference", "Satsuki enter #lounge reader ${secret:other}"},
		{"key repeated in the clear", "Satsuki enter #lounge reader reader"},
		{"key within username", "Satsuki enter #lounge reader read"},
		{"key within channel", "Satsuki enter #lounge reader lounge"},
		{"key within bot", "Satsuki enter #lounge reader suki"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := makeConfig()
			c.AddPrivateInvite(test.command, false)
			if InviteEditor(c).Invites[0].Template != "" {
				t.Fatal("the editor revealed a private command")
			}
		})
	}

	for _, test := range []string{"unknown host", "different keys", "missing named key", "existing key", "unreadable key", "unreadable command", "one time"} {
		t.Run(test, func(t *testing.T) {
			c := makeConfig()
			row := c.AddPrivateInvite(original, test == "one time")
			key := domain.InviteSecretField("irc_key")
			switch test {
			case "unknown host":
				c.Address = "irc.example.invalid:6697"
			case "different keys":
				c.AddPrivateInvite("Satsuki enter #announce reader different", false)
			case "unreadable command":
				c.Secrets.Unreadable = []domain.SecretField{domain.CommandField(row.ID)}
			case "missing named key", "existing key", "unreadable key":
				c.AddInvite("Other enter ${secret:irc_key}", true)
				if test == "existing key" {
					c.Secrets.Put(key, "disposable")
				}
				if test == "unreadable key" {
					c.Secrets.Unreadable = []domain.SecretField{key}
				}
			}
			got := InviteEditor(c)
			if !slices.Equal(got.Invites, c.Invites) || !got.Secrets.Equal(c.Secrets) || got.InviteRevision != c.InviteRevision {
				t.Fatal("wanted the original commands, key states and revision")
			}
		})
	}
}
