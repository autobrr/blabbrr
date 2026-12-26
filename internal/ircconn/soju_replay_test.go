package ircconn_test

import (
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAReplaySaysWhenItsAudienceIsUnknown(t *testing.T) {
	soju := simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Upstreams: []simnet.Upstream{{Name: "sim"}}}
	for name, test := range map[string]struct {
		server simnet.Options
		login  ircconn.Config
		soju   bool
	}{
		"soju with an account":        {soju, ircconn.Config{Nick: "silt", Account: "silt@desk/sim", AccountPassword: "hunter2"}, true},
		"soju with a server password": {soju, ircconn.Config{Nick: "silt", ServerPassword: "hunter2"}, true},
		"a server that is not soju":   {simnet.Options{}, ircconn.Config{Nick: "silt"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			server := startNetwork(t, test.server)
			server.Join("zeph", "#chat")
			test.login.Channels = []ircconn.Channel{{Name: "#chat"}}
			_, sink := startSession(t, server, test.login)
			sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
			second := time.Now().Add(-time.Minute).Truncate(time.Second)
			for _, said := range []struct {
				simnet.Bare
				reads   string
				unknown bool
			}{
				{simnet.Bare{Source: "zeph", Target: "#chat", Text: "erased", At: second, Replayed: true}, "erased", test.soju},
				{simnet.Bare{Source: "zeph", Command: "NOTICE", Target: "#chat", Text: "erased too", At: second, Replayed: true}, "erased too", test.soju},
				{simnet.Bare{Source: "zeph", Target: "#chat", Text: "\x01ACTION hides\x01", At: second, Replayed: true}, "hides", test.soju},
				{simnet.Bare{Source: "zeph!z@host", Target: "#chat", Text: "with a host", At: second, Replayed: true}, "with a host", false},
				{simnet.Bare{Source: "zeph", Target: "#chat", Text: "exact", At: second.Add(time.Millisecond), Replayed: true}, "exact", false},
				{simnet.Bare{Source: "zeph", Target: "@#chat", Text: "for the ops", At: second, Replayed: true}, "@#chat: for the ops", false},
				{simnet.Bare{Source: "zeph", Target: "silt", Text: "private", At: second, Replayed: true}, "private", false},
				{simnet.Bare{Source: "zeph", Target: "#chat", Text: "live", At: second}, "live", false},
			} {
				server.SayBare(said.Bare)
				var heard ircconn.Line
				sink.waitFor(t, said.reads, hasLine(func(line ircconn.Line) bool {
					heard = line
					return line.Text == said.reads
				}))
				if heard.AudienceUnknown != said.unknown {
					t.Errorf("%q arrived as %+v, want an unknown audience: %v", said.reads, heard, said.unknown)
				}
			}
		})
	}
}
