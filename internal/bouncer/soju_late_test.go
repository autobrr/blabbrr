package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type awayMove struct {
	*awaySoju
	irc *simnet.Server
	// signsIn runs when the direct connection begins.
	signsIn func()
	// joins runs when it asks to be let into the channels.
	joins func()
	nick  string
	old   bool
}

func startAway(t *testing.T, archive *simnet.Archive, patience time.Duration, channels ...string) *awayMove {
	t.Helper()
	archive.Live = true
	s := sojuThatKeeps(t, archive, func(config *domain.NetworkConfig) {
		for _, name := range channels {
			config.Channels = append(config.Channels, domain.ChannelConfig{Name: name})
		}
	})
	s.options.Move, s.options.SojuPatience = MoveTiming{Retry: 20 * time.Millisecond, Patience: patience}, patience
	m := &awayMove{awaySoju: s, nick: "silt"}
	var err error
	m.irc, err = simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Receipts: true, Registration: func(command string, _ []string) {
		if command == "USER" && m.signsIn != nil {
			m.signsIn()
		}
		if command == "JOIN" && m.joins != nil {
			m.joins()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	s.start(t)
	s.catchesUp(t)
	return m
}

func (m *awayMove) move(t *testing.T, channels ...string) {
	t.Helper()
	request := MoveRequest{Network: m.id, Address: m.irc.Addr(), Nick: m.nick, Channels: []MoveChannel{{Name: "#lounge"}}, OldMessages: m.old}
	for _, name := range channels {
		request.Channels = append(request.Channels, MoveChannel{Name: name})
	}
	if _, err := m.b.StartMove(t.Context(), request); err != nil {
		t.Fatal(err)
	}
}

func (m *awayMove) ends(t *testing.T) domain.SojuMove {
	t.Helper()
	var ended domain.SojuMove
	holds(t, "the move to end", func() bool {
		record, err := m.b.reader.SojuMove(t.Context(), m.id)
		if err != nil {
			t.Fatal(err)
		}
		ended = record.SojuMove
		return !ended.State.Active()
	})
	return ended
}

func (m *awayMove) moves(t *testing.T) {
	t.Helper()
	m.move(t)
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Fatalf("the move ended as %+v", ended)
	}
}

func (m *awayMove) staysClosedAndRead(t *testing.T, name string) {
	t.Helper()
	room, err := m.b.reader.BufferNamed(t.Context(), m.id, name)
	if err != nil {
		t.Fatal(err)
	}
	// Only the whole room has its counts.
	if room, err = m.b.reader.Buffer(t.Context(), room.ID); err != nil {
		t.Fatal(err)
	}
	if !room.Closed || room.Unread != 0 || room.Mentions != 0 {
		t.Errorf("%s has %d unread messages and %d mentions, and closed is %v", name, room.Unread, room.Mentions, room.Closed)
	}
}

func TestAMoveBringsWhatDetachedChannelsGotWithoutShowingThem(t *testing.T) {
	for name, textLogs := range map[string]bool{"database": false, "text logs": true} {
		t.Run(name, func(t *testing.T) {
			m := startAway(t, &simnet.Archive{TextLogs: textLogs, Blocked: []string{"rook"}}, waitLimit)
			m.server.Detach("#quiet")
			m.server.Say("rook", "#quiet", "unwanted")
			for i := range 1500 {
				m.server.ShiftClock(10 * time.Millisecond)
				m.server.Say("fern", "#quiet", "silt: "+strconv.Itoa(i))
			}
			events := m.b.hub.SubscribeTo(1<<12, func(event domain.Event) bool {
				_, said := event.(domain.MessageAppended)
				_, moves := event.(domain.SojuMoveChanged)
				return said || moves
			})
			defer events.Close()
			m.moves(t)
			said := m.room(t, "#quiet")
			for i, message := range said {
				if message.Text != "silt: "+strconv.Itoa(i) || message.Highlight {
					t.Fatalf("message %d is %+v", i, message)
				}
			}
			if len(said) != 1500 {
				t.Errorf("the channel has %d messages", len(said))
			}
			m.staysClosedAndRead(t, "#quiet")
			read := 0
			for done := false; !done; {
				select {
				case event := <-events.Events():
					if changed, ok := event.(domain.SojuMoveChanged); ok {
						read, done = max(read, changed.Move.Fetched), !changed.Move.State.Active()
					}
				case <-time.After(waitLimit):
					t.Fatal("the end of the move was never told")
				}
			}
			if read < 900 {
				t.Errorf("clients heard of %d messages while the move fetched them", read)
			}
		})
	}
}

func TestADetachedChannelKeepsItsNameNextToTheOneInItsFile(t *testing.T) {
	for attached, detached := range map[string]string{"#a/b": "#a-b", "#a-b": "#a/b"} {
		t.Run(detached[1:], func(t *testing.T) {
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				archive.Detached = []string{detached}
				m := startAway(t, archive, waitLimit, attached)
				m.server.Say("fern", detached, "older")
				m.server.ShiftClock(5 * time.Minute)
				m.server.Say("zeph", attached, "hello")
				m.reads(t, attached, "hello")
				m.moves(t)
				m.reads(t, attached, "hello")
				m.reads(t, detached, "older")
			})
		})
	}
}

func TestADeletedDetachedChannelStaysGoneUntilSomethingArrivesThere(t *testing.T) {
	for name, check := range map[string]struct {
		attached, detached, said, in string
		back                         bool
	}{
		"a slash next to a dash":    {"#a-b", "#a/b", "wren", "#a-b", false},
		"a dash next to a slash":    {"#a/b", "#a-b", "wren", "#a/b", false},
		"somebody who is blocked":   {"#other", "#quiet", "rook", "#quiet", false},
		"somebody who can be heard": {"#other", "#quiet", "wren", "#quiet", true},
	} {
		t.Run(name, func(t *testing.T) {
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				archive.Detached, archive.Blocked = []string{check.detached}, []string{"rook"}
				m := startAway(t, archive, waitLimit, check.attached)
				m.isIn(t, check.attached)
				room, err := perform(t.Context(), m.b, func(ctx context.Context) (domain.Buffer, error) {
					return m.b.hiddenRoom(ctx, m.id, check.detached)
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := m.b.DeleteConversation(t.Context(), room.ID); err != nil {
					t.Fatal(err)
				}
				m.server.ShiftClock(5 * time.Second)
				m.server.Say(check.said, check.in, "later")
				if check.in == check.attached {
					m.reads(t, check.attached, "later")
				}
				m.moves(t)
				if check.in == check.attached {
					m.reads(t, check.attached, "later")
				}
				room, err = m.b.reader.BufferNamed(t.Context(), m.id, check.detached)
				if !check.back {
					if !errors.Is(err, history.ErrNotFound) {
						t.Errorf("the deleted channel came back as %+v: %v", room, err)
					}
					return
				}
				m.reads(t, check.detached, "later")
				m.staysClosedAndRead(t, check.detached)
			})
		})
	}
}

func TestADetachedChannelIsReadAfterASecondAttempt(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		m := startAway(t, archive, waitLimit)
		m.server.Detach("#quiet")
		m.server.Say("fern", "#quiet", "silt: hello")
		backlogtest.Alter(t, m.path, `CREATE TRIGGER refuse BEFORE UPDATE OF read_upto ON buffers BEGIN SELECT RAISE(ABORT,'refused'); END`)
		m.move(t)
		m.reads(t, "#quiet", "silt: hello")
		// The channel is marked read right after its messages are saved.
		rest(t.Context(), 100*time.Millisecond)
		backlogtest.Alter(t, m.path, `DROP TRIGGER refuse`)
		if ended := m.ends(t); ended.State != domain.MoveMoved {
			t.Fatalf("the move ended as %+v", ended)
		}
		m.reads(t, "#quiet", "silt: hello")
		m.staysClosedAndRead(t, "#quiet")
	})
}

func TestAMoveStopsWhenSojuDoesNotNameItsDetachedChannels(t *testing.T) {
	always := func() bool { return true }
	for name, upstream := range map[string]simnet.Upstream{
		"no answer":     {HidesChannels: always},
		"a part of all": {ChattersOverChannels: always, Channels: []string{"#lounge [joined]", "#away [joined, detached]"}},
	} {
		t.Run(name, func(t *testing.T) {
			upstream.Archive = &simnet.Archive{Live: true}
			l := startLeaving(t, upstream, simnet.Options{}, quickMoves(300*time.Millisecond))
			l.start(t)
			if ended := l.reaches(t, domain.MoveFailed); !strings.Contains(ended.Reason, "which channels are detached") {
				t.Errorf("the move ended as %+v", ended)
			}
			if l.soju.Paused("sim") {
				t.Error("the network is paused in soju")
			}
		})
	}
}

func TestAMoveAsksAgainForTheDetachedChannels(t *testing.T) {
	for name, channels := range map[string][]string{
		"channels":    {"#lounge [joined]", "#away [joined, detached]"},
		"no channels": {"No channel configured."},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int64
			archive := &simnet.Archive{Live: true}
			l := startLeaving(t, simnet.Upstream{Channels: channels, Archive: archive, ChattersOverChannels: func() bool { return asked.Add(1) <= 4 }}, simnet.Options{}, quickMoves(waitLimit))
			if len(channels) > 1 {
				l.soju.Detach("#away")
				l.soju.Say("fern", "#away", "over here")
			}
			l.start(t)
			l.reaches(t, domain.MoveMoved)
			if asked.Load() <= 4 {
				t.Errorf("soju was asked %d times", asked.Load())
			}
			if len(channels) > 1 {
				room, err := l.bouncer.reader.BufferNamed(t.Context(), l.network, "#away")
				if err != nil {
					t.Fatal(err)
				}
				if said := textsOf(wholeRoom(t, l.bouncer, room.ID)); !slices.Contains(said, "over here") {
					t.Errorf("the detached channel has %q", said)
				}
			}
		})
	}
}

func TestAMoveGoesBackWhenTheLastLookDoesNotNameTheDetachedChannels(t *testing.T) {
	var direct atomic.Bool
	l := startLeaving(t, simnet.Upstream{Archive: &simnet.Archive{Live: true}, ChattersOverChannels: direct.Load}, simnet.Options{Registration: func(command string, _ []string) {
		// Only the connection that takes over joins a channel.
		if command == "JOIN" {
			direct.Store(true)
		}
	}}, quickMoves(300*time.Millisecond))
	l.start(t)
	if ended := l.reaches(t, domain.MoveFailed); !direct.Load() || !strings.Contains(ended.Reason, "which channels are detached") || ended.Paused {
		t.Errorf("the move ended as %+v", ended)
	}
	if l.soju.Paused("sim") {
		t.Error("the network is paused in soju")
	}
}

func TestAMoveBringsWhatSojuStoredAfterItSaidThatTheNetworkIsOff(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, waitLimit, "#quiet")
	m.server.Say("zeph", "#lounge", "before")
	m.reads(t, "#lounge", "before")
	m.server.Detach("#quiet")
	m.signsIn = func() {
		m.server.Straggle("zeph", "#lounge", "late")
		m.server.Straggle("wren", "silt", "hello")
		m.server.Straggle("fern", "#quiet", "nobody sees this")
	}
	m.moves(t)
	m.reads(t, "#lounge", "before", "late")
	m.reads(t, "wren", "hello")
	m.reads(t, "#quiet", "nobody sees this")
}

func TestTheWayBackBringsWhatSojuStoredAfterItSaidThatTheNetworkIsOff(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, waitLimit)
	m.server.Say("zeph", "#lounge", "before")
	m.reads(t, "#lounge", "before")
	m.irc.Hold("silt")
	m.b.options.Move.Patience = 300 * time.Millisecond
	m.signsIn = func() {
		if m.server.Paused("sim") {
			m.server.Straggle("zeph", "#lounge", "late")
			m.server.ShiftClock(5 * time.Minute)
			m.server.Resume("sim")
			m.server.Say("zeph", "#lounge", "somebody turned it on again")
		}
	}
	m.move(t)
	if ended := m.ends(t); ended.State != domain.MoveFailed {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.reads(t, "#lounge", "before", "somebody turned it on again", "late")
}

func (m *awayMove) bringsOldMessages(t *testing.T) {
	t.Helper()
	if _, err := m.b.BringOldMessages(t.Context(), m.id); err != nil {
		t.Fatal(err)
	}
}

func (m *awayMove) hasOldMessages(t *testing.T) {
	t.Helper()
	holds(t, "the old messages to be in place", func() bool {
		job, err := m.b.reader.SojuJob(t.Context(), m.id)
		if err != nil {
			t.Fatal(err)
		}
		return job.State == domain.SojuDone
	})
}

func TestOldMessagesMeetWhatSojuStoredWhileAnotherClientPausedTheNetwork(t *testing.T) {
	said := []string{"ok", "one", "ok", "two", "ok"}
	for name, late := range map[string][]string{"other words": {"three"}, "the same words": {"ok"}, "several": {"three", "ok", "ok"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				m := startAway(t, archive, waitLimit)
				for _, text := range said {
					m.server.Say("zeph", "#lounge", text)
				}
				m.server.Say("wren", "silt", "hello")
				m.reads(t, "#lounge", said...)
				m.reads(t, "wren", "hello")
				m.server.Pause("sim")
				for _, text := range late {
					m.server.Straggle("zeph", "#lounge", text)
				}
				m.server.Straggle("wren", "silt", "hello")
				m.server.Straggle("fern", "silt", "are you there")
				m.bringsOldMessages(t)
				m.hasOldMessages(t)
				m.reads(t, "#lounge", slices.Concat(said, late)...)
				m.reads(t, "wren", "hello", "hello")
				m.reads(t, "fern", "are you there")
				rooms, err := m.b.reader.Buffers(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				for _, room := range rooms {
					if room.Name == "#lounge" && room.Unread != len(said)+len(late) {
						t.Errorf("the channel has %d unread messages", room.Unread)
					}
				}
			})
		})
	}
}

func TestOldMessagesMeetWhatSojuStoredWhenTheNetworkPausesDuringTheFetch(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		asked := make(chan struct{})
		var fetching atomic.Bool
		ask := sync.OnceFunc(func() { close(asked) })
		archive.Asked = func(request []string) {
			if fetching.Load() && request[0] == "BETWEEN" {
				ask()
			}
		}
		m := startAway(t, archive, waitLimit)
		m.server.Say("zeph", "#lounge", "ok")
		m.server.Say("zeph", "#lounge", "one")
		m.reads(t, "#lounge", "ok", "one")
		fetching.Store(true)
		m.server.HoldArchive()
		m.bringsOldMessages(t)
		holds(t, "the job to list the chats", func() bool {
			m.server.ReleaseArchive()
			m.server.HoldArchive()
			select {
			case <-asked:
				return true
			default:
				return false
			}
		})
		m.server.Pause("sim")
		m.server.Straggle("zeph", "#lounge", "ok")
		m.server.ReleaseArchive()
		m.hasOldMessages(t)
		m.reads(t, "#lounge", "ok", "one", "ok")
	})
}

func TestOldMessagesLookOnceForWhatSojuNeverSends(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		archive.Blocked = []string{"rook"}
		m := startAway(t, archive, waitLimit, "#quiet")
		m.server.Detach("#quiet")
		m.server.Say("fern", "#quiet", "nobody hears this")
		m.server.Say("rook", "#lounge", "unwanted")
		m.server.Say("rook", "silt", "unwanted")
		m.server.Say("zeph", "#lounge", "hello")
		m.reads(t, "#lounge", "hello")
		before := m.signIns.Load()
		m.bringsOldMessages(t)
		m.hasOldMessages(t)
		if times := m.signIns.Load() - before; times != 2 {
			t.Errorf("blabbrr signed in to soju %d times, want once for the job and once for the look", times)
		}
	})
}

func TestTheLastLookStartsOverWhenOneAlreadyRuns(t *testing.T) {
	listed := make(chan struct{})
	var paused atomic.Bool
	list := sync.OnceFunc(func() { close(listed) })
	m := startAway(t, &simnet.Archive{Asked: func(request []string) {
		if paused.Load() && request[0] == "TARGETS" {
			list()
		}
	}}, waitLimit)
	m.server.Say("zeph", "#lounge", "before")
	m.reads(t, "#lounge", "before")
	begin := sync.OnceFunc(func() {
		paused.Store(true)
		m.server.DropConnections()
		select {
		case <-listed:
		case <-time.After(waitLimit):
			t.Error("the catch-up did not begin")
		}
		m.server.HoldArchive()
		m.server.Straggle("wren", "silt", "hello")
		time.AfterFunc(300*time.Millisecond, m.server.ReleaseArchive)
	})
	m.signsIn = func() {
		if m.server.Paused("sim") {
			begin()
		}
	}
	m.moves(t)
	m.reads(t, "wren", "hello")
}

func TestAFailedMoveOfAPausedNetworkCanBeTriedAgain(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, waitLimit)
	m.b.options.Move.Patience = 300 * time.Millisecond
	m.server.Pause("sim")
	m.irc.Hold("silt")
	m.move(t)
	if ended := m.ends(t); ended.State != domain.MoveFailed || !m.server.Paused("sim") {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.nick, m.b.options.Move.Patience = "another", waitLimit
	m.moves(t)
}

func TestAChannelThatDetachesGoesOnWhereItStopped(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, waitLimit, "#quiet")
	m.server.Say("fern", "#quiet", "before")
	m.reads(t, "#quiet", "before")
	m.server.Detach("#quiet")
	m.server.Say("fern", "#quiet", "after")
	m.moves(t)
	m.reads(t, "#quiet", "before", "after")
}

func TestAMoveWaitsForWhatABrokenConnectionMissed(t *testing.T) {
	var broken atomic.Bool
	m := startAway(t, &simnet.Archive{Refuses: func([]string) string {
		if broken.Load() {
			return "database is locked"
		}
		return ""
	}}, waitLimit)
	m.server.Say("zeph", "#lounge", "before")
	m.reads(t, "#lounge", "before")
	broken.Store(true)
	m.server.DropConnections()
	for i := range 3 {
		m.server.Say("zeph", "#lounge", "missed "+strconv.Itoa(i))
	}
	m.move(t)
	holds(t, "the network to come back to soju", func() bool { return slices.Contains(m.server.Members("#lounge"), "silt") })
	if m.server.Paused("sim") {
		t.Error("the network was paused before its messages arrived")
	}
	broken.Store(false)
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Errorf("the move ended as %+v", ended)
	}
	m.reads(t, "#lounge", "before", "missed 0", "missed 1", "missed 2")
}

func TestAMoveThatCannotGetAllMessagesLeavesTheNetworkInSoju(t *testing.T) {
	var broken, breaks, unreadable atomic.Bool
	for name, tc := range map[string]struct {
		trouble func(*awayMove)
		reason  string
	}{
		"soju cannot read them": {func(*awayMove) { broken.Store(true) }, "soju could not read its newest messages, so blabbrr could not check that all of them are here. Check soju’s server logs and try again."},
		"soju cannot read one chat": {func(m *awayMove) {
			m.server.Say("zeph", "#lounge", "before")
			m.reads(t, "#lounge", "before")
			unreadable.Store(true)
		}, "soju could not read the newest messages from #lounge, so blabbrr could not check that all of them are here. Check soju’s server logs and try again."},
		"the connection breaks": {func(*awayMove) { breaks.Store(true) }, "keeps breaking"},
	} {
		t.Run(name, func(t *testing.T) {
			broken.Store(false)
			breaks.Store(false)
			unreadable.Store(false)
			patience := 300 * time.Millisecond
			archive := &simnet.Archive{Refuses: func(request []string) string {
				if broken.Load() || breaks.Load() || unreadable.Load() && slices.Contains(request, "#lounge") {
					return "database is locked"
				}
				return ""
			}}
			if name == "the connection breaks" {
				patience = waitLimit
			}
			m := startAway(t, archive, patience)
			tc.trouble(m)
			m.server.DropConnections()
			m.move(t)
			var ended domain.SojuMove
			for signIns := m.signIns.Load(); ; {
				record, err := m.b.reader.SojuMove(t.Context(), m.id)
				if err != nil {
					t.Fatal(err)
				}
				if ended = record.SojuMove; !ended.State.Active() {
					break
				}
				if now := m.signIns.Load(); breaks.Load() && now != signIns && slices.Contains(m.server.Members("#lounge"), "silt") {
					rest(t.Context(), 100*time.Millisecond)
					signIns = now
					m.server.DropConnections()
				}
				rest(t.Context(), time.Millisecond)
			}
			if ended.State != domain.MoveFailed || !strings.Contains(ended.Reason, tc.reason) || m.server.Paused("sim") {
				t.Errorf("the move ended as %+v, paused %t", ended, m.server.Paused("sim"))
			}
		})
	}
}

// keepsRefusing checks that a move which could not get everything does not
// succeed later without it, and that a new attempt leaves soju connected.
func (m *awayMove) keepsRefusing(t *testing.T, ended domain.SojuMove, reason string) {
	t.Helper()
	refused := func(when string) {
		if ended.State != domain.MoveFailed || !strings.Contains(ended.Reason, reason) || ended.Paused || m.server.Paused("sim") {
			t.Fatalf("the move %s ended as %+v", when, ended)
		}
	}
	refused("before a new attempt")
	var paused atomic.Bool
	m.joins = func() { paused.Store(true) }
	m.move(t)
	ended = m.ends(t)
	refused("after a new attempt")
	m.stop()
	m.start(t)
	m.catchesUp(t)
	m.move(t)
	ended = m.ends(t)
	refused("after a restart")
	if m.joins = nil; paused.Load() {
		t.Error("a new attempt joined the channels directly before it looked for the missing messages")
	}
}

func TestAMoveNeedsEveryChatThatSojuHas(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		m := startAway(t, archive, waitLimit)
		var once sync.Once
		at := time.Now().Truncate(time.Second)
		m.signsIn = func() {
			once.Do(func() {
				for i := range 1001 {
					name := fmt.Sprint("friend", i)
					m.server.Keep(name, simnet.Archived{At: at, Nick: name, Text: "hi"})
				}
			})
		}
		m.move(t)
		m.keepsRefusing(t, m.ends(t), "in more conversations than it can list")
		for i := range 10 {
			name := fmt.Sprint("friend", i)
			m.server.Keep(name, simnet.Archived{At: at.Add(time.Second), Nick: name, Text: "again"})
		}
		m.moves(t)
		for i := range 1001 {
			if said := m.room(t, fmt.Sprint("friend", i)); len(said) == 0 {
				t.Fatalf("friend%d has no message", i)
			}
		}
	})
}

func TestAMoveChecksWhatAnUnclearAnswerLeftOpen(t *testing.T) {
	for _, detached := range []int{0, 1000} {
		t.Run(strconv.Itoa(detached), func(t *testing.T) {
			t.Parallel()
			archive := &simnet.Archive{}
			for i := range detached {
				archive.Detached = append(archive.Detached, fmt.Sprint("#away", i))
			}
			m := startAway(t, archive, waitLimit)
			m.stop()
			now := time.Now().Truncate(time.Second)
			for _, name := range archive.Detached {
				m.server.Keep(name, simnet.Archived{At: now, Nick: "zeph", Text: "unseen"})
			}
			m.server.Keep("wren", simnet.Archived{At: now.Add(time.Second), Nick: "wren", Text: "missed"})
			m.chatters.Store(true)
			m.start(t)
			m.catchesUp(t)
			m.lacks(t, "", true)
			m.chatters.Store(false)
			if detached > 0 {
				m.move(t)
				m.keepsRefusing(t, m.ends(t), "in more conversations than it can list")
				return
			}
			m.moves(t)
			m.reads(t, "wren", "missed")
		})
	}
}

func TestARefusedMessageOfADetachedChannelIsFetchedAgain(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		m := startAway(t, archive, waitLimit, "#quiet")
		m.server.ShiftClock(-10 * time.Minute)
		m.server.Say("zeph", "#quiet", "attached")
		m.server.ShiftClock(10 * time.Minute)
		holds(t, "the live message", func() bool {
			room, err := m.b.reader.BufferNamed(t.Context(), m.id, "#quiet")
			return err == nil && slices.Contains(textsOf(wholeRoom(t, m.b, room.ID)), "attached")
		})
		m.server.Detach("#quiet")
		for i, text := range []string{"one", "two", "three"} {
			m.server.Keep("#quiet", simnet.Archived{At: time.Now().Truncate(time.Second).Add(time.Duration(i-3) * 2 * time.Minute), Nick: "zeph", Text: text})
		}
		m.refuses(t, "two")
		m.move(t)
		holds(t, "the message to be refused", func() bool {
			short := false
			m.do(t, func(c *catchUp) { _, short = c.mark.Chats.Short["#quiet"] })
			return short
		})
		backlogtest.Alter(t, m.path, `DROP TRIGGER refuse`)
		if ended := m.ends(t); ended.State != domain.MoveMoved {
			t.Errorf("the move ended as %+v", ended)
		}
		texts := textsOf(m.room(t, "#quiet"))
		if slices.Sort(texts); !slices.Equal(texts, []string{"attached", "one", "three", "two"}) {
			t.Errorf("#quiet has %q", texts)
		}
	})
}

func TestAMoveNeedsEveryMessageOfACrowdedSecond(t *testing.T) {
	for _, chat := range []string{"#lounge", "#quiet"} {
		for name, crowd := range map[string]struct {
			said, kept int
			ids, moves bool
		}{
			"a short answer":      {said: 999, kept: 999, moves: true},
			"proven by IDs":       {said: 1001, kept: 1001, ids: true, moves: true},
			"nothing to prove it": {said: 1000, kept: 1000},
			"too many with IDs":   {said: 2500, kept: 1900, ids: true},
		} {
			t.Run(chat[1:]+" "+name, func(t *testing.T) {
				t.Parallel()
				m := startAway(t, &simnet.Archive{TextLogs: !crowd.ids}, waitLimit, "#quiet")
				m.server.Detach("#quiet")
				var once sync.Once
				m.signsIn = func() {
					once.Do(func() {
						at := time.Now().Truncate(time.Second)
						for i := range crowd.said {
							said := simnet.Archived{At: at, Nick: "zeph", Text: strconv.Itoa(i)}
							if crowd.ids {
								said.MsgID = "crowd" + said.Text
							}
							m.server.Keep(chat, said)
						}
					})
				}
				m.move(t)
				ended := m.ends(t)
				if !crowd.moves {
					m.keepsRefusing(t, ended, "more messages from one second in "+chat)
				} else if ended.State != domain.MoveMoved {
					t.Errorf("the move ended as %+v", ended)
				}
				if texts := textsOf(m.room(t, chat)); len(texts) != crowd.kept || texts[0] != "0" || texts[len(texts)-1] != strconv.Itoa(crowd.said-1) {
					t.Errorf("%s has %d messages, want %d with both ends", chat, len(texts), crowd.kept)
				}
				if !crowd.moves {
					m.deletes(t, chat)
					m.moves(t)
				}
			})
		}
	}
}

func TestAGapEndsWithTheMessagesThatWereDeleted(t *testing.T) {
	c := &catchUp{mark: history.SojuMark{Chats: history.MarkedChats{Deleted: map[string]domain.UnixMilli{"#quiet": 10_500}}}}
	for at, deleted := range map[domain.UnixMilli]bool{10_000: true, 10_500: true, 10_501: false, 11_000: false} {
		page := ircconn.OldPage{Name: "#quiet", Lines: []ircconn.Line{{Kind: domain.KindMessage, Target: "#quiet", Nick: "zeph", Text: "hi", Time: time.UnixMilli(int64(at))}}}
		c.deletedOld("#quiet", &page)
		if gone, all := len(page.Lines) == 0, c.deletedAll("#quiet", at); gone != deleted || all != deleted {
			t.Errorf("at %d the message is deleted: %v, and the gap: %v", at, gone, all)
		}
	}
}

func TestAMoveWithOldMessagesEndsAtOnceAfterAnOfflineImport(t *testing.T) {
	var refuses atomic.Bool
	asked := make(chan struct{}, 1)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", time.Now().Add(-90*24*time.Hour), "old %d")}, Refuses: func([]string) string {
		if !refuses.Load() {
			return ""
		}
		select {
		case asked <- struct{}{}:
		default:
		}
		return "Failed to load messages"
	}}
	m := startAway(t, archive, 5*time.Minute)
	refuses.Store(true)
	m.old = true
	m.move(t)
	select {
	case <-asked:
	case <-time.After(waitLimit):
		t.Fatal("the job never asked for old messages")
	}
	m.stop()
	refuses.Store(false)
	m.path = importOffline(t, m.path, m.id)
	m.start(t)
	if ended := m.ends(t); ended.State != domain.MoveFailed || ended.Paused || ended.Reason != "The network did not move because blabbrr cannot add its old messages while it runs. You can still move it without them." {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.old = false
	m.catchesUp(t)
	m.moves(t)
	m.reads(t, "#busy", "added offline")
}

func TestOldMessagesThatArriveAfterAFailedMoveLeaveItFailed(t *testing.T) {
	var refuses atomic.Bool
	m := startAway(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", time.Now().Add(-90*24*time.Hour), "old %d")}, Refuses: func([]string) string {
		if refuses.Load() {
			return "Failed to load messages"
		}
		return ""
	}}, 5*time.Minute)
	refuses.Store(true)
	m.old = true
	m.move(t)
	failed := m.ends(t)
	if failed.State != domain.MoveFailed || !strings.HasPrefix(failed.Reason, "The network did not move because its old messages did not all arrive. ") {
		t.Fatalf("the move ended as %+v", failed)
	}
	refuses.Store(false)
	if _, err := m.b.BringOldMessages(t.Context(), m.id); err != nil {
		t.Fatal(err)
	}
	m.reads(t, "#busy", "old 0", "old 1", "old 2")
	holds(t, "the job to end", func() bool {
		job, err := m.b.reader.SojuJob(t.Context(), m.id)
		return err == nil && job.State == domain.SojuDone && job.Added == 3
	})
	if now := m.ends(t); now.State != domain.MoveFailed || now.Reason != failed.Reason {
		t.Errorf("the move became %+v", now)
	}
	m.moves(t)
}
