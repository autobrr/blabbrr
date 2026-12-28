package bouncer

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestRealSojuReplaysAreNotAnsweredWithAnyLogin(t *testing.T) {
	t.Parallel()
	logins := []domain.NetworkConfig{
		{Name: "client first", Nick: "silt", Account: "silt@desk/sim", Secrets: domain.NetworkSecrets{AccountPassword: "disposable"}},
		{Name: "network only", Nick: "silt", Account: "silt/sim", Secrets: domain.NetworkSecrets{AccountPassword: "disposable"}},
		{Name: "server password", Nick: "silt/sim@tablet", Secrets: domain.NetworkSecrets{ServerPassword: "disposable"}},
	}
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			t.Run(version+" "+store, func(t *testing.T) {
				t.Parallel()
				server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
				if err != nil {
					t.Fatal(err)
				}
				server.Join("elm", "#lounge")
				soju := backlogtest.StartSoju(t, version, store, server.Addr(), backlogtest.SojuTalk{})
				follow(t, soju.Address)
				path := filepath.Join(t.TempDir(), "chat.db")
				reader := startReader(t, path)
				var networks []domain.NetworkID
				for _, login := range logins {
					login.Address, login.Channels = soju.Address, []domain.ChannelConfig{{Name: "#lounge"}}
					added, err := reader.chat.AddNetwork(t.Context(), login)
					if err != nil {
						t.Fatal(err)
					}
					networks = append(networks, added.ID)
				}
				everyoneHears := func(last string) {
					t.Helper()
					for _, network := range networks {
						reader.hearsLive(t, network)
						waitForLine(t, reader.chat, network, "elm", last)
						reader.hearsLive(t, network)
					}
				}
				say := func(when string) {
					// soju 0.11.1 does not keep the order of lines in one millisecond.
					for _, line := range [][2]string{{"@#lounge", " secret"}, {"#lounge", " public"}, {"silt", " private"}} {
						server.Say("elm", line[0], when+line[1])
						rest(t.Context(), 5*time.Millisecond)
					}
				}
				for _, network := range networks {
					reader.hearsLive(t, network)
				}
				say("live")
				everyoneHears("live private")
				rest(t.Context(), 1100*time.Millisecond)
				reader.stop()
				say("missed")
				rest(t.Context(), 1100*time.Millisecond)
				want := []string{"@#lounge: live secret", "live public", "@#lounge: missed secret", "missed public"}
				var unknown []string
				if store == "fs" {
					want[2] = "missed secret"
					unknown = want[2:]
				}
				said := func(network domain.NetworkID, name string) []domain.Message {
					t.Helper()
					room, err := reader.chat.reader.BufferNamed(t.Context(), network, name)
					if err != nil {
						t.Fatal(err)
					}
					return slices.DeleteFunc(wholeRoom(t, reader.chat, room.ID), func(m domain.Message) bool { return m.Nick != "elm" || !m.Kind.Conversational() })
				}
				for range 2 {
					reader = startReader(t, path)
					everyoneHears("missed private")
					for i, network := range networks {
						// The catch-up brings one chat after the other, so the private chat can be complete before the room.
						if _, _, soju := sojuBinding(logins[i]); soju {
							reader.catchesUp(t, network)
						}
					}
					for i, network := range networks {
						room := said(network, "#lounge")
						if got := textsOf(room); !slices.Equal(got, want) {
							t.Fatalf("with %s the room reads %q, want %q", logins[i].Name, got, want)
						}
						if got := unknownAudiences(room); !slices.Equal(got, unknown) {
							t.Errorf("with %s the audience is unknown of %q, want %q", logins[i].Name, got, unknown)
						}
						private := said(network, "elm")
						if got := textsOf(private); !slices.Equal(got, []string{"live private", "missed private"}) || len(unknownAudiences(private)) != 0 {
							t.Errorf("with %s the private chat reads %+v", logins[i].Name, private)
						}
					}
					reader.stop()
				}
				reader = startReader(t, path)
				heard := make(chan simnet.Heard, 32)
				server.OnHeard(func(line simnet.Heard) {
					select {
					case heard <- line:
					case <-t.Context().Done():
					}
				})
				for i, network := range networks {
					reader.hearsLive(t, network)
					messages := append(said(network, "#lounge"), said(network, "elm")...)
					if i > 0 {
						// soju sends one line in two seconds.
						messages = messages[2:3]
					}
					for _, message := range messages {
						if message.AudienceUnknown {
							refusesReplies(t, reader.chat, heard, message)
							continue
						}
						target := "#lounge"
						switch {
						case slices.Contains([]string{"live private", "missed private"}, message.Text):
							target = "elm"
						case message.Text[0] == '@':
							target = "@#lounge"
						}
						tag := "known-" + strconv.FormatInt(int64(message.ID), 10)
						if _, err := reader.chat.Send(t.Context(), SendRequest{Buffer: message.Buffer, Text: "yes", ClientTag: tag, ReplyTo: message.ID, Quote: QuoteAlways}); err != nil {
							t.Fatalf("with %s the answer to %q ended in %v", logins[i].Name, message.Text, err)
						}
						select {
						case got := <-heard:
							if got.Target != target {
								t.Errorf("with %s the answer to %q went to %q, want %q", logins[i].Name, message.Text, got.Target, target)
							}
						case <-time.After(sojuWaits):
							t.Fatalf("with %s the answer to %q never went out", logins[i].Name, message.Text)
						}
					}
				}
			})
		}
	}
}
