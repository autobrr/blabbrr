package bouncer

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAReplayIsNotAnsweredWithAnySojuLogin(t *testing.T) {
	for name, config := range map[string]domain.NetworkConfig{
		"a client before the network": {Account: "silt@desk/sim", Secrets: domain.NetworkSecrets{AccountPassword: "hunter2"}},
		"a network without a client":  {Account: "silt/sim", Secrets: domain.NetworkSecrets{AccountPassword: "hunter2"}},
		"a server password":           {Secrets: domain.NetworkSecrets{ServerPassword: "hunter2"}},
	} {
		t.Run(name, func(t *testing.T) {
			started := startChat(t)
			server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Upstreams: []simnet.Upstream{{Name: "sim"}}})
			if err != nil {
				t.Fatal(err)
			}
			server.Join("zeph", "#lounge")
			heard := make(chan simnet.Heard, 32)
			server.OnHeard(func(line simnet.Heard) {
				select {
				case heard <- line:
				case <-t.Context().Done():
				}
			})
			config.Name, config.Address, config.Nick, config.Channels = "sim", server.Addr(), "silt", []domain.ChannelConfig{{Name: "#lounge"}}
			network, err := started.bouncer.AddNetwork(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			eventually := func(what string, happened func() bool) {
				t.Helper()
				for expired := time.After(waitLimit); !happened(); {
					select {
					case <-time.After(5 * time.Millisecond):
					case <-expired:
						t.Fatalf("timed out waiting for %s", what)
					}
				}
			}
			reads := func(name string, want ...string) []domain.Message {
				t.Helper()
				var said []domain.Message
				eventually(name, func() bool {
					room, err := started.reader.BufferNamed(t.Context(), network.ID, name)
					if err != nil {
						return false
					}
					page, err := started.reader.Page(t.Context(), room.ID, history.Latest(), 50)
					if err != nil {
						t.Fatal(err)
					}
					said = slices.DeleteFunc(page.Messages, func(m domain.Message) bool { return !m.Kind.Conversational() })
					return slices.EqualFunc(said, want, func(m domain.Message, text string) bool { return m.Text == text })
				})
				return said
			}
			eventually("the join", func() bool { return slices.Contains(server.Members("#lounge"), "silt") })
			server.Say("zeph", "@#lounge", "live secret")
			server.Say("zeph", "#lounge", "live")
			reads("#lounge", "@#lounge: live secret", "live")
			second := time.Now().Add(time.Second).Truncate(time.Second)
			for _, target := range []string{"#lounge", "silt"} {
				server.SayBare(simnet.Bare{Source: "zeph", Target: target, Text: "missed", At: second, Replayed: true})
			}
			room := reads("#lounge", "@#lounge: live secret", "live", "missed")
			if got := unknownAudiences(room); !slices.Equal(got, []string{"missed"}) {
				t.Errorf("the audience is unknown of %q", got)
			}
			if got := unknownAudiences(reads("zeph", "missed")); len(got) != 0 {
				t.Errorf("the audience of a private message is unknown: %q", got)
			}
			refusesReplies(t, started.bouncer, heard, room[2])
			for i, target := range []string{"@#lounge", "#lounge"} {
				tag := "known-" + strconv.Itoa(i)
				if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: room[i].Buffer, Text: "yes", ClientTag: tag, ReplyTo: room[i].ID, Quote: QuoteNever}); err != nil {
					t.Fatal(err)
				}
				if got := <-heard; got.Target != target {
					t.Errorf("the answer to %q went to %q", room[i].Text, got.Target)
				}
			}
		})
	}
}
