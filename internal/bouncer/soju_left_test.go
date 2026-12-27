package bouncer

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func types(t *testing.T, chat *Bouncer, network domain.NetworkID, room, command string) {
	t.Helper()
	buffer, err := chat.reader.BufferNamed(t.Context(), network, room)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Send(t.Context(), SendRequest{Buffer: buffer.ID, Text: command, ClientTag: rand.Text()}); err != nil {
		t.Fatal(err)
	}
}

func savedChannels(t *testing.T, chat *Bouncer, network domain.NetworkID) []string {
	t.Helper()
	running, err := chat.running(network)
	if err != nil {
		t.Fatal(err)
	}
	return channelNames(chat.configOf(running).Channels)
}

// knownToSoju opens a channel the way an import does: soju is in it and the settings here do not name it.
func (m *awayMove) knownToSoju(t *testing.T, name string) {
	t.Helper()
	types(t, m.b, m.id, "#lounge", "/quote JOIN "+name)
	waitForMembers(t, m.server, name, "silt")
	waitForRoom(t, m.b, m.id, name)
	if slices.Contains(savedChannels(t, m.b, m.id), name) {
		t.Fatalf("%s is in the settings", name)
	}
}

func TestAMoveLeavesOutAChannelOfSojuThatYouLeftWhileItWaited(t *testing.T) {
	for name, tc := range map[string]struct {
		does  func(t *testing.T, m *awayMove)
		joins []string
	}{
		"left": {func(t *testing.T, m *awayMove) { types(t, m.b, m.id, "#side", "/part") }, []string{"#lounge", "#quiet"}},
		"left before a restart": {func(t *testing.T, m *awayMove) {
			types(t, m.b, m.id, "#side", "/part")
			m.server.ReleaseArchive()
			m.stop()
			m.start(t)
		}, []string{"#lounge", "#quiet"}},
		"left and joined again": {func(t *testing.T, m *awayMove) {
			types(t, m.b, m.id, "#side", "/part")
			types(t, m.b, m.id, "#lounge", "/join #side")
		}, []string{"#lounge", "#quiet", "#side"}},
		"left, joined and left": {func(t *testing.T, m *awayMove) {
			types(t, m.b, m.id, "#side", "/part")
			types(t, m.b, m.id, "#lounge", "/join #side")
			types(t, m.b, m.id, "#side", "/part #side")
		}, []string{"#lounge", "#quiet"}},
		"two left at once": {func(t *testing.T, m *awayMove) { types(t, m.b, m.id, "#lounge", "/part #side,#quiet") }, []string{"#lounge"}},
		"two left at once and one joined again": {func(t *testing.T, m *awayMove) {
			types(t, m.b, m.id, "#lounge", "/part #side,#quiet")
			types(t, m.b, m.id, "#lounge", "/join #quiet")
		}, []string{"#lounge", "#quiet"}},
		"nothing left": {func(*testing.T, *awayMove) {}, []string{"#lounge", "#quiet", "#side"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := startAway(t, &simnet.Archive{}, waitLimit)
			m.knownToSoju(t, "#side")
			m.knownToSoju(t, "#unwanted")
			m.knownToSoju(t, "#quiet")
			// A channel that was hidden before the request and is chosen in it counts as chosen.
			types(t, m.b, m.id, "#quiet", "/part")
			m.server.HoldArchive()
			m.old = true
			m.move(t, "#side", "#quiet")
			tc.does(t, m)
			if state := m.movesAs(t); !state.Active() || state.Holds() {
				t.Fatalf("the move is already %s", state)
			}
			m.server.ReleaseArchive()
			if ended := m.ends(t); ended.State != domain.MoveMoved || len(ended.Channels) != 0 {
				t.Fatalf("the move ended as %+v", ended)
			}
			holds(t, fmt.Sprintf("the network to join %q", tc.joins), func() bool {
				saved := savedChannels(t, m.b, m.id)
				slices.Sort(saved)
				return slices.Equal(saved, tc.joins)
			})
			for _, channel := range []string{"#lounge", "#quiet", "#side", "#unwanted"} {
				if in := slices.Contains(m.irc.Members(channel), "silt"); in != slices.Contains(tc.joins, channel) {
					t.Errorf("in %s after the move: %v", channel, in)
				}
			}
		})
	}
}

// TestAMoveTakesARoomThatLetsYouInOnlyWhileItWaits starts with a join that was
// refused, so the settings name a room that the plan does not.
func TestAMoveTakesARoomThatLetsYouInOnlyWhileItWaits(t *testing.T) {
	for name, tc := range map[string]struct {
		does  func(t *testing.T, m *awayMove)
		joins []string
	}{
		"joined with the right key": {func(t *testing.T, m *awayMove) { types(t, m.b, m.id, "#lounge", "/join #locked sesame") }, []string{"#locked", "#lounge"}},
		"joined before a restart": {func(t *testing.T, m *awayMove) {
			types(t, m.b, m.id, "#lounge", "/join #locked sesame")
			waitForMembers(t, m.server, "#locked", "silt")
			m.server.ReleaseArchive()
			m.stop()
			m.start(t)
		}, []string{"#locked", "#lounge"}},
		"still refused and left alone": {func(*testing.T, *awayMove) {}, []string{"#lounge"}},
		"opened a room that was left out": {func(t *testing.T, m *awayMove) {
			if _, err := m.b.Send(t.Context(), SendRequest{Buffer: m.buffer(t, "#lounge").ID, Text: "/join #unwanted", Follow: true, ClientTag: rand.Text()}); err != nil {
				t.Fatal(err)
			}
		}, []string{"#lounge"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := startAway(t, &simnet.Archive{}, waitLimit)
			m.knownToSoju(t, "#unwanted")
			types(t, m.b, m.id, "#lounge", "/join #locked wrong")
			holds(t, "the refused room to be saved", func() bool { return slices.Contains(savedChannels(t, m.b, m.id), "#locked") })
			if slices.Contains(m.server.Members("#locked"), "silt") {
				t.Fatal("the wrong key was good enough")
			}
			m.server.HoldArchive()
			m.old = true
			m.move(t)
			tc.does(t, m)
			if state := m.movesAs(t); !state.Active() || state.Holds() {
				t.Fatalf("the move is already %s", state)
			}
			m.server.ReleaseArchive()
			if ended := m.ends(t); ended.State != domain.MoveMoved || len(ended.Channels) != 0 {
				t.Fatalf("the move ended as %+v", ended)
			}
			holds(t, fmt.Sprintf("the network to join %q", tc.joins), func() bool {
				saved := savedChannels(t, m.b, m.id)
				slices.Sort(saved)
				return slices.Equal(saved, tc.joins)
			})
			for _, channel := range []string{"#locked", "#lounge", "#unwanted"} {
				if in := slices.Contains(m.irc.Members(channel), "silt"); in != slices.Contains(tc.joins, channel) {
					t.Errorf("in %s after the move: %v", channel, in)
				}
			}
		})
	}
}

func TestAMoveOffRealSojuTakesARoomThatLetsYouInOnlyWhileItWaits(t *testing.T) {
	t.Parallel()
	for _, soju := range [][2]string{{"v0.11.1", "db"}, {"v0.11.1", "fs"}, {"v0.8.2", "db"}} {
		t.Run(soju[0]+" "+soju[1], func(t *testing.T) {
			t.Parallel()
			began := time.Now().Add(-30 * 24 * time.Hour).UTC().Truncate(time.Second)
			rig := startRig(t, soju[0], soju[1], simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#locked", Key: "sesame"}}}, backlogtest.SojuTalk{
				Chats: map[string][]spoken{"zephyr": oldTalk("zephyr", "zephyr", 12000, began, 100*time.Second, time.Second)},
			})
			reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
			network := reader.importSim(t, rig.wire.address, false)
			reader.hearsLive(t, network)
			waitForRoom(t, reader.chat, network, "#lounge")
			types(t, reader.chat, network, "#lounge", "/join #locked wrong")
			rest(t.Context(), 3*time.Second)
			request := reader.request(t, network)
			if len(request.Channels) != 1 || request.Channels[0].Name != "#lounge" {
				t.Fatalf("the plan joins %+v", request.Channels)
			}
			if _, err := reader.chat.StartMove(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			types(t, reader.chat, network, "#lounge", "/join #locked sesame")
			waitForMembers(t, rig.server, "#locked", "silt")
			rig.server.Say("zeph", "#locked", "welcome")
			waitForLine(t, reader.chat, network, "#locked", "welcome")
			move := waitForMove(t, reader.chat, network, nil)
			if move.State != domain.MoveMoved || len(move.Channels) > 0 {
				t.Fatalf("the move ended as %+v", move)
			}
			waitForMembers(t, rig.server, "#locked", "silt")
			rig.server.Say("zeph", "#locked", "still here")
			waitForLine(t, reader.chat, network, "#locked", "still here")
		})
	}
}

func TestAMoveOffRealSojuLeavesOutAnImportedChannelThatYouLeft(t *testing.T) {
	t.Parallel()
	for _, soju := range [][2]string{{"v0.11.1", "db"}, {"v0.8.2", "fs"}} {
		for _, stops := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s %s stops %v", soju[0], soju[1], stops), func(t *testing.T) {
				t.Parallel()
				began := time.Now().Add(-30 * 24 * time.Hour).UTC().Truncate(time.Second)
				rig := startRig(t, soju[0], soju[1], simnet.Options{Accounts: map[string]string{"silt": "sesame"}}, backlogtest.SojuTalk{
					Chats: map[string][]spoken{"zephyr": oldTalk("zephyr", "zephyr", 3000, began, 100*time.Second, time.Second)},
				})
				rig.follower.send("JOIN #side")
				waitForMembers(t, rig.server, "#side", "silt")
				path := filepath.Join(t.TempDir(), "chat.db")
				reader := startReader(t, path)
				network := reader.importSim(t, rig.wire.address, false)
				reader.hearsLive(t, network)
				waitForRoom(t, reader.chat, network, "#lounge")
				waitForRoom(t, reader.chat, network, "#side")
				if saved := savedChannels(t, reader.chat, network); len(saved) > 0 {
					t.Fatalf("the import saved %q", saved)
				}
				request := reader.request(t, network)
				if len(request.Channels) != 2 {
					t.Fatalf("the plan joins %+v", request.Channels)
				}
				// The first attempt fails before the pause.
				request.Account, request.AccountPassword = "silt", "wrong"
				if _, err := reader.chat.StartMove(t.Context(), request); err != nil {
					t.Fatal(err)
				}
				types(t, reader.chat, network, "#lounge", "/part #lounge")
				if stops {
					reader.stop()
					reader = startReader(t, path)
				}
				if move := waitForMove(t, reader.chat, network, nil); move.State != domain.MoveFailed || rig.paused(t) {
					t.Fatalf("the first move ended as %+v", move)
				}
				for expired := time.After(sojuWaits); slices.Contains(rig.server.Members("#lounge"), "silt"); {
					select {
					case <-time.After(20 * time.Millisecond):
					case <-expired:
						t.Fatal("soju never left the channel")
					}
				}
				again := reader.request(t, network)
				if len(again.Channels) != 1 || again.Channels[0].Name != "#side" {
					t.Fatalf("the second plan joins %+v", again.Channels)
				}
				if _, err := reader.chat.StartMove(t.Context(), again); err != nil {
					t.Fatal(err)
				}
				types(t, reader.chat, network, "#side", "/part #side")
				if stops {
					reader.stop()
					reader = startReader(t, path)
				}
				if move := waitForMove(t, reader.chat, network, nil); move.State != domain.MoveMoved || len(move.Channels) > 0 {
					t.Fatalf("the second move ended as %+v", move)
				}
				reader.hearsLive(t, network)
				if saved := savedChannels(t, reader.chat, network); len(saved) > 0 {
					t.Errorf("the network joins %q", saved)
				}
				for _, name := range []string{"#lounge", "#side"} {
					if slices.Contains(rig.server.Members(name), "silt") {
						t.Errorf("the move joined %s again", name)
					}
				}
			})
		}
	}
}
