package history

import (
	"errors"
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
