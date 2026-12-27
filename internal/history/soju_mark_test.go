package history

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestASojuMarkStaysWithItsNetwork(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	room, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.SojuMark(ctx, room.Network); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a new network has a mark: %v", err)
	}
	want := SojuMark{Source: "silt/sim", At: 3000, Floor: 1000, Saved: 4000, Chats: MarkedChats{First: []string{"ivy"}, Seen: map[string]int{"#lounge": 2}, Gone: map[string]domain.UnixMilli{"oak": 2000}, Hidden: map[string][]HiddenMessage{"gate": {{At: 1500, Length: 7}}}}}
	for _, mark := range []SojuMark{{Source: "silt/other", At: 1}, want} {
		if err := r.store.SaveSojuMark(ctx, room.Network, mark); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := r.reader.SojuMark(ctx, room.Network); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("read %+v, %v", got, err)
	}
	if err := r.store.DeleteNetwork(ctx, room.Network); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveSojuMark(ctx, room.Network, want); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.SojuMark(ctx, room.Network); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a removed network has a mark: %v", err)
	}
}

func TestAnUpgradeMarksWhatEachNetworkAlreadyHas(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE migrations(filename TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	upgrade := slices.Index(names, "migrations/044_soju_marks.sql")
	for _, file := range names[:upgrade] {
		if err := applyMigration(ctx, db, file); err != nil {
			t.Fatal(err)
		}
	}
	ahead := time.Now().Add(48 * time.Hour).UnixMilli()
	if _, err := db.ExecContext(ctx, `INSERT INTO networks(id,name,config) VALUES(1,'sim','{}'),(2,'quiet','{}'),(3,'ahead','{}');
 INSERT INTO buffers(id,network_id,name,folded,kind) VALUES(1,1,'#lounge','#lounge','channel'),(2,1,'oak','oak','query'),(3,2,'#quiet','#quiet','channel'),(4,3,'#ahead','#ahead','channel')`); err != nil {
		t.Fatal(err)
	}
	for _, said := range []struct {
		room, at int64
		flags    int
	}{
		{1, 5000, flagConversational}, {1, 9000, flagConversational}, {2, 2000, flagConversational}, {2, 7000, flagConversational},
		{1, 60_000, 0}, {2, 50_000, flagConversational | flagSelf | flagUnconfirmed}, {3, 60_000, 0},
		{4, 4000, flagConversational}, {4, ahead, flagConversational},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO message_log(buffer_id,ts,kind,nick,nick_folded,text,flags) VALUES(?,?,'message','ivy','ivy','hi',?)`, said.room, said.at, said.flags); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigration(ctx, db, names[upgrade]); err != nil {
		t.Fatal(err)
	}
	reader := &Reader{db: db}
	if mark, err := reader.SojuMark(ctx, 1); err != nil || mark.At != 9000 || mark.Floor != 2000 || mark.Saved != 9000 || mark.Source != "" {
		t.Errorf("the mark is %+v, %v", mark, err)
	}
	if mark, err := reader.SojuMark(ctx, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("a network without messages has %+v, %v", mark, err)
	}
	if mark, err := reader.SojuMark(ctx, 3); err != nil || mark.At != 4000 {
		t.Errorf("a clock that ran ahead leaves %+v, %v", mark, err)
	}
}

func TestEachSavedMessageStandsForOneFromSoju(t *testing.T) {
	r := openRooms(t)
	saved := r.say(t, said(r.lounge, 1100, "ivy", "ok"), said(r.lounge, 1200, "ivy", "ok"), said(r.lounge, 1300, "Oak", "hello"), said(r.help, 1300, "ivy", "elsewhere"))
	moment := saved[0].Time
	copies := func(whole bool) *Copies {
		t.Helper()
		found, err := r.reader.SojuCopies(t.Context(), CopySearch{Rooms: []domain.BufferID{r.lounge}, From: moment, To: moment + 5000, Whole: whole})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	exact := copies(false)
	exact.Hold(said(0, 1400, "ivy", "ok"))
	for _, step := range []struct {
		draft Draft
		want  Copy
		found bool
	}{
		{said(0, 1100, "ivy", "ok"), Copy{ID: saved[0].ID, Held: -1}, true},
		{said(0, 1100, "ivy", "ok"), Copy{}, false},
		{said(0, 1300, "oak", "hello"), Copy{ID: saved[2].ID, Held: -1}, true},
		{said(0, 1300, "ivy", "elsewhere"), Copy{}, false},
		{said(0, 1400, "ivy", "ok"), Copy{Held: 0}, true},
		{said(0, 1200, "ivy", "ok"), Copy{ID: saved[1].ID, Held: -1}, true},
	} {
		if got, found := exact.Take(step.draft); got != step.want || found != step.found {
			t.Errorf("%q at %d gives %+v, %v", step.draft.Text, step.draft.Time, got, found)
		}
	}
	second := said(0, 1000, "ivy", "ok")
	whole, taken := copies(true), 0
	for range 4 {
		if _, found := whole.Take(second); found {
			taken++
		}
	}
	if taken != 2 {
		t.Errorf("two saved messages stand for %d from the text logs", taken)
	}
}

func TestWhatWasRefusedStandsForNothingFromSoju(t *testing.T) {
	for _, kind := range []domain.MessageKind{domain.KindMessage, domain.KindNotice} {
		t.Run(string(kind), func(t *testing.T) {
			r := openRooms(t)
			mine, search := said(r.lounge, 1000, "silt", "psst"), CopySearch{Rooms: []domain.BufferID{r.lounge}}
			from := mine
			if kind == domain.KindNotice {
				mine.Text, search = "oak: psst", CopySearch{Server: r.lounge, Person: "oak"}
			}
			mine.Kind, mine.Self, mine.Unconfirmed, from.Kind = kind, true, true, kind
			search.From, search.To = from.Time, from.Time
			refused := r.say(t, mine)[0]
			for _, stands := range []bool{true, false} {
				copies, err := r.reader.SojuCopies(t.Context(), search)
				if err != nil {
					t.Fatal(err)
				}
				if _, found := copies.Take(from); found != stands {
					t.Errorf("the message stands for the one from soju: %v", found)
				}
				if err := r.store.Refuse(t.Context(), refused.ID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestALateAnswerStandsForOneFromSoju(t *testing.T) {
	for _, late := range []domain.UnixMilli{90_000, -90_000, confirmWithin} {
		for _, kind := range []domain.MessageKind{domain.KindMessage, domain.KindNotice} {
			for _, whole := range []bool{false, true} {
				t.Run(fmt.Sprint(kind, " ", late, " ", whole), func(t *testing.T) {
					r := openRooms(t)
					mine, search := said(r.lounge, 700_000, "silt", "psst"), CopySearch{Rooms: []domain.BufferID{r.lounge}, Whole: whole}
					mine.Kind, mine.Self, mine.Unconfirmed = kind, true, true
					from := mine
					if kind == domain.KindNotice {
						mine.Text, search.Rooms, search.Server, search.Person = "oak: psst", nil, r.lounge, "oak"
					}
					from.Time += late
					sent := r.say(t, mine)[0]
					if _, err := r.store.Confirm(t.Context(), sent.ID, from.Time, ""); err != nil {
						t.Fatal(err)
					}
					search.From, search.To = from.Time, from.Time
					copies, err := r.reader.SojuCopies(t.Context(), search)
					if err != nil {
						t.Fatal(err)
					}
					if got, found := copies.Take(from); !found || got.ID != sent.ID {
						t.Errorf("the message stands for %+v, %v, want %d", got, found, sent.ID)
					}
					if got, found := copies.Take(from); found {
						t.Errorf("the message stands for a second one as %+v", got)
					}
				})
			}
		}
	}
}

func TestTheLookForCopiesReadsOnlyTheMessagesAroundThem(t *testing.T) {
	r := openRooms(t)
	plan := queryPlan(t, r.reader, `SELECT m.id FROM message_log m WHERE `+heardBetween, r.lounge, 700_000, 760_000)
	if want := []string{"SEARCH m USING INDEX messages_buffer_time (buffer_id=? AND ts>? AND ts<?)"}; !slices.Equal(plan, want) {
		t.Errorf("SQLite used %q", plan)
	}
}

func TestADeletionRemembersALateAnswerByItself(t *testing.T) {
	r := openRooms(t)
	room, err := r.reader.BufferMeta(t.Context(), r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	chat, _, err := r.store.EnsureBuffer(t.Context(), room.Network, "wren", domain.BufferQuery, false)
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := said(chat.ID, 1000, "silt", "bye"), said(chat.ID, 31_000, "wren", "hi")
	mine.Self, mine.Unconfirmed = true, true
	sent, answered := r.say(t, mine, theirs)[0], mine.Time+90_000
	if _, err := r.store.Confirm(t.Context(), sent.ID, answered, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.SetBufferClosed(t.Context(), chat.ID, true); err != nil {
		t.Fatal(err)
	}
	mark := SojuMark{At: theirs.Time}
	if err := r.store.SaveSojuMark(t.Context(), room.Network, mark); err != nil {
		t.Fatal(err)
	}
	gone, err := r.store.BeginDeletion(t.Context(), chat.ID, mark, 0)
	want := SojuDeletion{Until: theirs.Time, Unechoed: map[string][]HiddenMessage{"wren": {UnechoedMessage(answered, "bye")}}}
	gone.Soju.At = 0
	if err != nil || !reflect.DeepEqual(gone.Soju, want) {
		t.Errorf("the deletion is %+v instead of %+v: %v", gone.Soju, want, err)
	}
}

func TestADeletionCountsOnlyTheTimesThatSojuKnows(t *testing.T) {
	for name, kind := range map[string]domain.BufferKind{"wren": domain.BufferQuery, "#quiet": domain.BufferChannel} {
		t.Run(name, func(t *testing.T) {
			r := openRooms(t)
			room, err := r.reader.BufferMeta(t.Context(), r.lounge)
			if err != nil {
				t.Fatal(err)
			}
			chat, _, err := r.store.EnsureBuffer(t.Context(), room.Network, name, kind, false)
			if err != nil {
				t.Fatal(err)
			}
			heard, direct, refused := said(chat.ID, 1000, "wren", "hi"), said(chat.ID, 200_000, "wren", "over here"), said(chat.ID, 300_000, "silt", "hello")
			direct.Direct, refused.Self, refused.Unconfirmed = true, true, true
			if err := r.store.Refuse(t.Context(), r.say(t, heard, direct, refused)[2].ID); err != nil {
				t.Fatal(err)
			}
			if _, err := r.store.SetBufferClosed(t.Context(), chat.ID, true); err != nil {
				t.Fatal(err)
			}
			gone, err := r.store.BeginDeletion(t.Context(), chat.ID, SojuMark{}, 0)
			if err != nil || gone.Soju.Until != heard.Time {
				t.Errorf("the chat is gone up to %d instead of %d: %v", gone.Soju.Until, heard.Time, err)
			}
		})
	}
}

func TestTheSavedOnesShowWhereTheOldOnesOfASecondEnd(t *testing.T) {
	r := openRooms(t)
	r.say(t, said(r.lounge, 1000, "ivy", "ok"), said(r.lounge, 1000, "ivy", "live"), said(r.lounge, 1000, "ivy", "ok"))
	at := said(0, 1000, "", "").Time
	copies, err := r.reader.SojuCopies(t.Context(), CopySearch{Rooms: []domain.BufferID{r.lounge}, From: at, To: at, Whole: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		texts       []string
		seen, older int
	}{
		{[]string{"ok", "old", "ok", "live", "ok", "missed"}, 0, 2},
		{[]string{"ok", "live"}, 0, 0},
		{[]string{"old", "older"}, 0, 2},
		{[]string{"ok", "old", "ok", "live", "ok", "missed"}, 2, 2},
		{[]string{"ok", "old", "ok", "live", "ok", "missed"}, 4, 2},
		{[]string{"ok", "missed"}, 1, 0},
		{[]string{"old", "missed"}, 1, 1},
		{[]string{"old"}, 5, 1},
	} {
		var drafts []Draft
		for _, text := range test.texts {
			drafts = append(drafts, said(0, 1000, "ivy", text))
		}
		drafts = append(drafts, said(0, 2000, "ivy", "ok"))
		if older := copies.Older(drafts, at, test.seen); older != test.older {
			t.Errorf("%q with %d seen starts at %d", test.texts, test.seen, older)
		}
	}
}

func TestADeletionAndWhatStaysInSojuAreSavedTogether(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	room, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	chat, _, err := r.store.EnsureBuffer(ctx, room.Network, "Wren", domain.BufferQuery, false)
	if err != nil {
		t.Fatal(err)
	}
	ahead := domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())
	for _, draft := range []Draft{
		{Buffer: chat.ID, Time: 400_000, Kind: domain.KindMessage, Nick: "wren", Text: "seen"},
		{Buffer: chat.ID, Time: 500_000, Kind: domain.KindQuit, Nick: "wren"},
		{Buffer: chat.ID, Time: 600_000, Kind: domain.KindMessage, Nick: "reader", Text: "unechoed", Self: true, Unconfirmed: true},
		{Buffer: chat.ID, Time: ahead, Kind: domain.KindMessage, Nick: "wren", Text: "from a wrong clock"},
		{Buffer: r.lounge, Time: 700_000, Kind: domain.KindMessage, Nick: "wren", Text: "elsewhere"},
	} {
		if _, err := r.store.Append(ctx, draft); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.store.SetBufferClosed(ctx, chat.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveSojuMark(ctx, room.Network, SojuMark{Source: "silt/sim", At: 300_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER refuse BEFORE UPDATE ON soju_marks BEGIN SELECT RAISE(ABORT,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.BeginDeletion(ctx, chat.ID, SojuMark{}, 0); err == nil {
		t.Error("the deletion succeeded without its mark")
	}
	if left, err := r.reader.BufferNamed(ctx, room.Network, "wren"); err != nil || left.ID != chat.ID {
		t.Errorf("the refused deletion left %+v, %v", left, err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `DROP TRIGGER refuse`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.BeginDeletion(ctx, chat.ID, SojuMark{}, 0); err != nil {
		t.Fatal(err)
	}
	mark, err := r.reader.SojuMark(ctx, room.Network)
	if mark.Chats.Deleted["wren"] < 400_000 {
		t.Errorf("the mark does not say when the chat was deleted: %+v", mark.Chats)
	}
	mark.Chats.Deleted = nil
	want := MarkedChats{Gone: map[string]domain.UnixMilli{"wren": 400_000}, Hidden: map[string][]HiddenMessage{"wren": {UnechoedMessage(600_000, "unechoed")}}}
	if err != nil || !reflect.DeepEqual(mark.Chats, want) {
		t.Errorf("the mark holds %+v, %v, want %+v", mark.Chats, err, want)
	}
}
