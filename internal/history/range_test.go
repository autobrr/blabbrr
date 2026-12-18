package history

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestRangeReadsLiveRowsAndSealedBlocksAlike(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for minute := range 8 {
		draft := line(r.lounge, minute, "zeph", strings.Repeat("the same words again ", 8))
		if minute == 3 {
			draft.Kind, draft.Text = domain.KindJoin, ""
		}
		if minute == 5 {
			draft.MsgID = "up-5"
		}
		drafts = append(drafts, draft)
	}
	stored := r.say(t, drafts...)
	r.say(t, line(r.help, 30, "ivy", "elsewhere"))
	sealed, err := r.store.Seal(ctx, SealRequest{Buffer: r.lounge, Through: stored[4].ID, Cutoff: time.Now().Add(time.Hour)})
	if err != nil || sealed.Records != 5 {
		t.Fatalf("sealed %+v: %v", sealed, err)
	}
	pick := func(after, before domain.MessageID, limit int, nearBefore, everything bool) []domain.MessageID {
		t.Helper()
		messages, err := r.reader.Range(ctx, r.lounge, Span{After: after, Before: before}, limit, nearBefore, everything)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range messages {
			if message.Kind == domain.KindMessage && !strings.HasPrefix(message.Text, "the same words") {
				t.Fatalf("message %d came back as %q", message.ID, message.Text)
			}
		}
		return ids(messages)
	}
	at := func(indexes ...int) []domain.MessageID {
		out := make([]domain.MessageID, len(indexes))
		for i, index := range indexes {
			out[i] = stored[index].ID
		}
		return out
	}
	if got := pick(0, 0, 3, true, false); !slices.Equal(got, at(5, 6, 7)) {
		t.Fatalf("the newest lines are %v", got)
	}
	if got := pick(stored[1].ID, stored[6].ID, 10, false, false); !slices.Equal(got, at(2, 4, 5)) {
		t.Fatalf("lines between, without events, are %v", got)
	}
	if got := pick(stored[1].ID, stored[6].ID, 2, true, true); !slices.Equal(got, at(4, 5)) {
		t.Fatalf("the lines nearest the end, with events, are %v", got)
	}
	if got := pick(stored[0].ID, 0, 3, false, true); !slices.Equal(got, at(1, 2, 3)) {
		t.Fatalf("the lines after the first, with events, are %v", got)
	}
	if got := pick(stored[4].ID, stored[5].ID, 5, false, true); len(got) != 0 {
		t.Fatalf("an empty range gave %v", got)
	}

	if id, err := r.reader.ByMsgID(ctx, r.lounge, "up-5"); err != nil || id != stored[5].ID {
		t.Fatalf("msgid up-5 is %d: %v", id, err)
	}
	if _, err := r.reader.ByMsgID(ctx, r.help, "up-5"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a msgid of another buffer gave %v", err)
	}
	if ts, err := r.reader.MessageTime(ctx, stored[2].ID); err != nil || ts != stored[2].Time {
		t.Fatalf("a sealed line's time is %d: %v", ts, err)
	}

	lounge, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	if named, err := r.reader.BufferNamed(ctx, lounge.Network, "#LOUNGE"); err != nil || named.ID != r.lounge {
		t.Fatalf("#LOUNGE is %+v: %v", named, err)
	}
	early, late := domain.UnixMilli(firstMoment.Add(-time.Hour).UnixMilli()), domain.UnixMilli(firstMoment.Add(time.Hour).UnixMilli())
	active, err := r.reader.Active(ctx, lounge.Network, early, late, 10, false)
	if err != nil || len(active) != 2 || active[0].Name != "#lounge" || active[0].Latest != stored[7].Time || active[1].Name != "#help" {
		t.Fatalf("the active conversations are %+v: %v", active, err)
	}
	if newest, err := r.reader.Active(ctx, lounge.Network, late, early, 1, true); err != nil || len(newest) != 1 || newest[0].Name != "#help" {
		t.Fatalf("the newest active conversation is %+v: %v", newest, err)
	}
}

// Lines keep the time the network gave them, so a line stored later can be
// older than one stored before it.
func TestRangeAndReadThroughFollowTimesOutOfOrder(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	at := func(minute int) domain.UnixMilli {
		return domain.UnixMilli(firstMoment.Add(time.Duration(minute) * time.Minute).UnixMilli())
	}
	// A at minute 0, B at minute 2, then C at minute 1.
	stored := r.say(t, line(r.lounge, 0, "zeph", "A"), line(r.lounge, 2, "zeph", "B"), line(r.lounge, 1, "zeph", "C"))
	a, b, c := stored[0].ID, stored[1].ID, stored[2].ID
	pick := func(span Span) []domain.MessageID {
		t.Helper()
		messages, err := r.reader.Range(ctx, r.lounge, span, 10, true, false)
		if err != nil {
			t.Fatal(err)
		}
		return ids(messages)
	}
	half := at(1) + 30_000
	if got := pick(Span{Until: half, HasUntil: true}); !slices.Equal(got, []domain.MessageID{a, c}) {
		t.Fatalf("the lines before minute 1.5 are %v, want A and C", got)
	}
	if got := pick(Span{Since: half, HasSince: true}); !slices.Equal(got, []domain.MessageID{b}) {
		t.Fatalf("the lines after minute 1.5 are %v, want B", got)
	}
	if got := pick(Span{Since: at(0), HasSince: true, Until: at(2), HasUntil: true}); !slices.Equal(got, []domain.MessageID{c}) {
		t.Fatalf("the lines strictly between minutes 0 and 2 are %v, want C", got)
	}
	if got := pick(Span{After: a, Until: half, HasUntil: true}); !slices.Equal(got, []domain.MessageID{c}) {
		t.Fatalf("the lines after A and before minute 1.5 are %v, want C", got)
	}
	if got := pick(Span{Since: 0, HasSince: true}); len(got) != 3 {
		t.Fatalf("the lines after the epoch are %v", got)
	}

	through := func(after domain.MessageID, t2 domain.UnixMilli) domain.MessageID {
		t.Helper()
		id, err := r.reader.ReadThrough(ctx, r.lounge, after, t2)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Reading through minute 1 would cover C, but B is newer, unread and
	// stored first, so the marker stops at A.
	if got := through(a, at(1)); got != a {
		t.Fatalf("reading through minute 1 moves the marker to %d, want A %d", got, a)
	}
	if got := through(0, at(1)); got != a {
		t.Fatalf("reading through minute 1 from nothing moves the marker to %d, want A %d", got, a)
	}
	if got := through(a, at(2)); got != c {
		t.Fatalf("reading through minute 2 moves the marker to %d, want C %d", got, c)
	}
	if got := through(0, at(-1)); got != 0 {
		t.Fatalf("reading before every line moves the marker to %d", got)
	}
	// A newer line of the person's own never counts as unread.
	own := line(r.lounge, 5, "reader", "mine")
	own.Self = true
	later := r.say(t, own, line(r.lounge, 3, "zeph", "D"))
	if got := through(c, at(4)); got != later[1].ID {
		t.Fatalf("an own line held the marker back at %d, want D %d", got, later[1].ID)
	}
}
