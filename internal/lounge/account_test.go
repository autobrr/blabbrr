package lounge

import (
	"slices"
	"strings"
	"testing"
)

func TestImportedCommandsAreOpaqueEvenWhenTheyContainReferenceSyntax(t *testing.T) {
	const command = "Gate enter disposable-whole ${secret:literal}"
	n := convert(savedNetwork{Host: "irc.example.test", Nick: "ivy", Commands: []string{"/msg " + command}})
	if len(n.config.Invites) != 1 || n.config.Invites[0].Template != "" {
		t.Fatal("a command from another client became a readable template")
	}
	if lines, problems := n.config.InviteLines(false); !slices.Equal(lines, []string{command}) || len(problems) != 0 {
		t.Fatal("the saved command would change after importing")
	}
}

func TestOnConnectCommandsBecomeSignInAndInvites(t *testing.T) {
	checks := []struct {
		name     string
		commands []string
		want     connectCommands
	}{
		{name: "nothing", commands: nil},
		{name: "invite bot", commands: []string{"/msg Gatekeeper !invite soup key"}, want: connectCommands{invites: []string{"Gatekeeper !invite soup key"}}},
		{name: "query with words", commands: []string{"/query Gatekeeper enter"}, want: connectCommands{invites: []string{"Gatekeeper enter"}}},
		{name: "identify with a password", commands: []string{"/msg NickServ IDENTIFY hunter2"}, want: connectCommands{password: "hunter2"}},
		{name: "identify with an account", commands: []string{"/ns identify soupy hunter2"}, want: connectCommands{account: "soupy", password: "hunter2"}},
		{name: "identify through a raw line", commands: []string{"/quote NICKSERV identify hunter2"}, want: connectCommands{password: "hunter2"}},
		{name: "raw private message", commands: []string{"/raw PRIVMSG Gatekeeper :let me in"}, want: connectCommands{invites: []string{"Gatekeeper let me in"}}},
		{name: "first identify wins", commands: []string{"/ns identify one", "/ns identify two"}, want: connectCommands{password: "one"}},
		{name: "other NickServ words stay messages", commands: []string{"/ns regain soup hunter2"}, want: connectCommands{invites: []string{"NickServ regain soup hunter2"}}},
		{name: "chanserv", commands: []string{"/cs op #lounge"}, want: connectCommands{invites: []string{"ChanServ op #lounge"}}},
		{
			name:     "what blabbrr cannot repeat",
			commands: []string{"/mode soup +x", "/oper soup secret", "/mode soup +i", "just words", "/msg", "/msg OnlyTarget", " "},
			want:     connectCommands{left: []string{"/mode", "/oper", "a line without a command", "/msg"}},
		},
		{name: "a command that spans lines", commands: []string{"/msg Gatekeeper a\nQUIT"}, want: connectCommands{left: []string{"/msg"}}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			got := onConnect(check.commands)
			if got.account != check.want.account || got.password != check.want.password ||
				!slices.Equal(got.invites, check.want.invites) || !slices.Equal(got.left, check.want.left) {
				t.Fatalf("onConnect(%q) = %+v, want %+v", check.commands, got, check.want)
			}
		})
	}
}

func TestConvertSaysWhatDoesNotCarryOver(t *testing.T) {
	lenient := false
	converted := convert(savedNetwork{
		Name: "Harbor", Host: "irc.harbor.test", TLS: true, RejectUnauthorized: &lenient, Nick: "soup",
		Username: "soup/harbor", Password: "bouncer-pass", SASL: "external", ProxyEnabled: true,
		Commands: []string{"/oper soup oper-secret"},
	})
	if converted.invalid != "" || converted.config.Address != "irc.harbor.test:6697" || converted.config.Account != "" {
		t.Fatalf("converted = %+v", converted)
	}
	for _, expected := range []string{"client certificate", "TLS certificate", "proxy", `"soup/harbor"`, "/oper"} {
		if !slices.ContainsFunc(converted.notes, func(note string) bool { return strings.Contains(note, expected) }) {
			t.Errorf("no note mentions %s: %q", expected, converted.notes)
		}
	}
	for _, note := range converted.notes {
		if strings.Contains(note, "oper-secret") || strings.Contains(note, "bouncer-pass") {
			t.Errorf("a note shows a secret: %q", note)
		}
	}
}

func TestConvertKeepsTheSASLLoginOverAnIdentifyCommand(t *testing.T) {
	converted := convert(savedNetwork{
		Name: "Libera", Host: "irc.libera.test", Nick: "soup", SASL: "plain", SASLAccount: "soup", SASLPassword: "sasl-secret",
		Commands: []string{"/msg NickServ identify other old-secret"},
	})
	if converted.config.Account != "soup" || converted.config.Secrets.AccountPassword != "sasl-secret" || len(converted.config.Invites) != 0 {
		t.Fatalf("converted = %+v secrets = %+v", converted.config, converted.config.Secrets)
	}
}

func TestConvertRefusesNetworksItCannotConnect(t *testing.T) {
	if got := convert(savedNetwork{Name: "Nowhere", Nick: "soup"}); got.invalid == "" {
		t.Fatal("a network without a server was accepted")
	}
	if got := convert(savedNetwork{Name: "Nameless", Host: "irc.example.test", Nick: "two words"}); got.invalid == "" {
		t.Fatal("a network with a nick that has a space was accepted")
	}
	plain := convert(savedNetwork{Host: "irc.example.test", Nick: "soup"})
	if plain.invalid != "" || plain.config.Name != "irc.example.test" || plain.config.Address != "irc.example.test:6667" {
		t.Fatalf("a network with only a server and a nick = %+v", plain)
	}
}

func TestConvertJoinsAChannelOnceWhenTheLoungeListsItTwice(t *testing.T) {
	converted := convert(savedNetwork{Name: "Libera", Host: "irc.libera.test", Nick: "soup", Channels: []savedChannel{
		{Name: "#Lounge", Key: "first"}, {Name: "#lounge", Key: "second"}, {Name: "#help[1]"}, {Name: "#HELP{1}"}, {Name: " "},
	}})
	names := make([]string, 0, len(converted.config.Channels))
	for _, channel := range converted.config.Channels {
		names = append(names, channel.Name)
	}
	if want := []string{"#Lounge", "#help[1]"}; !slices.Equal(names, want) {
		t.Fatalf("channels = %q, want %q", names, want)
	}
	if keys := converted.config.Secrets.ChannelKeys; len(keys) != 1 || keys["#Lounge"] != "first" {
		t.Fatalf("channel keys = %v", keys)
	}
}

func TestNetworksWithTheSameNameGetNumbers(t *testing.T) {
	networks, err := networksOf([]byte(`{"networks": [
		{"name": "Libera", "host": "a.test", "nick": "soup"},
		{"name": "libera", "host": "b.test", "nick": "soup"},
		{"name": "Libera (2)", "host": "c.test", "nick": "soup"},
		{"name": "Libera", "host": "d.test", "nick": "soup"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(networks))
	for _, each := range networks {
		names = append(names, each.config.Name)
	}
	if want := []string{"Libera", "libera (2)", "Libera (2) (2)", "Libera (3)"}; !slices.Equal(names, want) {
		t.Fatalf("names = %q, want %q", names, want)
	}
}
