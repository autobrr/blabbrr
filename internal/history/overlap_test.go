package history

import (
	"math/rand/v2"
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
	out := slices.Clone(lines)
	for i := range out {
		out[i].Time -= out[i].Time % 1000
		out[i].MsgID = ""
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
		"clock steps back":               {talk: []Draft{said(0, 9000, "oak", "a"), hi(4000), said(0, 4100, "oak", "b"), hi(9900)}, live: 2},
	}
	for name, test := range tests {
		for _, coarse := range []bool{false, true} {
			t.Run(name+"/seconds="+strconv.FormatBool(coarse), func(t *testing.T) {
				b := openReserved(t)
				room := b.open(t, b.network, "#room")
				talk := numbered(room, slices.Clone(test.talk)...)
				if live := talk[test.live:]; len(live) > 0 {
					b.say(t, live...)
				}
				old := talk
				if coarse {
					old = wholeSeconds(talk)
				}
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
					at := want[i].Time
					if coarse && i < test.live {
						at -= at % 1000
					}
					if m.Text != want[i].Text || m.Nick != want[i].Nick || m.Time != at {
						t.Fatalf("line %d is %s %q at %d, want %s %q at %d", i, m.Nick, m.Text, m.Time, want[i].Nick, want[i].Text, at)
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
			b.say(t, talk[test.firstLive:]...)
			b.stage(t, room, "", "end", wholeSeconds(talk[:test.fetched])...)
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

func TestTheOverlapIsFoundBesideOddLines(t *testing.T) {
	line := func(ms int, text string) Draft { return said(0, ms, "ivy", text) }
	marked := func(ms int, text string) Draft {
		draft := line(ms, text)
		draft.MsgID = text
		return draft
	}
	for name, test := range map[string]struct {
		live, old []Draft
		until     int
		want      []string
	}{
		"a notice before live chat": {
			live: []Draft{line(4950, "notice"), line(5002, "a"), line(5003, "c"), line(5004, "b"), line(5005, "d"), line(5006, "a")},
			old:  []Draft{line(5000, "a"), line(5000, "b"), line(5000, "a")},
			want: []string{"a", "b", "notice", "a", "c", "b", "d", "a"},
		},
		"a notice between numbered messages": {
			live: []Draft{marked(3010, "one"), line(4000, "notice"), marked(5010, "two")},
			old:  []Draft{marked(0, "zero"), marked(1010, "one"), marked(3010, "two")},
			want: []string{"zero", "one", "notice", "two"},
		},
		"a notice inside whole seconds": {
			live: []Draft{line(3100, "a"), line(4000, "notice"), line(5100, "b"), line(6100, "c")},
			old:  []Draft{line(1000, "before"), line(3000, "a"), line(5000, "b"), line(6000, "c")},
			want: []string{"before", "a", "notice", "b", "c"},
		},
		"live chat repeats a line from before the clock jumped": {
			live: []Draft{line(100_500, "l0"), line(101_500, "l1"), line(105_500, "hi")},
			old:  []Draft{line(105_000, "hi"), line(105_000, "x"), line(100_000, "pre"), line(100_000, "l0"), line(101_000, "l1")},
			want: []string{"hi", "x", "pre", "l0", "l1", "hi"},
		},
		"a quiet chat with a notice": {
			live:  []Draft{line(100_100, "a"), line(100_200, "notice"), line(100_300, "b")},
			old:   []Draft{line(90_000, "old"), line(100_000, "a"), line(100_000, "b")},
			until: 110_000,
			want:  []string{"old", "a", "notice", "b"},
		},
		"the clock steps back after the fetch": {
			live:  []Draft{line(997_800, "b"), line(998_100, "c"), line(997_200, "a"), line(997_300, "b")},
			old:   []Draft{line(997_000, "a"), line(997_000, "b"), line(998_000, "c")},
			until: 999_000,
			want:  []string{"a", "b", "c", "a", "b"},
		},
		"live chat starts after the fetch and repeats its end": {
			live: []Draft{line(5300, "a"), line(5400, "b"), line(5500, "ok")},
			old:  []Draft{line(5000, "before"), line(5000, "ok")},
			want: []string{"before", "ok", "a", "b", "ok"},
		},
		"many notices in the second where the fetch ends": {
			live:  []Draft{line(1100, "a"), line(2100, "n"), line(2110, "n"), line(2120, "n"), line(2130, "n"), line(2140, "n"), line(2150, "n"), line(2160, "n"), line(2170, "n"), line(2200, "b1"), line(2210, "b2"), line(2220, "b3"), line(2230, "b4"), line(2240, "b5")},
			old:   []Draft{line(0, "old"), line(1000, "a"), line(2000, "b1"), line(2000, "b2"), line(2000, "b3"), line(2000, "b4"), line(2000, "b5")},
			until: 2500,
			want:  []string{"old", "a", "n", "n", "n", "n", "n", "n", "n", "n", "b1", "b2", "b3", "b4", "b5"},
		},
		"many notices": {
			live: []Draft{line(5100, "a"), line(5200, "n"), line(5300, "n"), line(5400, "n"), line(5500, "n"), line(5600, "n"), line(5700, "n"), line(6100, "b"), line(7100, "c")},
			old:  []Draft{line(1000, "old"), line(5000, "a"), line(6000, "b"), line(7000, "c")},
			want: []string{"old", "a", "n", "n", "n", "n", "n", "n", "b", "c"},
		},
		"messages that arrived in another order": {
			live: []Draft{line(3020, "b"), line(3010, "a"), line(3030, "c")},
			old:  []Draft{line(1010, "before"), line(3010, "a"), line(3020, "b"), line(3030, "c")},
			want: []string{"before", "b", "a", "c"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			b.say(t, numbered(room, test.live...)...)
			page := BackfillPage{Buffer: room, Through: "end", CompleteUntil: said(room, test.until, "", "").Time, Lines: numbered(room, test.old...)}
			if err := b.store.StageBackfill(t.Context(), b.network, page); err != nil {
				t.Fatal(err)
			}
			b.settle(t)
			b.place(t)
			if got := b.texts(t, room); !slices.Equal(got, test.want) {
				t.Fatalf("the chat reads %q, want %q", got, test.want)
			}
		})
	}
}

func TestLiveChatAfterTheFetchIsNoOverlap(t *testing.T) {
	line := func(ms int, text string) Draft { return said(0, ms, "ivy", text) }
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	b.say(t, numbered(room, line(998_100, "c"))...)
	newest, err := b.reader.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page := BackfillPage{
		Buffer: room, Through: "end", CompleteUntil: said(room, 999_200, "", "").Time, SavedThrough: newest,
		Lines: numbered(room, line(997_000, "a"), line(997_000, "b"), line(998_000, "c")),
	}
	if err := b.store.StageBackfill(t.Context(), b.network, page); err != nil {
		t.Fatal(err)
	}
	b.say(t, numbered(room, line(997_200, "a"), line(997_300, "b"))...)
	b.settle(t)
	b.place(t)
	if got, want := b.texts(t, room), []string{"a", "b", "c", "a", "b"}; !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}

func TestRandomTalkMeetsLiveChatExactlyOnce(t *testing.T) {
	const serverNotice = -1
	random := rand.New(rand.NewPCG(1, 2))
	for run := range 20_000 {
		talk := make([]sighting, 5+random.IntN(30))
		at := domain.UnixMilli(1_000_000 + random.IntN(1000))
		for i := range talk {
			at += domain.UnixMilli(1 + random.IntN(600))
			talk[i] = sighting{id: int64(i + 1), at: at, said: random.IntN(3)}
		}
		firstLive := random.IntN(len(talk))
		until := talk[firstLive].at + 1000 + domain.UnixMilli(random.IntN(5000))
		var fetched []sighting
		for _, line := range talk {
			if line.at < until {
				fetched = append(fetched, line)
			}
		}
		var live []sighting
		for _, line := range talk[firstLive:] {
			if random.IntN(10) == 0 {
				live = append(live, sighting{at: line.at, said: serverNotice})
			}
			live = append(live, line)
		}
		if run%2 == 0 {
			for i := range fetched {
				fetched[i].at = wholeSecond(fetched[i].at)
			}
		}
		first := firstShared(live, fetched, wholeSecond(until))
		kept := fetched[:first]
		if stray := strayCopies(live, fetched, first); len(stray) != 0 || !slices.EqualFunc(kept, talk[:firstLive], func(a, b sighting) bool { return a.said == b.said }) {
			t.Fatalf("run %d: live chat starts at line %d of %+v, but %d old lines stay and %v go", run, firstLive, talk, first, stray)
		}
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
	if _, err := b.store.writer.ExecContext(t.Context(), `UPDATE buffers SET deleting=1 WHERE id=?`, gone); err != nil {
		t.Fatal(err)
	}
	_, found, err := b.store.findOverlaps(t.Context(), b.network)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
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
