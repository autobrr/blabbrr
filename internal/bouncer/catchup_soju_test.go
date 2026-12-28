package bouncer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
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
	t.Parallel()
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
				talk := &liveTalk{server: server, follower: follower, okOncePerLogSecond: store == "fs"}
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

func TestAPasteAcrossALostConnectionArrivesOnceAndInOrder(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			for _, receipt := range []string{"lost", "arrived"} {
				t.Run(strings.Join([]string{version, store, "receipt", receipt}, " "), func(t *testing.T) {
					t.Parallel()
					rig := startRig(t, version, store, simnet.Options{}, backlogtest.SojuTalk{})
					rig.talk.sayEverywhere("before blabbrr")
					reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
					network := reader.importSim(t, rig.wire.address, false)
					reader.catchesUp(t, network)
					firstSecond := time.Now().Add(time.Second)

					receipts := make(chan struct{}, 1)
					var losesNext atomic.Bool
					rig.wire.watch(func(out bool, text string) bool {
						if !out || !strings.Contains(text, "PONG soju-msgid-") {
							return true
						}
						lost := losesNext.CompareAndSwap(true, false)
						select {
						case receipts <- struct{}{}:
						default:
						}
						return !lost
					})
					var said []string
					say := func(text string) {
						rig.talk.say("zeph", "#lounge", text)
						said = append(said, text)
					}
					awaitReceipt := func() {
						select {
						case <-receipts:
						case <-time.After(sojuWaits):
							t.Fatal("blabbrr sent no receipt")
						}
					}

					say("already chatting")
					awaitReceipt()
					reader.hearsLive(t, network)
					rest(t.Context(), time.Until(firstSecond))
					session, err := reader.chat.sessionOf(network)
					if err != nil {
						t.Fatal(err)
					}
					before := session.Generation()
					losesNext.Store(receipt == "lost")
					say("paste 0")
					awaitReceipt()
					if receipt == "arrived" {
						reader.hearsLive(t, network)
						rig.wire.drop(false)
					}
					expired := time.Now().Add(sojuWaits)
					for line, live := 1, 0; live < 10; line++ {
						if time.Now().After(expired) {
							t.Fatal("blabbrr never came back")
						}
						say(fmt.Sprint("paste ", line))
						if now := session.Generation(); now != 0 && now != before {
							live++
						}
						rest(t.Context(), talkPace)
					}
					say("the end")
					waitForLine(t, reader.chat, network, "#lounge", "the end")
					reader.hearsLive(t, network)
					reader.catchesUp(t, network)

					room, err := reader.chat.reader.BufferNamed(t.Context(), network, "#lounge")
					if err != nil {
						t.Fatal(err)
					}
					var saved []string
					for _, message := range wholeRoom(t, reader.chat, room.ID) {
						if message.Kind.Conversational() {
							saved = append(saved, message.Text)
						}
					}
					if !slices.Equal(saved, said) {
						t.Errorf("the room shows %q, want %q", saved, said)
					}
				})
			}
		}
	}
}

func TestAMissedChatFromRealSojuKeepsItsName(t *testing.T) {
	names := []string{"Alice", "Zeph[x]", `Ro\ok^`, "Fern{}|"}
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			t.Run(version+" "+store, func(t *testing.T) {
				t.Parallel()
				server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
				if err != nil {
					t.Fatal(err)
				}
				for _, nick := range names {
					server.Join(nick, "#lounge")
				}
				server.Join("wren", "#Mixed[Case]")
				soju := backlogtest.StartSoju(t, version, store, server.Addr(), backlogtest.SojuTalk{})
				path := filepath.Join(t.TempDir(), "chat.db")
				reader := startReader(t, path)
				imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: soju.Address, Username: "silt", Password: "disposable"}, []string{"sim"}, false)
				if err != nil {
					t.Fatal(err)
				}
				network := imported[0].ID
				reader.catchesUp(t, network)
				if err := reader.chat.Join(t.Context(), network, "#Mixed[Case]", ""); err != nil {
					t.Fatal(err)
				}
				holds(t, "the channel", func() bool { return slices.Contains(server.Members("#Mixed[Case]"), "silt") })
				server.Say("wren", "#Mixed[Case]", "live")
				waitForLine(t, reader.chat, network, "#Mixed[Case]", "live")
				reader.stop()
				for _, nick := range names {
					server.Say(nick, "silt", "missed")
				}
				server.Say("wren", "#Mixed[Case]", "missed")
				// It takes what soju would repeat to blabbrr, so only the history of soju has it.
				instead := followAs(t, soju.Address, "blabbrr")
				holds(t, "the repeated messages", func() bool {
					instead.mu.Lock()
					defer instead.mu.Unlock()
					return !slices.ContainsFunc(names, func(nick string) bool { return !slices.Contains(instead.heard, nick+" missed") })
				})
				if !rest(t.Context(), sojuCalms) {
					t.Fatal("the test ended")
				}
				if err := instead.conn.Close(); err != nil {
					t.Fatal(err)
				}
				reader = startReader(t, path)
				reader.catchesUp(t, network)
				for _, name := range append(names, "#Mixed[Case]") {
					waitForLine(t, reader.chat, network, name, "missed")
					room, err := reader.chat.reader.BufferNamed(t.Context(), network, name)
					if err != nil {
						t.Fatal(err)
					}
					if room.Name != name {
						t.Errorf("the chat with %s is called %s", name, room.Name)
					}
				}
			})
		}
	}
}

func TestRealSojuKeepsADeletedChannelOutOfTheOneInItsFile(t *testing.T) {
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			for name, last := range map[string]string{"deleted last": "#a-b", "with a later line in the other": "#a/b"} {
				t.Run(version+" "+store+" "+name, func(t *testing.T) {
					t.Parallel()
					server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
					if err != nil {
						t.Fatal(err)
					}
					for _, channel := range []string{"#lounge", "#a/b", "#a-b"} {
						server.Join("wren", channel)
					}
					soju := backlogtest.StartSoju(t, version, store, server.Addr(), backlogtest.SojuTalk{})
					wire := listenBetween(t, soju.Address)
					path := filepath.Join(t.TempDir(), "chat.db")
					reader := startReader(t, path)
					imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: wire.address, Username: "silt", Password: "disposable"}, []string{"sim"}, false)
					if err != nil {
						t.Fatal(err)
					}
					network := imported[0].ID
					reader.catchesUp(t, network)
					rooms := make(map[string]domain.BufferID)
					for _, channel := range []string{"#a/b", "#a-b"} {
						if err := reader.chat.Join(t.Context(), network, channel, ""); err != nil {
							t.Fatal(err)
						}
						holds(t, channel, func() bool { return slices.Contains(server.Members(channel), "silt") })
						server.Say("wren", channel, "hello "+channel)
						waitForLine(t, reader.chat, network, channel, "hello "+channel)
						room, err := reader.chat.reader.BufferNamed(t.Context(), network, channel)
						if err != nil {
							t.Fatal(err)
						}
						rooms[channel] = room.ID
					}
					rest(t.Context(), 1100*time.Millisecond)
					want := []string{"hello #a/b"}
					server.Say("wren", last, "silt: later")
					waitForLine(t, reader.chat, network, last, "silt: later")
					if last == "#a/b" {
						want = append(want, "silt: later")
					}
					if err := reader.chat.DeleteConversation(t.Context(), rooms["#a-b"]); err != nil {
						t.Fatal(err)
					}
					before := reader.bufferOf(t, rooms["#a/b"])
					for round := range 3 {
						if round == 1 {
							wire.drop(false)
						} else {
							reader.stop()
							reader = startReader(t, path)
						}
						reader.catchesUp(t, network)
						rest(t.Context(), siftWait+100*time.Millisecond)
						if after := reader.bufferOf(t, rooms["#a/b"]); after.Unread != before.Unread || after.Mentions != before.Mentions {
							t.Errorf("#a/b went from %d unread and %d mentions to %d and %d", before.Unread, before.Mentions, after.Unread, after.Mentions)
						}
					}
					// Until soju has left it, both channels are open with one text log.
					holds(t, "#a-b", func() bool { return !slices.Contains(server.Members("#a-b"), "silt") })
					server.Say("wren", "#a/b", "still here")
					waitForLine(t, reader.chat, network, "#a/b", "still here")
					reader.stop()
					rest(t.Context(), 1100*time.Millisecond)
					server.Say("wren", "#a/b", "missed")
					reader = startReader(t, path)
					waitForLine(t, reader.chat, network, "#a/b", "missed")
					reader.catchesUp(t, network)
					messages := slices.DeleteFunc(wholeRoom(t, reader.chat, rooms["#a/b"]), func(m domain.Message) bool { return !m.Kind.Conversational() })
					if got := textsOf(messages); !slices.Equal(got, append(want, "still here", "missed")) {
						t.Errorf("#a/b reads %q", got)
					}
				})
			}
		}
	}
}

// The channels are only in soju's own settings, and soju has not left the
// deleted one yet when blabbrr comes back.
func TestRealSojuBringsNoDeletedChannelBackThatItIsStillIn(t *testing.T) {
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
			if err != nil {
				t.Fatal(err)
			}
			both := []string{"#a/b", "#a-b"}
			for _, channel := range append([]string{"#lounge"}, both...) {
				server.Join("wren", channel)
			}
			soju := backlogtest.StartSoju(t, version, "fs", server.Addr(), backlogtest.SojuTalk{})
			path := filepath.Join(t.TempDir(), "chat.db")
			reader := startReader(t, path)
			imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: soju.Address, Username: "silt", Password: "disposable"}, []string{"sim"}, false)
			if err != nil {
				t.Fatal(err)
			}
			network := imported[0].ID
			reader.catchesUp(t, network)
			lounge, err := reader.chat.reader.BufferNamed(t.Context(), network, "#lounge")
			if err != nil {
				t.Fatal(err)
			}
			rooms := make(map[string]domain.BufferID)
			for _, channel := range both {
				if _, err := reader.chat.Send(t.Context(), SendRequest{Buffer: lounge.ID, Text: "/quote JOIN " + channel, ClientTag: "join" + strconv.Itoa(len(rooms))}); err != nil {
					t.Fatal(err)
				}
				holds(t, channel, func() bool { return slices.Contains(server.Members(channel), "silt") })
				server.Say("wren", channel, "hello "+channel)
				waitForLine(t, reader.chat, network, channel, "hello "+channel)
				room, err := reader.chat.reader.BufferNamed(t.Context(), network, channel)
				if err != nil {
					t.Fatal(err)
				}
				rooms[channel] = room.ID
			}
			running, err := reader.chat.running(network)
			if err != nil {
				t.Fatal(err)
			}
			if joined := reader.chat.configOf(running).Channels; slices.ContainsFunc(joined, func(channel domain.ChannelConfig) bool { return slices.Contains(both, channel.Name) }) {
				t.Fatalf("blabbrr has %v in its own settings", joined)
			}
			server.HoldParts()
			if err := reader.chat.DeleteConversation(t.Context(), rooms["#a-b"]); err != nil {
				t.Fatal(err)
			}
			reader.stop()
			rest(t.Context(), 1100*time.Millisecond)
			server.Say("wren", "#a/b", "silt: missed")
			rest(t.Context(), 100*time.Millisecond)
			for range 2 {
				reader = startReader(t, path)
				reader.catchesUp(t, network)
				rest(t.Context(), siftWait+100*time.Millisecond)
				messages := slices.DeleteFunc(wholeRoom(t, reader.chat, rooms["#a/b"]), func(m domain.Message) bool { return !m.Kind.Conversational() })
				if got := textsOf(messages); !slices.Equal(got, []string{"hello #a/b", "silt: missed"}) {
					t.Errorf("#a/b reads %q", got)
				}
				if dash, err := reader.chat.reader.BufferNamed(t.Context(), network, "#a-b"); err == nil {
					if said := slices.DeleteFunc(wholeRoom(t, reader.chat, dash.ID), func(m domain.Message) bool { return !m.Kind.Conversational() }); len(said) > 0 {
						t.Errorf("the deleted channel reads %q", textsOf(said))
					}
				} else if !errors.Is(err, history.ErrNotFound) {
					t.Fatal(err)
				}
				reader.stop()
			}
		})
	}
}

func (r *sojuReader) bufferOf(t *testing.T, id domain.BufferID) domain.Buffer {
	t.Helper()
	buffers, err := r.chat.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.ID == id })
	if at < 0 {
		t.Fatalf("conversation %d is gone", id)
	}
	return buffers[at]
}
