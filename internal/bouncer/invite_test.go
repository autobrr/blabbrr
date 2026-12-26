package bouncer

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestAnInviteShowsInTheServerBufferAndCountsAsAMention(t *testing.T) {
	c := startChat(t)
	c.server.Join("mira", "#attic")
	c.server.Invite("mira", "reader", "#attic")
	const text = "You are invited to #attic."
	c.waitFor(t, "the invite", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		if !ok || appended.Message.Text != text {
			return false
		}
		if m := appended.Message; m.Buffer != c.status || m.Nick != "mira" || !m.Highlight {
			t.Errorf("the invite became %+v", m)
		}
		return true
	})
}
