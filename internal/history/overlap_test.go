package history

import (
	"slices"
	"strconv"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func said(buffer domain.BufferID, ms int, nick, text string) Draft {
	draft := line(buffer, 0, nick, text)
	draft.Time += domain.UnixMilli(ms)
	return draft
}

func wholeSeconds(lines []Draft) []Draft {
	out := wholeSecondTimes(lines)
	for i := range out {
		out[i].MsgID = ""
	}
	return out
}

func wholeSecondTimes(lines []Draft) []Draft {
	out := slices.Clone(lines)
	for i := range out {
		if !out[i].Unconfirmed {
			out[i].Time -= out[i].Time % 1000
		}
	}
	return out
}

func numbered(buffer domain.BufferID, talk ...Draft) []Draft {
	for i := range talk {
		talk[i].Buffer = buffer
	}
	return talk
}

func TestOldMessagesStopWhereSavedOnesStart(t *testing.T) {
	hi := func(ms int) Draft { return said(0, ms, "ivy", "hi") }
	tests := map[string]struct {
		talk []Draft
		live int
	}{
		"nothing saved yet":              {talk: []Draft{hi(0), hi(1000)}, live: 2},
		"one line in common":             {talk: []Draft{said(0, 0, "oak", "a"), said(0, 5400, "ivy", "b")}, live: 1},
		"everything in common":           {talk: []Draft{said(0, 10, "oak", "a"), said(0, 5400, "ivy", "b")}, live: 0},
		"twins across the boundary":      {talk: []Draft{hi(100), hi(200), hi(700)}, live: 2},
		"twins after the boundary":       {talk: []Draft{said(0, 50, "oak", "a"), hi(100), hi(200), hi(700)}, live: 1},
		"twins with a line between":      {talk: []Draft{hi(100), said(0, 150, "oak", "a"), hi(200), said(0, 300, "oak", "a")}, live: 1},
		"twins a second apart":           {talk: []Draft{hi(900), hi(1100), hi(2100)}, live: 1},
		"first saved line repeats later": {talk: []Draft{hi(0), said(0, 3000, "oak", "a"), hi(9000)}, live: 1},
	}
	for name, test := range tests {
		for _, coarse := range []bool{false, true} {
			t.Run(name+"/seconds="+strconv.FormatBool(coarse), func(t *testing.T) {
				b := openReserved(t)
				room := b.open(t, b.network, "#room")
				talk := numbered(room, slices.Clone(test.talk)...)
				if coarse {
					talk = wholeSeconds(talk)
				}
				if live := talk[test.live:]; len(live) > 0 {
					b.say(t, live...)
				}
				old := talk
				b.stage(t, room, "", "end", old...)
				b.settle(t)
				late := said(room, 60_000, "zeph", "after the fetch")
				b.say(t, late)
				b.place(t)
				page, err := b.reader.Page(t.Context(), room, Latest(), 100)
				if err != nil {
					t.Fatal(err)
				}
				want := append(slices.Clone(talk), late)
				if len(page.Messages) != len(want) {
					t.Fatalf("the chat has %d lines, want %d: %q", len(page.Messages), len(want), textsOf(page.Messages))
				}
				for i, m := range page.Messages {
					if m.Text != want[i].Text || m.Nick != want[i].Nick || m.Time != want[i].Time {
						t.Fatalf("line %d is %s %q at %d, want %s %q at %d", i, m.Nick, m.Text, m.Time, want[i].Nick, want[i].Text, want[i].Time)
					}
				}
				state, err := b.reader.Backfill(t.Context(), b.network)
				if err != nil {
					t.Fatal(err)
				}
				if state.Stage != BackfillDone || state.Placed != int64(test.live) || state.Skipped != int64(len(talk)-test.live) {
					t.Fatalf("the backfill ended as %+v", state)
				}
			})
		}
	}
}

func TestAFetchThatEndsInTheSecondThatLiveChatStartedKeepsEveryLine(t *testing.T) {
	for name, test := range map[string]struct {
		texts              []string
		firstLive, fetched int
	}{
		"repeats on both sides":       {[]string{"ok", "a", "ok", "b", "c", "ok", "d", "ok", "ok"}, 3, 7},
		"live chat repeats the fetch": {[]string{"a", "b", "a", "c", "b", "d", "a"}, 2, 3},
		"the same exchange again":     {[]string{"b", "a", "c", "b", "a"}, 1, 2},
	} {
		t.Run(name, func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			talk := make([]Draft, 0, len(test.texts))
			for i, text := range test.texts {
				talk = append(talk, said(room, i, "ivy", text))
			}
			talk = wholeSeconds(talk)
			b.say(t, talk[test.firstLive:test.fetched]...)
			b.stage(t, room, "", "end", talk[:test.fetched]...)
			b.say(t, talk[test.fetched:]...)
			b.settle(t)
			b.place(t)
			if got := b.texts(t, room); !slices.Equal(got, test.texts) {
				t.Fatalf("the chat reads %q, want %q", got, test.texts)
			}
		})
	}
}

func TestMessageIDsTellTwinsApart(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	first, second := said(room, 100, "ivy", "hi"), said(room, 100, "ivy", "hi")
	first.MsgID, second.MsgID = "one", "two"
	b.say(t, first)
	b.stage(t, room, "", "end", second, first)
	b.settle(t)
	b.place(t)
	page, err := b.reader.Page(t.Context(), room, Latest(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 2 || page.Messages[0].MsgID != "two" || page.Messages[1].MsgID != "one" {
		t.Fatalf("the chat holds %+v", page.Messages)
	}
}

func TestOldAndLiveMessagesMeet(t *testing.T) {
	line := func(ms int, text string) Draft { return said(0, ms, "ivy", text) }
	numberedAs := func(msgid string, draft Draft) Draft {
		draft.MsgID = msgid
		return draft
	}
	marked := func(ms int, text string) Draft { return numberedAs(text, line(ms, text)) }
	mine := func(ms int, text string) Draft {
		draft := line(ms, text)
		draft.Self, draft.Unconfirmed = true, true
		return draft
	}
	own := func(ms int, text string) Draft {
		draft := said(0, ms, "silt", text)
		draft.Self = true
		return draft
	}
	midnight := aDay - int(line(0, "").Time%aDay)
	notices := func(count int, talk ...Draft) []Draft {
		var out []Draft
		for i := range count {
			out = append(out, line(2100+i, "notice"))
		}
		return append(append([]Draft{line(1100, "a")}, out...), talk...)
	}
	for name, test := range map[string]struct {
		live, old, later []Draft
		milliseconds     bool
		want             []string
	}{
		"soju's clock runs ahead of the server's and stamps your message": {
			live: []Draft{line(5000, "a"), own(5040, "mine"), line(5020, "b"), line(5060, "c")},
			old:  []Draft{line(1000, "before"), line(5000, "a"), line(5020, "b"), own(5040, "mine"), line(5060, "c")},
			want: []string{"before", "a", "b", "a", "mine", "b", "c"},
		},
		"soju's clock and the server's agree about your message": {
			live: []Draft{line(5000, "a"), line(5020, "b"), own(5040, "mine"), line(5060, "c")},
			old:  []Draft{line(1000, "before"), line(5000, "a"), line(5020, "b"), own(5040, "mine"), line(5060, "c")},
			want: []string{"before", "a", "b", "mine", "c"},
		},
		"a notice before live chat": {
			live:  []Draft{line(4950, "notice"), line(5002, "a")},
			old:   []Draft{line(5000, "a"), line(5000, "b"), line(5000, "a")},
			later: []Draft{line(5003, "c"), line(5004, "b"), line(5005, "d"), line(5006, "a")},
			want:  []string{"a", "b", "notice", "a", "c", "b", "d", "a"},
		},
		"a notice between numbered messages": {
			live: []Draft{marked(3010, "one"), line(4000, "notice"), marked(5010, "two")},
			old:  []Draft{marked(0, "zero"), marked(1010, "one"), marked(3010, "two")},
			want: []string{"zero", "one", "notice", "two"},
		},
		"two equal messages in one millisecond, one of them live": {
			live: []Draft{line(3010, "ok")},
			old:  []Draft{line(3010, "ok"), line(3010, "ok")},
			want: []string{"ok", "ok"},
		},
		"a notice inside whole seconds": {
			live: []Draft{line(3100, "a"), line(4000, "notice"), line(5100, "b"), line(6100, "c")},
			old:  []Draft{line(1000, "before"), line(3000, "a"), line(5000, "b"), line(6000, "c")},
			want: []string{"before", "a", "notice", "b", "c"},
		},
		"fifteen notices in one second": {
			live: notices(15, line(2200, "b"), line(2210, "c")),
			old:  []Draft{line(0, "old"), line(1000, "a"), line(2000, "b"), line(2000, "c")},
			want: slices.Concat([]string{"old", "a"}, slices.Repeat([]string{"notice"}, 15), []string{"b", "c"}),
		},
		"live chat starts after the fetch and repeats its end": {
			old:   []Draft{line(5000, "ok"), line(5000, "ok")},
			later: []Draft{line(5300, "new"), line(5400, "ok"), line(5500, "ok")},
			want:  []string{"ok", "ok", "new", "ok", "ok"},
		},
		"the clock steps back after the fetch": {
			live:  []Draft{line(998_100, "c")},
			old:   []Draft{line(997_000, "a"), line(997_000, "b"), line(998_000, "c")},
			later: []Draft{line(997_200, "a"), line(997_300, "b")},
			want:  []string{"a", "b", "c", "a", "b"},
		},
		"the clock steps back in a quiet chat": {
			old:   []Draft{line(997_000, "ok"), line(998_000, "c")},
			later: []Draft{line(997_200, "ok")},
			want:  []string{"ok", "c", "ok"},
		},
		"the clock steps back to the millisecond of an equal message": {
			old:   []Draft{line(997_003, "ok"), line(998_004, "c")},
			later: []Draft{line(997_003, "ok")},
			want:  []string{"ok", "c", "ok"},
		},
		"the clock steps back between two equal messages": {
			live: []Draft{line(99_400, "ok")},
			old:  []Draft{line(100_000, "ok")},
			want: []string{"ok", "ok"},
		},
		"the clock steps back into the second of an equal message": {
			live: []Draft{line(100_400, "ok")},
			old:  []Draft{line(100_000, "ok"), line(105_000, "later")},
			want: []string{"ok", "later", "ok"},
		},
		"the clock steps back before live chat": {
			live: []Draft{line(100_500, "l0"), line(101_500, "l1")},
			old:  []Draft{line(105_000, "hi"), line(100_000, "l0"), line(101_000, "l1")},
			want: []string{"hi", "l0", "l1", "l0", "l1"},
		},
		"only one of two equal messages has a message ID": {
			live: []Draft{marked(5001, "ok")},
			old:  []Draft{line(5001, "ok"), marked(5001, "ok")},
			want: []string{"ok", "ok"},
		},
		"the older of two equal messages has the message ID": {
			live: []Draft{marked(5001, "ok")},
			old:  []Draft{marked(5001, "ok"), line(5001, "ok")},
			want: []string{"ok", "ok"},
		},
		"soju never stored a message after one with a message ID": {
			live: []Draft{marked(5000, "c"), line(5000, "ok")},
			old:  []Draft{line(5000, "ok"), marked(5000, "c")},
			want: []string{"ok", "c", "ok"},
		},
		"another message reuses a message ID": {
			old:   []Draft{numberedAs("one", line(1001, "old"))},
			later: []Draft{numberedAs("one", line(9001, "new"))},
			want:  []string{"old", "new"},
		},
		"the clock steps back to the same millisecond during a request": {
			live: []Draft{line(997_003, "ok")},
			old:  []Draft{line(997_003, "ok"), line(998_004, "c")},
			want: []string{"ok", "c", "ok"},
		},
		"live chat sees the clock step back to the same millisecond": {
			live: []Draft{line(998_004, "c"), line(997_003, "ok")},
			old:  []Draft{line(997_003, "ok"), line(998_004, "c")},
			want: []string{"ok", "c", "ok"},
		},
		"soju sends a message again and an older one is equal": {
			live: []Draft{line(100_001, "ok"), line(100_001, "ok")},
			old:  []Draft{line(100_001, "ok"), line(100_002, "wait"), line(100_001, "ok")},
			want: []string{"ok", "wait", "ok", "ok", "ok"},
		},
		"equal messages with different message IDs in whole seconds": {
			live: []Draft{numberedAs("two", line(5000, "ok"))},
			old:  []Draft{numberedAs("one", line(5000, "ok"))},
			want: []string{"ok", "ok"},
		},
		"a message ID in whole seconds when the clocks disagree": {
			live: []Draft{marked(5000, "hi")},
			old:  []Draft{line(1000, "before"), marked(3000, "hi")},
			want: []string{"before", "hi"},
		},
		"the clock steps back over midnight and soju sends messages again": {
			live: []Draft{line(midnight+5000, "x"), line(midnight-2000, "ok"), line(midnight+5000, "x")},
			old:  []Draft{line(midnight-2000, "ok"), line(midnight+5000, "x")},
			want: []string{"ok", "x", "ok", "x"},
		},
		"the old messages end in whole seconds by chance": {
			live:         []Draft{line(10_500, "ok")},
			old:          []Draft{line(10_000, "ok")},
			milliseconds: true,
			want:         []string{"ok", "ok"},
		},
		"live chat has milliseconds and one message ends in a whole second": {
			live:         []Draft{marked(10_000, "ok"), line(10_500, "b")},
			old:          []Draft{line(10_000, "ok")},
			milliseconds: true,
			want:         []string{"ok", "ok", "b"},
		},
		"an old message with a message ID equals a live one without": {
			live: []Draft{line(5001, "ok")},
			old:  []Draft{marked(5001, "ok")},
			want: []string{"ok", "ok"},
		},
		"an old message without a message ID equals a live one with": {
			live: []Draft{marked(5001, "ok")},
			old:  []Draft{line(5001, "ok")},
			want: []string{"ok", "ok"},
		},
		"the older of two equal messages has the message ID in whole seconds": {
			live: []Draft{marked(5000, "ok")},
			old:  []Draft{marked(5000, "ok"), line(5000, "ok")},
			want: []string{"ok", "ok"},
		},
		"messages that arrived in another order": {
			live: []Draft{line(3020, "b"), line(3010, "a"), line(3030, "c")},
			old:  []Draft{line(1010, "before"), line(3010, "a"), line(3020, "b"), line(3030, "c")},
			want: []string{"before", "a", "b", "a", "c"},
		},
		"soju skips the message at midnight": {
			live: []Draft{line(midnight+300, "ok"), line(midnight+2300, "after")},
			old:  []Draft{line(midnight-1000, "ok"), line(midnight+2000, "after")},
			want: []string{"ok", "ok", "after"},
		},
		"soju never stored the live message": {
			live: []Draft{line(102_400, "ok")},
			old:  []Draft{line(100_000, "ok")},
			want: []string{"ok", "ok"},
		},
		"soju never stored the live message in the second of an equal one": {
			live: []Draft{line(100_400, "ok")},
			old:  []Draft{line(100_000, "ok")},
			want: []string{"ok"},
		},
		"soju sends a message again after a reconnect": {
			live: []Draft{line(100_400, "ok"), line(100_000, "ok")},
			old:  []Draft{line(100_000, "ok"), line(100_000, "ok")},
			want: []string{"ok", "ok"},
		},
		"my message gets no echo in whole seconds": {
			live: []Draft{marked(3000, "a"), mine(4321, "mine"), marked(5000, "b")},
			old:  []Draft{line(1000, "before"), line(3000, "a"), line(4000, "mine"), line(5000, "b")},
			want: []string{"before", "mine", "a", "mine", "b"},
		},
		"my message gets no echo in milliseconds": {
			live: []Draft{line(3010, "a"), mine(9321, "mine"), line(9910, "b")},
			old:  []Draft{line(1010, "before"), line(3010, "a"), line(4310, "mine"), line(9910, "b")},
			want: []string{"before", "mine", "a", "mine", "b"},
		},
		"my message never reaches soju": {
			live: []Draft{marked(3000, "a"), mine(4321, "mine"), marked(5000, "b")},
			old:  []Draft{line(1000, "before"), line(3000, "a"), line(5000, "b")},
			want: []string{"before", "a", "mine", "b"},
		},
		"my message never reaches soju and an older one is equal": {
			live: []Draft{mine(4000, "ok"), line(5000, "b")},
			old:  []Draft{line(4000, "ok"), line(5000, "b")},
			want: []string{"ok", "ok", "b"},
		},
		"my message gets no echo and my clock is ahead": {
			live: []Draft{mine(50_000, "mine"), line(5000, "a"), line(6000, "b")},
			old:  []Draft{line(1000, "before"), line(4000, "mine"), line(5000, "a"), line(6000, "b")},
			want: []string{"before", "mine", "mine", "a", "b"},
		},
		"live chat lacks a message from someone soju hides": {
			live: []Draft{line(100_400, "a"), line(102_400, "b")},
			old:  []Draft{line(90_000, "old"), line(100_000, "a"), line(101_000, "hidden"), line(102_000, "b")},
			want: []string{"old", "a", "hidden", "a", "b"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			if !test.milliseconds && !slices.ContainsFunc(test.old, func(d Draft) bool { return d.Time%1000 != 0 }) {
				test.live, test.later = wholeSecondTimes(test.live), wholeSecondTimes(test.later)
			}
			b.say(t, numbered(room, test.live...)...)
			b.stage(t, room, "", "end", numbered(room, test.old...)...)
			b.say(t, numbered(room, test.later...)...)
			b.settle(t)
			b.place(t)
			if got := b.texts(t, room); !slices.Equal(got, test.want) {
				t.Fatalf("the chat reads %q, want %q", got, test.want)
			}
		})
	}
}

func TestAnAnswerThatCameLateLeavesTheRestOfTheChatAlone(t *testing.T) {
	for _, coarse := range []bool{false, true} {
		t.Run("seconds="+strconv.FormatBool(coarse), func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			mine := said(0, 2300, "silt", "mine")
			mine.Self = true
			typed := mine
			typed.Time, typed.Unconfirmed = said(0, 200, "", "").Time, true
			talk := []Draft{said(0, 0, "ivy", "before"), said(0, 100, "ivy", "a"), said(0, 1200, "ivy", "ok"), said(0, 1500, "oak", "b"), mine, said(0, 2400, "ivy", "ok"), said(0, 3100, "oak", "c")}
			if coarse {
				talk = wholeSecondTimes(talk)
			}
			answer := talk[4]
			saved := b.say(t, numbered(room, talk[1], typed, talk[2], talk[3])...)
			confirmed, err := b.store.Confirm(t.Context(), saved[1].ID, answer.Time, "")
			if err != nil {
				t.Fatal(err)
			}
			if confirmed.Time != typed.Time {
				t.Errorf("the message moved from %d to %d, behind the ones after it", typed.Time, confirmed.Time)
			}
			b.say(t, numbered(room, talk[5], talk[6])...)
			b.stage(t, room, "", "end", numbered(room, talk...)...)
			b.settle(t)
			b.place(t)
			if got, want := b.texts(t, room), []string{"before", "a", "mine", "ok", "b", "ok", "c"}; !slices.Equal(got, want) {
				t.Fatalf("the chat reads %q, want %q", got, want)
			}
		})
	}
}

func TestAMessageIDMatchesWhenTheClocksDisagree(t *testing.T) {
	for _, drift := range []domain.UnixMilli{-40, 40, -2000, 2000} {
		t.Run(strconv.Itoa(int(drift)), func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			live := said(room, 3010, "ivy", "hi")
			live.MsgID = "one"
			stored := live
			stored.Time += drift
			b.say(t, live)
			b.stage(t, room, "", "end", said(room, 0, "oak", "before"), stored)
			b.settle(t)
			b.place(t)
			if got := b.texts(t, room); !slices.Equal(got, []string{"before", "hi"}) {
				t.Fatalf("the chat reads %q", got)
			}
		})
	}
}

func TestNoOldMessageIsLostWhenNothingMatches(t *testing.T) {
	for name, times := range map[string][]int{
		"clock jumped back earlier": {9000, 1000, 2000},
		"live chat missed the end":  {1000, 2000, 9000},
	} {
		t.Run(name, func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			b.say(t, said(room, 5000, "ivy", "live"))
			want := make([]string, 0, len(times)+1)
			old := make([]Draft, 0, len(times))
			for i, ms := range times {
				text := "old " + strconv.Itoa(i)
				old, want = append(old, said(room, ms, "oak", text)), append(want, text)
			}
			b.stage(t, room, "", "end", old...)
			b.settle(t)
			b.place(t)
			if got := b.texts(t, room); !slices.Equal(got, append(want, "live")) {
				t.Fatalf("the chat reads %q", got)
			}
		})
	}
}

func TestRepliesInADeletedChatDoNotStopTheOthers(t *testing.T) {
	b := openReserved(t)
	kept, gone := b.open(t, b.network, "#kept"), b.open(t, b.network, "#gone")
	answer := said(gone, 5000, "ivy", "answer")
	answer.Origin.ReplyTo = "nowhere"
	b.say(t, answer)
	b.stage(t, gone, "", "end", said(gone, 0, "oak", "question"))
	b.stage(t, kept, "", "end", said(kept, 0, "oak", "kept"))
	endFetches(t, b.store, b.network)
	if _, err := b.store.writer.ExecContext(t.Context(), `UPDATE buffers SET deleting=1 WHERE id=?`, gone); err != nil {
		t.Fatal(err)
	}
	_, found, err := b.store.findOverlaps(t.Context(), b.network)
	if err != nil {
		t.Fatal(err)
	}
	if _, compared := found[gone]; compared {
		t.Fatalf("a chat on its way out was compared: %+v", found)
	}
	tx, err := b.store.writer.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(t.Context(), `DELETE FROM message_log WHERE buffer_id=?1; DELETE FROM buffers WHERE id=?1`, gone); err != nil {
		t.Fatal(err)
	}
	if err := (question{gone, "nowhere"}).await(t.Context(), tx, 1); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnansweredReplyIsForgottenAtTheEnd(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	answer := said(room, 5000, "ivy", "answer")
	answer.Origin.ReplyTo = "nowhere"
	b.say(t, answer)
	b.stage(t, room, "", "end", answer)
	b.settle(t)
	b.place(t)
	var waiting int
	if err := b.store.writer.QueryRowContext(t.Context(), `SELECT count(*) FROM backfill_replies`).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if waiting != 0 {
		t.Fatalf("%d replies still wait", waiting)
	}
}

func TestLinesOnlyTheServerSentDoNotHideTheOverlap(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	notice := said(room, 4000, "server", "welcome back")
	notice.Kind = domain.KindNotice
	joined := said(room, 3900, "zeph", "")
	joined.Kind = domain.KindJoin
	common := said(room, 5000, "ivy", "both saw this")
	b.say(t, joined, notice, common)
	b.stage(t, room, "", "end", said(room, 1000, "oak", "old"), common)
	b.settle(t)
	b.place(t)
	want := []string{"old", "", "welcome back", "both saw this"}
	if got := b.texts(t, room); !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}

func TestPrivateNoticesThatLiveChatKeptInTheServerBufferAreLeftOut(t *testing.T) {
	b := openReserved(t)
	server, _, err := b.store.EnsureBuffer(t.Context(), b.network, domain.ServerBufferName, domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	chat, _, err := b.store.EnsureBuffer(t.Context(), b.network, "ChanServ", domain.BufferQuery, false)
	if err != nil {
		t.Fatal(err)
	}
	notice := func(buffer domain.BufferID, ms int, nick, text string) Draft {
		draft := said(buffer, ms, nick, text)
		draft.Kind = domain.KindNotice
		return draft
	}
	sent := notice(server.ID, 7000, "silt", "chanserv: again")
	sent.Self = true
	turned := notice(server.ID, 4000, "silt", "chanserv: turned away")
	turned.Self, turned.Unconfirmed = true, true
	b.say(t, turned, said(chat.ID, 5000, "silt", "op me"), notice(server.ID, 6000, "ChanServ", "done"), notice(server.ID, 6500, "zeph", "hello"), sent, said(chat.ID, 8000, "silt", "thanks"))
	kept, err := b.reader.Unconfirmed(t.Context(), turned)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.Refuse(t.Context(), kept); err != nil {
		t.Fatal(err)
	}
	b.stage(t, chat.ID, "", "end", notice(0, 1000, "ChanServ", "welcome"), notice(0, 4000, "silt", "turned away"), said(0, 5000, "silt", "op me"), notice(0, 6000, "ChanServ", "done"), notice(0, 7000, "silt", "again"), said(0, 8000, "silt", "thanks"))
	b.settle(t)
	b.place(t)
	if got, want := b.texts(t, chat.ID), []string{"welcome", "turned away", "op me", "thanks"}; !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}

func TestOldMessagesMatchSpeechThatARelayPassedOn(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	relayed := said(room, 5000, "relay", "<ivy> hello")
	plain := relayed
	relayed.Speaker, relayed.Cut = "ivy", len("<ivy> ")
	b.say(t, relayed)
	b.stage(t, room, "", "end", said(room, 1000, "oak", "old"), plain)
	b.settle(t)
	b.place(t)
	if got, want := b.texts(t, room), []string{"old", "hello"}; !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}
