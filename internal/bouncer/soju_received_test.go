package bouncer

import (
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// receives waits until blabbrr has answered the ping that came after a message.
func (m *awayMove) receives(t *testing.T, nick, target, text string) {
	t.Helper()
	m.irc.Say(nick, target, text)
	holds(t, "blabbrr to receive "+text, func() bool { return slices.Contains(m.irc.Confirmed(), text) })
}

func (m *awayMove) goesDirect(t *testing.T) {
	t.Helper()
	holds(t, "the direct connection to join", func() bool { return slices.Contains(m.irc.Members("#lounge"), "silt") })
}

func (m *awayMove) movesAs(t *testing.T) domain.SojuMoveState {
	t.Helper()
	record, err := m.b.reader.SojuMove(t.Context(), m.id)
	if err != nil {
		t.Fatal(err)
	}
	return record.State
}

// failsToLook lets the move fail because soju does not answer the last look.
func (m *awayMove) failsToLook(t *testing.T) {
	t.Helper()
	holds(t, "the network to go back", func() bool { return m.movesAs(t) == domain.MoveReturning })
	m.signsIn = nil
	m.server.ReleaseArchive()
	if ended := m.ends(t); ended.State != domain.MoveFailed {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.catchesUp(t)
}

func (m *awayMove) goesOnWithACopy(t *testing.T) {
	t.Helper()
	copied := filepath.Join(t.TempDir(), "chat.db")
	for from, to := range map[string]string{m.path: copied, m.path + "-wal": copied + "-wal", filepath.Join(filepath.Dir(m.path), "blabbrr.key"): filepath.Join(filepath.Dir(copied), "blabbrr.key")} {
		blob, err := os.ReadFile(from)
		if err == nil {
			err = os.WriteFile(to, blob, 0o600) //nolint:gosec // G703: a file of this test
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	m.stop()
	m.path = copied
	m.start(t)
}

func TestWhatTheDirectConnectionReceivedIsSavedOnceHoweverItGoesOn(t *testing.T) {
	for name, tc := range map[string]struct {
		goesOn func(t *testing.T, m *awayMove, broken *atomic.Bool)
		ends   domain.SojuMoveState
	}{
		"it moves": {func(*testing.T, *awayMove, *atomic.Bool) {}, domain.MoveMoved},
		"the direct connection breaks": {func(t *testing.T, m *awayMove, _ *atomic.Bool) {
			m.irc.DropConnections()
			holds(t, "the direct connection to end", func() bool { return !slices.Contains(m.irc.Members("#lounge"), "silt") })
		}, domain.MoveMoved},
		"blabbrr stops": {func(t *testing.T, m *awayMove, _ *atomic.Bool) {
			m.stop()
			m.start(t)
		}, domain.MoveMoved},
		"blabbrr is killed": {func(t *testing.T, m *awayMove, _ *atomic.Bool) { m.goesOnWithACopy(t) }, domain.MoveMoved},
		"soju cannot read its messages": {func(t *testing.T, m *awayMove, broken *atomic.Bool) {
			broken.Store(true)
			m.server.ReleaseArchive()
			holds(t, "the network to go back", func() bool { return !m.movesAs(t).Active() || m.movesAs(t) == domain.MoveReturning })
			broken.Store(false)
		}, domain.MoveFailed},
	} {
		t.Run(name, func(t *testing.T) {
			var broken atomic.Bool
			m := startAway(t, &simnet.Archive{Refuses: func([]string) string {
				if broken.Load() {
					return "database is locked"
				}
				return ""
			}}, time.Second)
			m.server.Say("zeph", "#lounge", "before")
			m.reads(t, "#lounge", "before")
			m.signsIn = func() {
				if m.server.Paused("sim") {
					m.server.HoldArchive()
				}
			}
			m.move(t)
			m.goesDirect(t)
			m.receives(t, "zeph", "#lounge", "said directly")
			m.receives(t, "wren", "silt", "said to you")
			if state := m.movesAs(t); state != domain.MoveConnecting {
				t.Fatalf("the move is %s", state)
			}
			m.signsIn = nil
			tc.goesOn(t, m, &broken)
			m.server.ReleaseArchive()
			if ended := m.ends(t); ended.State != tc.ends {
				t.Fatalf("the move ended as %+v", ended)
			}
			if tc.ends == domain.MoveMoved {
				m.receives(t, "zeph", "#lounge", "after")
			} else {
				m.server.Say("zeph", "#lounge", "after")
			}
			m.reads(t, "#lounge", "before", "said directly", "after")
			m.reads(t, "wren", "said to you")
		})
	}
}

func TestDirectMessagesHideNothingThatADetachedChannelGotBefore(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, 300*time.Millisecond, "#quiet")
	m.server.ShiftClock(-10 * time.Minute)
	m.server.Say("fern", "#quiet", "before")
	m.reads(t, "#quiet", "before")
	m.server.Detach("#quiet")
	m.signsIn = func() {
		if m.server.Paused("sim") {
			m.server.Straggle("fern", "#quiet", "missed")
			m.server.HoldArchive()
		}
	}
	m.move(t, "#quiet")
	m.goesDirect(t)
	m.receives(t, "fern", "#quiet", "said directly")
	m.failsToLook(t)
	m.b.options.Move.Patience = waitLimit
	m.move(t, "#quiet")
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.reads(t, "#quiet", "before", "said directly", "missed")
}

func TestOldMessagesStillFitAfterAFailedMoveReceivedSome(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		began := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
		var old []string
		archive.Chats = make(map[string][]simnet.Archived)
		for i := range 30 {
			old = append(old, "old "+string(rune('a'+i%26))+string(rune('a'+i/26)))
			archive.Chats["#lounge"] = append(archive.Chats["#lounge"], simnet.Archived{At: began.Add(time.Duration(i) * time.Minute), Nick: "zeph", Text: old[i]})
		}
		m := startAway(t, archive, 300*time.Millisecond)
		m.server.Say("zeph", "#lounge", "before")
		m.reads(t, "#lounge", "before")
		m.signsIn = func() {
			if m.server.Paused("sim") {
				m.server.HoldArchive()
			}
		}
		m.move(t)
		m.goesDirect(t)
		m.receives(t, "zeph", "#lounge", "said directly")
		m.failsToLook(t)
		m.server.Say("zeph", "#lounge", "back in soju")
		m.reads(t, "#lounge", "before", "said directly", "back in soju")
		m.old, m.b.options.Move.Patience = true, waitLimit
		m.moves(t)
		m.reads(t, "#lounge", append(old, "before", "said directly", "back in soju")...)
	})
}

func TestAMoveKeepsWhatYouJoinAndLeaveWhileItWaits(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, waitLimit, "#quiet", "#ignored")
	m.server.HoldArchive()
	m.old = true
	m.move(t, "#quiet")
	if err := m.b.Join(t.Context(), m.id, "#new", "sesame"); err != nil {
		t.Fatal(err)
	}
	waitForMembers(t, m.server, "#new", "silt")
	m.server.Say("zeph", "#new", "welcome")
	m.reads(t, "#new", "welcome")
	if err := m.b.Part(t.Context(), m.id, "#quiet", ""); err != nil {
		t.Fatal(err)
	}
	m.server.ReleaseArchive()
	if ended := m.ends(t); ended.State != domain.MoveMoved || len(ended.Channels) != 0 {
		t.Fatalf("the move ended as %+v", ended)
	}
	running, err := m.b.running(m.id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, channel := range m.b.configOf(running).Channels {
		names = append(names, channel.Name)
	}
	if !slices.Equal(names, []string{"#lounge", "#new"}) {
		t.Errorf("the network joins %q", names)
	}
	m.receives(t, "zeph", "#new", "still here")
	m.reads(t, "#new", "welcome", "still here")
	if members := m.irc.Members("#quiet"); slices.Contains(members, "silt") {
		t.Errorf("the move joined the channel again that was left: %q", members)
	}
}

func TestAChannelJoinedDuringAMoveStopsItBeforeThePauseWhenItNeedsAnInvite(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{Modes: map[string]string{"#secret": "+i"}, Archive: &simnet.Archive{Live: true}}, simnet.Options{}, quickMoves(waitLimit))
	l.soju.HoldArchive()
	l.request.OldMessages = true
	l.start(t)
	if err := l.bouncer.Join(t.Context(), l.network, "#secret", ""); err != nil {
		t.Fatal(err)
	}
	waitForMembers(t, l.soju, "#secret", "silt")
	l.soju.ReleaseArchive()
	move := l.reaches(t, domain.MoveFailed)
	if len(move.Channels) != 1 || move.Channels[0].Name != "#secret" || move.Channels[0].Needs != domain.NeedsInvite || l.soju.Paused("sim") {
		t.Errorf("the move ended as %+v", move)
	}
}

func TestAMoveWithoutOldMessagesLeavesThoseOfADetachedChannelInSoju(t *testing.T) {
	week := time.Now().AddDate(0, 0, -7)
	m := startAway(t, &simnet.Archive{Detached: []string{"#quiet"}, Chats: map[string][]simnet.Archived{"#quiet": {{At: week, Nick: "fern", Text: "a week ago"}}}}, waitLimit)
	m.server.Say("fern", "#quiet", "new")
	m.moves(t)
	m.reads(t, "#quiet", "new")
}
