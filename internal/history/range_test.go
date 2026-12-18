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
		messages, err := r.reader.Range(ctx, r.lounge, after, before, limit, nearBefore, everything)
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

	if id, err := r.reader.LastBefore(ctx, r.lounge, stored[2].Time); err != nil || id != stored[1].ID {
		t.Fatalf("the last line before minute 2 is %d: %v", id, err)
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
