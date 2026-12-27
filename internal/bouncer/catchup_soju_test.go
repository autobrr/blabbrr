package bouncer

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (r *sojuReader) catchesUp(t *testing.T, network domain.NetworkID) {
	t.Helper()
	for expired := time.After(sojuWaits); ; {
		caught, err := perform(t.Context(), r.chat, func(context.Context) (bool, error) {
			running, err := r.chat.running(network)
			if err != nil || running.catchUp == nil {
				return false, err
			}
			return running.catchUp.current && running.catchUp.registration == running.session.Generation(), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if caught {
			return
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-expired:
			t.Fatal("blabbrr never caught up with soju")
		}
	}
}

func TestWhatRealSojuGotWhileBlabbrrWasAwayArrivesOnce(t *testing.T) {
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			t.Run(version+" "+store, func(t *testing.T) {
				t.Parallel()
				server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
				if err != nil {
					t.Fatal(err)
				}
				for _, nick := range []string{"zeph", "zephyr", "elm", "fern"} {
					server.Join(nick, "#lounge")
				}
				soju := backlogtest.StartSoju(t, version, store, server.Addr(), backlogtest.SojuTalk{})
				wire := listenBetween(t, soju.Address)
				follower := follow(t, soju.Address)
				talk := &liveTalk{server: server, follower: follower}
				talk.sayEverywhere("before blabbrr")
				talk.say("elm", "silt", "before blabbrr")
				if !rest(t.Context(), sojuCalms) {
					t.Fatal("the test ended")
				}
				path := filepath.Join(t.TempDir(), "chat.db")
				reader := startReader(t, path)
				imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: wire.address, Username: "silt", Password: "disposable"}, []string{"sim"}, false)
				if err != nil {
					t.Fatal(err)
				}
				network := imported[0].ID
				reader.catchesUp(t, network)
				stopTalking := talk.start(t)
				away := func(round int) {
					talk.say("elm", "silt", fmt.Sprint("elm missed you ", round))
					talk.say("fern", "silt", fmt.Sprint("fern missed you ", round))
				}
				for round := range 8 {
					rest(t.Context(), 300*time.Millisecond)
					if round%2 == 0 {
						wire.drop(false)
						away(round)
						continue
					}
					reader.stop()
					away(round)
					reader = startReader(t, path)
				}
				stopTalking()
				talk.sayEverywhere("the end")
				talk.say("elm", "silt", "the end")
				talk.say("fern", "silt", "the end")
				for _, name := range []string{"#lounge", "zephyr", "elm", "fern"} {
					waitForLine(t, reader.chat, network, name, "the end")
				}
				reader.catchesUp(t, network)
				for _, name := range []string{"#lounge", "zephyr", "elm", "fern"} {
					var want, got []string
					for _, line := range soju.Said(t, name) {
						if line.Text != "before blabbrr" {
							want = append(want, line.String())
						}
					}
					room, err := reader.chat.reader.BufferNamed(t.Context(), network, name)
					if err != nil {
						t.Fatal(err)
					}
					for _, message := range wholeRoom(t, reader.chat, room.ID) {
						if message.Kind.Conversational() {
							got = append(got, backlogtest.SojuLine{Nick: message.Nick, Text: message.Text, Kind: message.Kind}.String())
						}
					}
					slices.Sort(want)
					if slices.Sort(got); !slices.Equal(got, want) || len(want) < 8 {
						t.Errorf("%s has %d messages and soju has %d", name, len(got), len(want))
					}
				}
			})
		}
	}
}
