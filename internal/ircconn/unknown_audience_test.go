package ircconn_test

import (
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestARepeatedLineSaysWhenItsAudienceIsUnknown(t *testing.T) {
	server, _, sink, _ := throughSoju(t)
	second := time.Now().Add(time.Minute).Truncate(time.Second)
	hears := func(text string, unknown bool) {
		t.Helper()
		eventually(t, text, func() bool { return slices.Contains(heardFrom(sink, "zeph"), text) })
		if line := heardLine(sink, text); line.AudienceUnknown != unknown {
			t.Errorf("%q arrived as %+v, want an unknown audience: %v", text, line, unknown)
		}
	}
	server.SayBare(simnet.Bare{Replayed: true, Target: "#chat", At: second, Source: "zeph", Text: "erased"})
	hears("erased", true)
	server.SayBare(simnet.Bare{Replayed: true, Target: "#chat", At: second, Source: "zeph", Command: "NOTICE", Text: "erased too"})
	hears("erased too", true)
	server.SayBare(simnet.Bare{Replayed: true, Target: "@#chat", At: second, Source: "zeph", Text: "for the ops"})
	hears("@#chat: for the ops", false)
	server.SayBare(simnet.Bare{Replayed: true, Target: "#chat", At: second.Add(time.Millisecond), Source: "zeph", Text: "exact"})
	hears("exact", false)
	server.SayBare(simnet.Bare{Replayed: true, Target: "silt", At: second, Source: "zeph", Text: "private"})
	hears("private", false)
	server.SayBare(simnet.Bare{Replayed: true, Target: "#chat", At: second, Source: "zeph!zeph@host", Text: "with a host"})
	hears("with a host", false)
	server.SayTagged("zeph", "#chat", "live", map[string]string{"time": second.UTC().Format("2006-01-02T15:04:05.000Z")})
	hears("live", false)
	server.SayBare(simnet.Bare{Target: "#chat", At: second, Source: "zeph", Text: "live without a host"})
	hears("live without a host", false)
}
