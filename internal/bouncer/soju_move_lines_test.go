package bouncer

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (m *awayMove) waiting(t *testing.T) int {
	t.Helper()
	lines, err := m.b.reader.WaitingLines(t.Context(), m.id, 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(lines)
}

// blocksTheLastLook leaves a last message in soju once the direct connection
// begins, and holds back every answer about old messages from then on.
func (m *awayMove) blocksTheLastLook() {
	begin := sync.OnceFunc(func() {
		m.server.HoldArchive()
		m.server.Straggle("zeph", "#lounge", "last from soju")
	})
	m.signsIn = func() {
		if m.server.Paused("sim") {
			begin()
		}
	}
}

func (m *awayMove) hearsDirectly(t *testing.T, texts ...string) {
	t.Helper()
	holds(t, "the direct connection to be in the channel", func() bool { return slices.Contains(m.irc.Members("#lounge"), m.nick) })
	for _, text := range texts {
		m.irc.Say("zeph", "#lounge", text)
	}
	holds(t, "the messages to wait", func() bool { return m.waiting(t) == len(texts) })
}

func startBlocked(t *testing.T, patience time.Duration) *awayMove {
	t.Helper()
	m := startAway(t, &simnet.Archive{}, patience)
	m.irc.Join("zeph", "#lounge")
	m.server.Say("zeph", "#lounge", "before")
	m.reads(t, "#lounge", "before")
	m.blocksTheLastLook()
	return m
}

func TestDirectMessagesShowBelowTheLastOnesFromSoju(t *testing.T) {
	m := startBlocked(t, waitLimit)
	events := m.b.hub.SubscribeTo(1<<10, func(event domain.Event) bool {
		_, said := event.(domain.MessageAppended)
		return said
	})
	defer events.Close()
	m.move(t)
	during := []string{"silt: one", "\x01ACTION waves\x01", "\x02bold\x02 words", "wren: yes"}
	m.hearsDirectly(t, during...)
	m.reads(t, "#lounge", "before")
	m.server.ReleaseArchive()
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Fatalf("the move ended as %+v", ended)
	}
	for _, text := range during {
		m.irc.Say("zeph", "#lounge", text)
	}
	texts := []string{"silt: one", "waves", "bold words", "wren: yes"}
	m.reads(t, "#lounge", slices.Concat([]string{"before", "last from soju"}, texts, texts)...)
	if left := m.waiting(t); left > 0 {
		t.Errorf("%d messages still wait", left)
	}
	said := m.room(t, "#lounge")[2:]
	for i := range during {
		waited, live := said[i], said[i+len(during)]
		if waited.Highlight != live.Highlight || waited.Kind != live.Kind || waited.Nick != live.Nick || waited.Origin != live.Origin || !slices.Equal(waited.Style, live.Style) || (waited.Reply == nil) != (live.Reply == nil) || waited.MsgID == "" {
			t.Errorf("a message that waited is %+v, and one that did not is %+v", waited, live)
		}
	}
	want := slices.Concat([]string{"last from soju"}, texts, texts)
	var told []string
	for quiet := time.After(waitLimit); quiet != nil; {
		select {
		case event := <-events.Events():
			if appended, ok := event.(domain.MessageAppended); ok && appended.Message.Kind.Conversational() && appended.Message.Text != "before" {
				told = append(told, appended.Message.Text)
			}
			if len(told) >= len(want) {
				quiet = time.After(50 * time.Millisecond)
			}
		case <-quiet:
			quiet = nil
		}
	}
	if !slices.Equal(told, want) {
		t.Errorf("clients heard of %q, want %q", told, want)
	}
}

func TestDirectMessagesOutliveAStopDuringTheLastLook(t *testing.T) {
	m := startBlocked(t, waitLimit)
	m.move(t)
	m.hearsDirectly(t, "one", "two")
	m.stop()
	m.server.ReleaseArchive()
	m.start(t)
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.reads(t, "#lounge", "before", "last from soju", "one", "two")
	if left := m.waiting(t); left > 0 {
		t.Errorf("%d messages still wait", left)
	}
}

func TestDirectMessagesShowBeforeTheNetworkIsBackInSoju(t *testing.T) {
	m := startAway(t, &simnet.Archive{}, 300*time.Millisecond)
	m.server.Say("wren", "silt", "before")
	m.reads(t, "wren", "before")
	m.irc.HoldJoins()
	m.joins = sync.OnceFunc(func() {
		m.server.Straggle("wren", "silt", "last from soju")
		go m.irc.Say("wren", "silt", "direct")
	})
	m.move(t)
	holds(t, "a message to wait", func() bool { return m.waiting(t) > 0 })
	if ended := m.ends(t); ended.State != domain.MoveFailed || ended.Paused {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.server.Say("wren", "silt", "back")
	var got []string
	holds(t, "the last message", func() bool {
		got = textsOf(m.room(t, "wren"))
		return slices.Contains(got, "back")
	})
	if !slices.Equal(got, []string{"before", "last from soju", "direct", "back"}) || m.waiting(t) > 0 {
		t.Errorf("the chat reads %q, and %d messages wait", got, m.waiting(t))
	}
}

func TestDirectMessagesThatCannotBeSavedKeepWaitingInTheirOrder(t *testing.T) {
	m := startBlocked(t, waitLimit)
	m.move(t)
	m.hearsDirectly(t, "one", "two", "three")
	backlogtest.Alter(t, m.path, `CREATE TRIGGER refuse BEFORE INSERT ON message_log WHEN new.text='two' BEGIN SELECT RAISE(ABORT,'no room'); END`)
	m.server.ReleaseArchive()
	holds(t, "the move to say what is wrong", func() bool {
		move, err := m.b.reader.SojuMove(t.Context(), m.id)
		return err == nil && move.State == domain.MoveConnecting && move.Reason == "blabbrr could not save messages from the IRC server. Check the log of blabbrr."
	})
	m.reads(t, "#lounge", "before", "last from soju", "one")
	if left := m.waiting(t); left != 2 {
		t.Errorf("%d messages wait after the failed save, want 2", left)
	}
	backlogtest.Alter(t, m.path, `DROP TRIGGER refuse`)
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Fatalf("the move ended as %+v", ended)
	}
	m.reads(t, "#lounge", "before", "last from soju", "one", "two", "three")
	if left := m.waiting(t); left > 0 {
		t.Errorf("%d messages still wait", left)
	}
}

func TestALongLastLookLeavesTimeForTheAwayStatus(t *testing.T) {
	const patience = 2 * time.Second
	m := startBlocked(t, patience)
	blocks := m.signsIn
	var attempts atomic.Int64
	m.signsIn = func() {
		if m.server.Paused("sim") {
			attempts.Add(1)
		}
		blocks()
	}
	m.irc.HoldJoins()
	m.joins = sync.OnceFunc(func() { time.AfterFunc(patience*6/10, m.irc.ReleaseJoins) })
	m.move(t)
	m.hearsDirectly(t, "one")
	running, err := m.b.running(m.id)
	if err != nil {
		t.Fatal(err)
	}
	m.b.mu.Lock()
	running.awayState.manual = "lunch"
	m.b.mu.Unlock()
	rest(t.Context(), patience*6/10)
	m.server.ReleaseArchive()
	if ended := m.ends(t); ended.State != domain.MoveMoved || attempts.Load() != 1 {
		t.Fatalf("the move ended as %+v after %d sign-ins", ended, attempts.Load())
	}
	holds(t, "the away status", func() bool { return m.irc.AwayOf("silt") == "lunch" })
}

func TestAMoveTakesNoNewOldMessages(t *testing.T) {
	m := startBlocked(t, waitLimit)
	m.server.HoldArchive()
	m.move(t)
	refused := func(state domain.SojuMoveState) {
		t.Helper()
		holds(t, "the move to be "+string(state), func() bool {
			move, err := m.b.reader.SojuMove(t.Context(), m.id)
			return err == nil && move.State == state
		})
		if _, err := m.b.BringOldMessages(t.Context(), m.id); !errors.Is(err, errMovingChange) {
			t.Errorf("a move that is %s took old messages: %v", state, err)
		}
	}
	refused(domain.MoveChecking)
	m.server.ReleaseArchive()
	refused(domain.MoveConnecting)
	m.hearsDirectly(t, "one")
	m.stop()

	// An earlier build queued the job all the same.
	store, err := history.Open(t.Context(), m.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueSojuJob(t.Context(), m.id); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.server.ReleaseArchive()
	m.start(t)
	if ended := m.ends(t); ended.State != domain.MoveMoved {
		t.Fatalf("the move ended as %+v", ended)
	}
	job, err := m.b.reader.SojuJob(t.Context(), m.id)
	if err != nil || job.State != domain.SojuFailed || !strings.Contains(job.Reason, "moved before its old messages arrived") {
		t.Errorf("the job is %+v, %v", job, err)
	}
	m.reads(t, "#lounge", "before", "last from soju", "one")
}
