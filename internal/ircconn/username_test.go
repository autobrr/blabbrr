package ircconn_test

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestTheUsernameStartsTheWayServersAccept(t *testing.T) {
	for _, row := range []struct{ nick, username, want string }{
		{"silt", "", "silt"},
		{"_silt_", "", "silt_"},
		{"`silt", "", "silt"},
		{"[silt]", "", "[silt]"},
		{"___", "", "blabbrr"},
		{"_silt_", "_ident", "_ident"},
	} {
		t.Run(row.nick+" "+row.username, func(t *testing.T) {
			sent := make(chan string, 1)
			server := startNetwork(t, simnet.Options{Registration: func(command string, params []string) {
				if command == "USER" {
					select {
					case sent <- params[0]:
					default:
					}
				}
			}})
			_, sink := startSession(t, server, ircconn.Config{Nick: row.nick, Username: row.username})
			sink.waitFor(t, "ready", lastNick(row.nick))
			if got := <-sent; got != row.want {
				t.Fatalf("the username is %q, want %q", got, row.want)
			}
		})
	}
}
