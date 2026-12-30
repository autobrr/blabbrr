package migrate

import (
	"slices"
	"testing"
)

func TestOnConnectCommandsBecomeSignInAndInvites(t *testing.T) {
	checks := []struct {
		name     string
		commands []string
		want     Commands
	}{
		{name: "nothing", commands: nil},
		{name: "invite bot", commands: []string{"/msg Gatekeeper !invite soup key"}, want: Commands{Invites: []string{"Gatekeeper !invite soup key"}}},
		{name: "query with words", commands: []string{"/query Gatekeeper enter"}, want: Commands{Invites: []string{"Gatekeeper enter"}}},
		{name: "identify with a password", commands: []string{"/msg NickServ IDENTIFY hunter2"}, want: Commands{Password: "hunter2"}},
		{name: "identify with an account", commands: []string{"/ns identify soupy hunter2"}, want: Commands{Account: "soupy", Password: "hunter2"}},
		{name: "identify through a raw line", commands: []string{"/quote NICKSERV identify hunter2"}, want: Commands{Password: "hunter2"}},
		{name: "raw private message", commands: []string{"/raw PRIVMSG Gatekeeper :let me in"}, want: Commands{Invites: []string{"Gatekeeper let me in"}}},
		{name: "first identify wins", commands: []string{"/ns identify one", "/ns identify two"}, want: Commands{Password: "one"}},
		{name: "other NickServ words stay messages", commands: []string{"/ns regain soup hunter2"}, want: Commands{Invites: []string{"NickServ regain soup hunter2"}}},
		{name: "chanserv", commands: []string{"/cs op #lounge"}, want: Commands{Invites: []string{"ChanServ op #lounge"}}},
		{
			name:     "what blabbrr cannot repeat",
			commands: []string{"/mode soup +x", "/oper soup secret", "/mode soup +i", "just words", "/msg", "/msg OnlyTarget", " "},
			want:     Commands{Left: []string{"/mode", "/oper", "a line without a command", "/msg"}},
		},
		{name: "a command that spans lines", commands: []string{"/msg Gatekeeper a\nQUIT"}, want: Commands{Left: []string{"/msg"}}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			got := OnConnect(check.commands)
			if got.Account != check.want.Account || got.Password != check.want.Password ||
				!slices.Equal(got.Invites, check.want.Invites) || !slices.Equal(got.Left, check.want.Left) {
				t.Fatalf("OnConnect(%q) = %+v, want %+v", check.commands, got, check.want)
			}
		})
	}
}

func TestOnConnectReportsOnlyTheCommand(t *testing.T) {
	left := OnConnect([]string{"/oper\tsoup\toper-secret", "/oper soup oper-secret"}).Left
	if len(left) != 1 || left[0] != "/oper" {
		t.Fatalf("reported %q", left)
	}
}
