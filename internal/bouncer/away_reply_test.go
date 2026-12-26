package bouncer

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAnAwayReplyFollowsTheFirstMessageOnly(t *testing.T) {
	for name, network := range map[string]simnet.Options{"with labels": {}, "without": {Lacks: []string{"labeled-response", "echo-message"}}} {
		t.Run(name, func(t *testing.T) {
			c := startChatOn(t, network)
			c.server.Join("mira", "#lounge")
			c.server.Away("mira", "lunch")
			var got []string
			hear := func(last string) {
				c.waitFor(t, last, func(event domain.Event) bool {
					appended, ok := event.(domain.MessageAppended)
					if !ok || appended.Message.Buffer == c.lounge || appended.Message.Buffer == c.status {
						return false
					}
					if appended.Message.Highlight {
						t.Errorf("%q counts as a mention", appended.Message.Text)
					}
					got = append(got, appended.Message.Text)
					return appended.Message.Text == last
				})
			}
			say := func(text string) {
				if _, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: c.lounge, Text: "/msg mira " + text, ClientTag: strings.Fields(text)[0]}); err != nil {
					t.Fatal(err)
				}
			}
			say("hello")
			hear("mira is away: lunch")
			heard := make(chan struct{}, 1)
			c.server.OnHeard(func(line simnet.Heard) {
				if line.Target == "mira" && line.Text == "anyone" {
					select {
					case heard <- struct{}{}:
					default:
					}
				}
			})
			say("anyone")
			select {
			case <-heard:
			case <-time.After(waitLimit):
				t.Fatal("the server did not get the second line")
			}
			c.server.Away("mira", "asleep")
			say("good night")
			hear("mira is away: asleep")
			if want := []string{"hello", "mira is away: lunch", "anyone", "good night", "mira is away: asleep"}; !slices.Equal(got, want) {
				t.Errorf("the private chat has %q, want %q", got, want)
			}
		})
	}
}
