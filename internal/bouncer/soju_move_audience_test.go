package bouncer

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAMoveKeepsTheAudienceOfMessagesToTheOps(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		m := startAway(t, archive, waitLimit)
		m.server.Say("fern", "@#lounge", "live secret")
		m.server.Say("fern", "#lounge", "live public")
		m.reads(t, "#lounge", "@#lounge: live secret", "live public")
		m.server.Detach("#quiet")
		m.server.Say("fern", "@#quiet", "quiet secret")
		m.server.Say("fern", "#quiet", "quiet public")
		m.moves(t)
		m.reads(t, "#lounge", "@#lounge: live secret", "live public")
		said := textsOf(m.room(t, "#quiet"))
		want := "@#quiet: quiet secret"
		if archive.TextLogs {
			want = "quiet secret"
		}
		if len(said) != 2 || said[0] != want || said[1] != "quiet public" {
			t.Errorf("want %q", want)
		}
		m.irc.Join("fern", "#lounge")
		heard := make(chan simnet.Heard, 32)
		m.irc.OnHeard(func(line simnet.Heard) {
			select {
			case heard <- line:
			case <-t.Context().Done():
			}
		})
		if _, err := m.b.Send(t.Context(), SendRequest{Buffer: m.room(t, "#lounge")[0].Buffer, Text: "yes", ClientTag: "r", ReplyTo: m.room(t, "#lounge")[0].ID, Quote: QuoteNever}); err != nil {
			t.Fatal(err)
		}
		if got := <-heard; got.Target != "@#lounge" {
			t.Errorf("the reply went to %q", got.Target)
		}
	})
}
