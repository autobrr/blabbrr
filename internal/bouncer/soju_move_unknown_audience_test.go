package bouncer

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAMoveKeepsThatAnAudienceIsUnknown(t *testing.T) {
	m := startAway(t, &simnet.Archive{TextLogs: true}, waitLimit)
	m.server.Say("fern", "@#lounge", "live secret")
	m.reads(t, "#lounge", "@#lounge: live secret")
	m.stop()
	m.server.Say("fern", "@#lounge", "missed secret")
	m.start(t)
	m.catchesUp(t)
	m.reads(t, "#lounge", "@#lounge: live secret", "missed secret")
	m.server.Detach("#quiet")
	m.server.Say("fern", "@#quiet", "quiet secret")
	before, after := hears(t, m.server), hears(t, m.irc)
	missed := m.room(t, "#lounge")[1]
	m.b.mu.RLock()
	running := m.b.networks[m.id]
	m.b.mu.RUnlock()
	m.b.holdSends(running)
	refusesToAnswer(t, m.b, missed)
	m.b.releaseSends(running)
	m.move(t)
	refusesToAnswer(t, m.b, missed)
	m.ends(t)
	for range 2 {
		room := m.room(t, "#lounge")
		if got := unknownAudiences(room); !slices.Equal(got, []string{"missed secret"}) {
			t.Errorf("after the move the audience in #lounge is unknown of %q", got)
		}
		if got := unknownAudiences(m.room(t, "#quiet")); !slices.Equal(got, []string{"quiet secret"}) {
			t.Errorf("after the move the audience in #quiet is unknown of %q", got)
		}
		refusesToAnswer(t, m.b, room[1])
		refusesToAnswer(t, m.b, m.room(t, "#quiet")[0])
		m.stop()
		m.start(t)
	}
	for _, heard := range []<-chan simnet.Heard{before, after} {
		for more := true; more; {
			select {
			case got := <-heard:
				if got.Text == "refused" || got.Text == "\x01ACTION refused\x01" {
					t.Errorf("the network heard %+v", got)
				}
			default:
				more = false
			}
		}
	}
}
