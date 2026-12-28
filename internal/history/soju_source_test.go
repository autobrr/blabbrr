package history

import (
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestADeletionCountsOnlyTheMessagesOfItsSoju(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	room, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	enters := func(source string, known bool) SojuMark {
		t.Helper()
		mark, marked, err := r.store.EnterSoju(ctx, room.Network, source)
		if err != nil || marked != known || mark.Source != source {
			t.Fatalf("entering %s gave %+v, %t, %v", source, mark, marked, err)
		}
		return mark
	}
	saves := func(mark SojuMark, at domain.UnixMilli) {
		t.Helper()
		mark.At = at
		if err := r.store.SaveSojuMark(ctx, room.Network, mark); err != nil {
			t.Fatal(err)
		}
	}
	says := func(chat string, at domain.UnixMilli, unechoed bool) {
		t.Helper()
		buffer, _, err := r.store.EnsureBuffer(ctx, room.Network, chat, domain.BufferQuery, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.store.Append(ctx, Draft{Buffer: buffer.ID, Time: at, Kind: domain.KindMessage, Nick: "wren", Text: "hi", Self: unechoed, Unconfirmed: unechoed}); err != nil {
			t.Fatal(err)
		}
	}
	deletes := func(chat string, now SojuMark, until, first domain.UnixMilli, unechoed ...HiddenMessage) {
		t.Helper()
		buffer, err := r.reader.BufferNamed(ctx, room.Network, chat)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.store.SetBufferClosed(ctx, buffer.ID, true); err != nil {
			t.Fatal(err)
		}
		gone, err := r.store.BeginDeletion(ctx, buffer.ID, now, 0)
		if err != nil {
			t.Fatal(err)
		}
		if gone.Soju.Until != until || !slices.Equal(gone.Soju.Unechoed[chat], unechoed) {
			t.Errorf("deleting %s from %s gave %+v, want until %d and %+v", chat, now.Source, gone.Soju, until, unechoed)
		}
		mark, err := r.reader.SojuMark(ctx, room.Network)
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		if saved := mark.Chats.Gone[chat]; saved != first {
			t.Errorf("deleting %s leaves it out of %s until %d, want %d", chat, mark.Source, saved, first)
		}
	}

	if mark := enters("first", false); len(mark.Chats.Elsewhere) != 0 {
		t.Errorf("the first soju starts elsewhere: %+v", mark)
	}
	saves(SojuMark{Source: "first"}, 1)
	enters("second", false)
	if mark := enters("first", true); len(mark.Chats.Elsewhere) != 0 {
		t.Errorf("a switch without messages counts as elsewhere: %+v", mark)
	}
	first := enters("first", true)
	says("wren", 900, false)
	says("zeph", 900, false)
	says("oak", 900, true)
	saves(first, 500)
	enters("first", true)

	second := enters("second", false)
	says("wren", 2000, false)
	if again := enters("second", false); len(again.Chats.Elsewhere) != 1 || again.Chats.Elsewhere[0].Through <= second.Chats.Elsewhere[0].Through {
		t.Errorf("entering the second soju again gave %+v", again)
	}
	says("elm", 2100, false)
	says("ivy", 2200, false)
	deletes("wren", second, 2000, 900)
	deletes("elm", second, 2100, 500)

	first = enters("first", true)
	if want := map[string]domain.UnixMilli{"wren": 900, "elm": 500}; !maps.Equal(first.Chats.Gone, want) {
		t.Errorf("the first soju leaves out %v, want %v", first.Chats.Gone, want)
	}
	deletes("ivy", first, 500, 500)
	says("finch", 1500, false)
	deletes("finch", first, 1500, 1500)

	second = enters("second", false)
	second.At = 600
	saves(second, 600)
	deletes("zeph", second, 600, 600)
	deletes("oak", second, 600, 600)
	says("oak", 700, true)
	deletes("oak", second, 600, 600, UnechoedMessage(700, "hi"))

	if err := r.store.ForgetSojuMark(ctx, room.Network); err != nil {
		t.Fatal(err)
	}
	says("wren", 3000, false)
	deletes("wren", SojuMark{}, 3000, 0)
	if _, err := r.reader.SojuMark(ctx, room.Network); !errors.Is(err, ErrNotFound) {
		t.Errorf("the deletion made a mark: %v", err)
	}
}

func TestExpiryCountsOnlyTheMessagesOfItsSoju(t *testing.T) {
	for name, test := range map[string]struct {
		said    []string
		expired int
		want    domain.UnixMilli
	}{
		"only another soju":    {[]string{"second", "second", "first"}, 2, 0},
		"mixed":                {[]string{"first", "second", "first"}, 2, 1000},
		"after the return":     {[]string{"first", "second", "first", "first"}, 3, 3000},
		"only the first again": {[]string{"first", "first", "first"}, 2, 2000},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r := openRooms(t)
			room, err := r.reader.BufferMeta(ctx, r.lounge)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.store.SaveSojuMark(ctx, room.Network, SojuMark{Source: "first", At: 9000}); err != nil {
				t.Fatal(err)
			}
			for i, source := range test.said {
				if _, _, err := r.store.EnterSoju(ctx, room.Network, source); err != nil {
					t.Fatal(err)
				}
				r.say(t, Draft{Buffer: r.lounge, Time: domain.UnixMilli(1000 * (i + 1)), Kind: domain.KindMessage, Nick: "wren", Text: "hi"})
			}
			now := time.Now()
			if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 1}}, 0, now); err != nil {
				t.Fatal(err)
			}
			jobs, err := r.reader.Due(ctx, now)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("jobs %+v (%v)", jobs, err)
			}
			batch, found, err := jobs[0].Next(ctx)
			if err != nil || !found {
				t.Fatalf("next expiry found=%t (%v)", found, err)
			}
			gone, removed, err := r.store.PruneStep(ctx, batch, now)
			if err != nil || removed != test.expired || gone.Soju.Until != test.want {
				t.Errorf("expired %d up to %d (%v), want %d up to %d", removed, gone.Soju.Until, err, test.expired, test.want)
			}
			mark, err := r.reader.SojuMark(ctx, room.Network)
			if err != nil || mark.Chats.Gone["#lounge"] != test.want {
				t.Errorf("the first soju leaves out up to %d (%v), want %d", mark.Chats.Gone["#lounge"], err, test.want)
			}
		})
	}
}

func TestAnUpgradedMarkStaysWithTheFirstSojuItMeets(t *testing.T) {
	for name, deletes := range map[string]bool{"moved on": false, "deleted a chat": true} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r := openRooms(t)
			room, err := r.reader.BufferMeta(ctx, r.lounge)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.store.SaveSojuMark(ctx, room.Network, SojuMark{At: 1000}); err != nil {
				t.Fatal(err)
			}
			first, marked, err := r.store.EnterSoju(ctx, room.Network, "first")
			if err != nil || !marked || first.At != 1000 {
				t.Fatalf("the first soju has %+v, %t, %v", first, marked, err)
			}
			if deletes {
				if _, err := r.store.SetBufferClosed(ctx, r.lounge, true); err != nil {
					t.Fatal(err)
				}
				if _, err := r.store.BeginDeletion(ctx, r.lounge, first, 5000); err != nil {
					t.Fatal(err)
				}
			}
			if second, marked, err := r.store.EnterSoju(ctx, room.Network, "second"); err != nil || marked || second.At != 0 {
				t.Errorf("the second soju takes the mark: %+v, %t, %v", second, marked, err)
			}
			again, marked, err := r.store.EnterSoju(ctx, room.Network, "first")
			if err != nil || !marked || again.At != 1000 {
				t.Errorf("the first soju lost its mark: %+v, %t, %v", again, marked, err)
			}
			if deletes && again.Chats.Gone["#lounge"] != 5000 {
				t.Errorf("the first soju leaves out up to %d, want 5000", again.Chats.Gone["#lounge"])
			}
		})
	}
}
