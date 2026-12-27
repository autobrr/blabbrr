package history

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (a *arranged) say(t *testing.T, name, nick, text string) domain.MessageID {
	t.Helper()
	spoken, err := a.store.Append(t.Context(), line(a.rooms[name], 1, nick, text))
	if err != nil {
		t.Fatal(err)
	}
	return spoken[0].ID
}

func (a *arranged) read(t *testing.T, name string, change domain.ReadChange) {
	t.Helper()
	if _, err := a.store.SetRead(t.Context(), a.rooms[name], change); err != nil {
		t.Fatal(err)
	}
}

func (a *arranged) states(t *testing.T, names ...string) []domain.ChatState {
	t.Helper()
	states := make([]domain.ChatState, len(names))
	for index, name := range names {
		states[index] = a.room(t, name).ChatState()
	}
	return states
}

func (a *arranged) closes(t *testing.T, wanted []domain.ChatState) string {
	t.Helper()
	outcomes, closed, err := a.store.CloseUnchanged(t.Context(), wanted)
	if err != nil {
		t.Fatal(err)
	}
	var answers []string
	var done []domain.BufferID
	for index, each := range outcomes {
		if each.ID != wanted[index].ID {
			t.Fatalf("outcome %d names chat %d, want %d", index, each.ID, wanted[index].ID)
		}
		answers = append(answers, string(each.Outcome))
		if each.Outcome == domain.CloseDone {
			done = append(done, each.ID)
		}
	}
	for index, room := range closed {
		if index >= len(done) || room.ID != done[index] || !room.Closed || room.ReadUpTo != room.Newest || room.Unread != 0 || room.Mentions != 0 {
			t.Fatalf("closed %+v, want the read and closed chats %v", closed, done)
		}
	}
	if len(closed) != len(done) {
		t.Fatalf("returned %d closed chats for %d outcomes", len(closed), len(done))
	}
	return strings.Join(answers, " ")
}

func TestOnlyChatsThatStayedTheSameClose(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, a *arranged){
		"a new line in the same minute": func(t *testing.T, a *arranged) { a.say(t, "one/pat", "pat", "again") },
		"a line from this person":       func(t *testing.T, a *arranged) { a.say(t, "one/pat", "reader", "again") },
		"marking it unread": func(t *testing.T, a *arranged) {
			a.read(t, "one/pat", domain.ReadChange{From: a.room(t, "one/pat").Newest})
		},
		"marking it unread and read": func(t *testing.T, a *arranged) {
			newest := a.room(t, "one/pat").Newest
			a.read(t, "one/pat", domain.ReadChange{From: newest})
			a.read(t, "one/pat", domain.ReadChange{UpTo: newest})
		},
		"a pin": func(t *testing.T, a *arranged) { a.legacy(t, "one/pat", true, "one/pat") },
		"a pin and an unpin": func(t *testing.T, a *arranged) {
			a.legacy(t, "one/pat", true, "one/pat")
			a.legacy(t, "one/pat", false, "one/pat")
		},
		"closing it": func(t *testing.T, a *arranged) {
			if _, err := a.store.CloseQuery(t.Context(), a.rooms["one/pat"]); err != nil {
				t.Fatal(err)
			}
		},
		"closing and reopening it": func(t *testing.T, a *arranged) {
			if _, err := a.store.CloseQuery(t.Context(), a.rooms["one/pat"]); err != nil {
				t.Fatal(err)
			}
			if _, err := a.store.SetBufferClosed(t.Context(), a.rooms["one/pat"], false); err != nil {
				t.Fatal(err)
			}
		},
		"removing old lines": func(t *testing.T, a *arranged) {
			a.execute(t, `UPDATE buffers SET history_version = history_version + 1 WHERE id = ?`, a.rooms["one/pat"])
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := openArranged(t, "one/pat", "two/ivy")
			for _, room := range []string{"one/pat", "two/ivy"} {
				a.read(t, room, domain.ReadChange{UpTo: a.say(t, room, "pat", "hello")})
			}
			wanted := a.states(t, "one/pat", "two/ivy")
			change(t, a)
			before := a.room(t, "one/pat")
			if got := a.closes(t, wanted); got != "changed closed" {
				t.Errorf("the chats answered %q, want the changed one skipped", got)
			}
			if after := a.room(t, "one/pat"); after.ChatState() != before.ChatState() || after.Closed != before.Closed {
				t.Errorf("skipping changed the chat from %+v to %+v", before, after)
			}
		})
	}
}

func TestClosingManyChatsKeepsWhatBelongsToThem(t *testing.T) {
	a := openArranged(t, "one/#den", "one/pat", "one/ivy", "two/pat", "two/zed")
	a.pin(t, "two/pat", "one/#den")
	a.say(t, "two/pat", "pat", "waiting")
	a.say(t, "one/ivy", "ivy", "hidden, not gone")
	if _, err := a.store.MuteBuffer(t.Context(), a.rooms["one/pat"], true, 0); err != nil {
		t.Fatal(err)
	}
	order := a.order(t)
	names := []string{"two/pat", "one/pat", "one/ivy"}
	if got := a.closes(t, a.states(t, names...)); got != "closed closed closed" {
		t.Fatalf("the chats answered %q", got)
	}
	if after := a.order(t); !slices.Equal(after.Pinned, order.Pinned) || !slices.Equal(after.Channels, order.Channels) || !slices.Equal(after.Direct, order.Direct) {
		t.Errorf("closing changed the order from %+v to %+v", order, after)
	}
	if !a.room(t, "two/pat").Pinned || !a.room(t, "one/pat").Muted {
		t.Error("closing dropped a pin or a mute")
	}
	page, err := a.reader.Page(t.Context(), a.rooms["one/ivy"], Latest(), 10)
	if err != nil || len(page.Messages) != 1 {
		t.Errorf("the closed chat holds %+v (%v)", page.Messages, err)
	}
	if room := a.room(t, "two/zed"); room.Closed {
		t.Error("closing took a chat that nobody chose")
	}
}

func TestClosingSkipsWhatIsNoPrivateChatAndWhatFails(t *testing.T) {
	a := openArranged(t, "one/#den", "one/pat", "one/ivy", "one/zed")
	server, _, err := a.store.EnsureBuffer(t.Context(), a.networks["one"], "*", domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	a.rooms["one/*"] = server.ID
	a.execute(t, `CREATE TRIGGER refuse BEFORE UPDATE OF closed ON buffers WHEN OLD.name = 'ivy' BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	wanted := append(a.states(t, "one/pat", "one/#den", "one/ivy", "one/*", "one/zed"), domain.ChatState{ID: 999})
	if got := a.closes(t, wanted); got != "closed invalid failed invalid closed invalid" {
		t.Errorf("the chats answered %q", got)
	}
	if a.room(t, "one/ivy").Closed || a.room(t, "one/#den").Closed || !a.room(t, "one/pat").Closed || !a.room(t, "one/zed").Closed {
		t.Error("the saved chats differ from the outcomes")
	}
	a.execute(t, `DROP TRIGGER refuse; CREATE TRIGGER refuse BEFORE UPDATE OF closed ON buffers WHEN OLD.name = 'ivy' BEGIN SELECT RAISE(ROLLBACK, 'refused'); END`)
	for _, name := range []string{"one/pat", "one/zed"} {
		if _, err := a.store.SetBufferClosed(t.Context(), a.rooms[name], false); err != nil {
			t.Fatal(err)
		}
	}
	if outcomes, _, err := a.store.CloseUnchanged(t.Context(), a.states(t, "one/pat", "one/ivy", "one/zed")); err == nil {
		t.Errorf("a transaction that ended early answered %+v", outcomes)
	}
	if a.room(t, "one/pat").Closed || a.room(t, "one/zed").Closed {
		t.Error("a transaction that ended early closed a chat")
	}
}

func TestAnAbandonedRequestClosesNothing(t *testing.T) {
	a := openArranged(t, "one/pat")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := a.store.CloseUnchanged(ctx, a.states(t, "one/pat")); !errors.Is(err, context.Canceled) {
		t.Errorf("an abandoned request answered %v", err)
	}
	if a.room(t, "one/pat").Closed {
		t.Error("an abandoned request closed the chat")
	}
}

func TestAnUpgradeCountsChangesFromOlderStatements(t *testing.T) {
	a := openArranged(t, "one/pat")
	a.execute(t, `DROP TRIGGER buffer_state_changed; ALTER TABLE buffers DROP COLUMN state_version;
		DELETE FROM migrations WHERE script = '044_conversation_changes.sql'`)
	a.reopen(t)
	if state := a.room(t, "one/pat").StateVersion; state != 0 {
		t.Fatalf("an upgraded chat starts at %d", state)
	}
	version := int64(0)
	for _, change := range []string{`closed = 1`, `closed = 0`, `pinned = 1`, `pinned = 0`, `closed = 1, pinned = 1`} {
		for range 2 {
			a.execute(t, `UPDATE buffers SET `+change)
		}
		version++
		if got := a.room(t, "one/pat").StateVersion; got != version {
			t.Errorf("after %s the chat is at %d, want %d", change, got, version)
		}
	}
	a.execute(t, `UPDATE buffers SET muted_until = ?`, time.Now().Add(time.Hour).UnixMilli())
	if got := a.room(t, "one/pat").StateVersion; got != version {
		t.Errorf("a mute moved the chat to %d", got)
	}
}

func TestTheActivityTimeFollowsTheNewestKeptLine(t *testing.T) {
	a := openArranged(t, "one/#den", "one/pat", "two/pat")
	activity := func(name string) domain.UnixMilli {
		t.Helper()
		return a.room(t, name).NewestAt
	}
	said := func(name string, minute int) domain.UnixMilli {
		t.Helper()
		stored, err := a.store.Append(t.Context(), line(a.rooms[name], minute, "pat", "hello"))
		if err != nil {
			t.Fatal(err)
		}
		return stored[0].Time
	}
	if at := activity("one/pat"); at != 0 {
		t.Fatalf("a chat without history was active at %d", at)
	}
	late := said("one/pat", 9)
	early := said("one/pat", 2)
	if said("two/pat", 5); activity("one/pat") != early || early >= late {
		t.Errorf("the chat was active at %d, want the time %d of the line that came last", activity("one/pat"), early)
	}
	if again := said("one/pat", 2); activity("one/pat") != again || again != early {
		t.Errorf("two lines in the same minute left %d, want %d", activity("one/pat"), again)
	}
	if said("one/#den", 3); activity("one/#den") != 0 {
		t.Error("a channel got an activity time")
	}

	wanted := a.states(t, "two/pat")
	a.execute(t, `UPDATE message_log SET ts = ts + 1000 WHERE buffer_id = ?`, a.rooms["two/pat"])
	if got := a.closes(t, wanted); got != "closed" {
		t.Errorf("a new display time answered %q, want it to stay out of the comparison", got)
	}

	now := time.Now().Add(48 * time.Hour)
	expire := func(revision int64, rule Retention) domain.Buffer {
		t.Helper()
		if err := a.store.SetRetention(t.Context(), RetentionChange{Buffer: a.rooms["one/pat"], Rule: &rule}, revision, now); err != nil {
			t.Fatal(err)
		}
		jobs, err := a.reader.Due(t.Context(), now)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("expiry jobs %+v (%v)", jobs, err)
		}
		batch, ok, err := jobs[0].Next(t.Context())
		if err != nil || !ok {
			t.Fatalf("no lines to expire (%v)", err)
		}
		room, _, err := a.store.PruneStep(t.Context(), batch, now)
		if err != nil {
			t.Fatal(err)
		}
		return room.Buffer
	}
	if room := expire(0, Retention{Count: 1}); room.Newest == 0 || room.NewestAt != early {
		t.Errorf("after most lines expired the chat is %+v, want the time of the line that stayed", room)
	}
	if room := expire(1, Retention{Days: 1}); room.Newest != 0 || room.NewestAt != 0 {
		t.Errorf("after every line expired the chat is %+v", room)
	}
}
