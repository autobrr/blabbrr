package history

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func archiveFixture(t *testing.T, room domain.BufferID, start, count int) []Draft {
	t.Helper()
	var lines []Draft
	for n := start; n < start+count; n++ {
		text := fmt.Sprintf("Example.Scene.News.S01E%03d.1080p.WEB.H264-Blabbrr : https://irc.example/new?id=%d", n, n)
		if n%41 == 0 {
			text += " RareComet Ωß [a%_] / 水"
		}
		nick := "bot"
		if n%5 == 1 {
			nick = "ivy"
		}
		draft := line(room, 1000-n, nick, text)
		draft.MsgID = fmt.Sprintf("upstream-%d-%d", room, n)
		lines = append(lines, draft)
	}
	return lines
}

func sealForTest(t *testing.T, r rooms, room domain.BufferID, through domain.MessageID) {
	t.Helper()
	var n int
	for range 64 {
		result, err := r.store.Seal(t.Context(), SealRequest{Buffer: room, Through: through, Cutoff: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if result.Next == 0 {
			if n == 0 {
				t.Fatal("did not compress any messages")
			}
			return
		}
		n += result.Records
	}
	t.Fatal("compression failed to make progress")
}

func archiveHits(t *testing.T, r rooms, req SearchRequest) []domain.Message {
	t.Helper()
	var hits []domain.Message
	for range 1024 {
		page, err := r.reader.Search(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		hits = append(hits, page.Hits...)
		if page.Next == 0 {
			return hits
		}
		if req.Before > 0 && page.Next >= req.Before {
			t.Fatalf("cursor stalled: %+v", req)
		}
		req.Before = page.Next
	}
	t.Fatal("search did not finish")
	return nil
}

func TestCompressedAndLiveHistoryAgree(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE search_ranges SET last_id=197"); err != nil {
		t.Fatal(err)
	}
	a, b := archiveFixture(t, r.lounge, 0, 320), archiveFixture(t, r.help, 0, 320)
	var drafts []Draft
	for i := range a {
		drafts = append(drafts, a[i], b[i])
	}
	r.say(t, drafts...)
	messages, _, err := r.reader.Since(ctx, 0, 800)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) < 100 {
		t.Fatal("history is too short")
	}
	want := map[SearchRequest][]domain.Message{}
	for _, q := range []string{"RareComet", "RareComet Ωß", "raREcOMet in:#help", "[a%_]", "2026", "Ωß", "水", "Example.Scene -RareComet", "from:ivy 1080p", "s01e130.*", "not-a-match", "has:link \"RareComet\""} {
		for _, scope := range []domain.BufferID{0, r.lounge} {
			req := SearchRequest{Text: q, Scope: scope, Limit: 31}
			want[req] = archiveHits(t, r, req)
		}
	}
	change := RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 120}}
	now := time.Now()
	preview, err := r.reader.PreviewRetention(ctx, change, now)
	if err != nil {
		t.Fatal(err)
	}
	sealForTest(t, r, r.lounge, 570)
	sealForTest(t, r, r.help, 488)
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.MessageID{1, 2, 47, 197, 288, 399} {
		m, err := r.reader.Message(ctx, id)
		if err != nil || !reflect.DeepEqual(m, messages[id-1]) {
			t.Fatalf("message %d changed: %#v %v", id, m, err)
		}
	}
	after, _, err := r.reader.Since(ctx, 0, 800)
	if err != nil || !reflect.DeepEqual(after, messages) {
		t.Fatalf("replay changed: %d %v", len(after), err)
	}
	if p, err := r.reader.PreviewRetention(ctx, change, now); err != nil || !reflect.DeepEqual(preview, p) {
		t.Fatalf("preview changed: %+v %+v %v", preview, p, err)
	}
	for req, expected := range want {
		actual := archiveHits(t, r, req)
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("hits changed for %+v: %d %v instead of %d %v", req, len(actual), ids(actual[:min(8, len(actual))]), len(expected), ids(expected[:min(8, len(expected))]))
		}
	}
}

func TestPruneRewritesOnlyCompressedSurvivors(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.lounge, 0, 128)...)
	sealForTest(t, r, r.lounge, 128)
	old := cachedMessage(t, r)
	if err := r.store.Bookmark(ctx, 3, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 2}}, 0, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expiry: %d %v", len(jobs), err)
	}
	for range 20 {
		batch, ok, err := jobs[0].Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if _, _, err := r.store.PruneStep(ctx, batch, now); err != nil {
			t.Fatal(err)
		}
	}
	var raw []byte
	if err := r.store.writer.QueryRowContext(ctx, "SELECT data FROM history_blocks").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	lines, err := decodeBlock(raw)
	if err != nil {
		t.Fatal(err)
	}
	var kept []domain.MessageID
	for _, line := range lines {
		kept = append(kept, line.id)
	}
	if !slices.Equal(kept, []domain.MessageID{3, 127, 128}) {
		t.Fatalf("retained compressed text %v", kept)
	}
	if _, err := r.reader.Message(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired #1: %v", err)
	}
	assertEvicted(t, old)
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestSealRollbackAndDamage(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.lounge, 0, 128)...)
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER stop_seal BEFORE UPDATE OF block_id ON message_log WHEN NEW.id=91 BEGIN SELECT RAISE(ABORT, 'out of space'); END`); err != nil {
		t.Fatal(err)
	}
	req := SealRequest{Buffer: r.lounge, Through: 128, Cutoff: time.Now().Add(time.Hour)}
	if _, err := r.store.Seal(ctx, req); err == nil {
		t.Fatal("seal accepted a write failure")
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	if hits := archiveHits(t, r, SearchRequest{Text: "Example.Scene", Limit: 50}); len(hits) != 128 {
		t.Fatal("failed seal changed history")
	}
	if _, err := r.store.writer.ExecContext(ctx, "DROP TRIGGER stop_seal"); err != nil {
		t.Fatal(err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := r.store.Seal(canceled, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	sealForTest(t, r, r.lounge, 128)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_blocks SET data=x'00'"); err != nil {
		t.Fatal(err)
	}
	if err := verifyIndexes(ctx, r.store.writer); !errors.Is(err, errBlock) {
		t.Fatalf("damaged archive passed verification: %v", err)
	}
	if _, err := r.reader.Message(ctx, 1); err == nil {
		t.Error("empty message on damaged history")
	}
	if _, err := r.reader.Search(ctx, SearchRequest{Text: "Example.Scene", Limit: 50}); err == nil {
		t.Error("search silently lost damaged history")
	}
}

func TestShortSearchSkipsCompressedMessagesInItsRecentWindow(t *testing.T) {
	r := openRooms(t)
	r.say(t, archiveFixture(t, r.help, 0, 180)...)
	sealForTest(t, r, r.help, 180)
	r.say(t, archiveFixture(t, r.help, 180, 3)...)
	req := search{hotOnly: true}
	floor, err := req.scanThrough(t.Context(), r.reader.db, 184, 3)
	if err != nil || floor != 0 {
		t.Fatalf("compressed rows used up the recent scan budget, stopped at %d: %v", floor, err)
	}
	floor, err = req.scanThrough(t.Context(), r.reader.db, 184, 2)
	if err != nil || floor != 181 {
		t.Fatalf("recent rows skipped at %d: %v", floor, err)
	}
}

func TestSearchGetsPastOverlappingCompressedRooms(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	rooms := make([]domain.BufferID, 144)
	for i := range rooms {
		room, _, err := r.store.EnsureBuffer(ctx, 1, fmt.Sprintf("#archive%d", i), domain.BufferChannel, false)
		if err != nil {
			t.Fatal(err)
		}
		rooms[i] = room.ID
	}
	hit := r.say(t, line(r.lounge, 0, "ivy", "ocean road"))[0]
	var drafts []Draft
	for n := range 16 {
		for _, room := range rooms {
			drafts = append(drafts, line(room, n, "bot", []string{"ocean", "road"}[n%2]+" the same long message in every channel, with enough text to compress repeated lines"))
		}
	}
	sent := r.say(t, drafts...)
	last := sent[len(sent)-1].ID
	for _, room := range rooms {
		sealForTest(t, r, room, last)
	}
	result, err := r.reader.Search(ctx, SearchRequest{Text: "ocean road", Before: last - 130, Limit: 40})
	if err != nil || len(result.Hits) != 1 || result.Hits[0].ID != hit.ID || result.Next != 0 {
		t.Fatalf("search paused in overlapping rooms after %d messages with %v hits: %v", last-result.Next, ids(result.Hits), err)
	}
}

func cachedMessage(t *testing.T, r rooms) *decodedBlock {
	t.Helper()
	if _, err := r.reader.Message(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	var data []byte
	if err := r.store.reader.QueryRowContext(t.Context(), "SELECT data FROM history_blocks").Scan(&data); err != nil {
		t.Fatal(err)
	}
	old := cachedBlock(data).Load()
	if old == nil || !slices.Equal(old.data, data) {
		t.Fatal("expected to load the archived message")
	}
	return old
}

func assertEvicted(t *testing.T, old *decodedBlock) {
	t.Helper()
	if next := cachedBlock(old.data).Load(); next != nil && slices.Equal(next.data, old.data) {
		t.Fatal("original text stayed in the decompression cache")
	}
}

func TestRemovingArchivedHistoryEvictsTheOldText(t *testing.T) {
	var old *decodedBlock
	t.Run("shutdown", func(t *testing.T) {
		r := openRooms(t)
		r.say(t, archiveFixture(t, r.lounge, 0, 128)...)
		sealForTest(t, r, r.lounge, 128)
		old = cachedMessage(t, r)
	})
	if old == nil {
		return
	}
	assertEvicted(t, old)
	r := openRooms(t)
	r.say(t, archiveFixture(t, r.lounge, 0, 128)...)
	sealForTest(t, r, r.lounge, 128)
	old = cachedMessage(t, r)
	if err := r.store.DeleteNetwork(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	assertEvicted(t, old)
	if _, err := r.reader.Message(t.Context(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted #1: %v", err)
	}
}

func TestCommonSearchDoesNotOpenOlderBlocksForAFullPage(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.help, 0, 64)...)
	compressed := archiveFixture(t, r.lounge, 64, 192)
	recent := archiveFixture(t, r.help, 64, 192)
	var drafts []Draft
	var want []domain.MessageID
	for i := range compressed {
		drafts = append(drafts, recent[i])
		want = append(want, domain.MessageID(64+len(drafts)))
		if i%6 != 0 {
			compressed[i].Text = "some other message"
		} else {
			want = append(want, domain.MessageID(65+len(drafts)))
		}
		drafts = append(drafts, compressed[i])
	}
	r.say(t, drafts...)
	sealForTest(t, r, r.help, 64)
	sealForTest(t, r, r.lounge, 448)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_blocks SET data=x'00' WHERE last_id=64"); err != nil {
		t.Fatal(err)
	}
	req := SearchRequest{Text: "Example.Scene", Limit: 40}
	for n := range 4 {
		page, err := r.reader.Search(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Hits) != req.Limit || page.Next != want[len(want)-req.Limit] {
			t.Fatalf("page %d: hits %d, next %d", n, len(page.Hits), page.Next)
		}
		for i, m := range page.Hits {
			id := want[len(want)-1]
			if m.ID != id {
				t.Fatalf("page %d hit %d got #%d, want #%d", n, i, m.ID, id)
			}
			want = want[:len(want)-1]
		}
		req.Before = page.Next
	}
	req.Before = 65
	if _, err := r.reader.Search(ctx, req); !errors.Is(err, errBlock) {
		t.Fatalf("expected the damaged block when searching earlier: %v", err)
	}
}

func TestQuotedExclusionLeavesOutOnlyWholeWords(t *testing.T) {
	r := openRooms(t)
	texts := []string{"report red car", "report RED CAR!", "report red carpet", "report scarred car", "report car red", "report één", "report éénmaal"}
	drafts := make([]Draft, 768)
	for i := range drafts {
		drafts[i] = line(r.lounge, i, "ivy", texts[i%len(texts)])
	}
	messages := r.say(t, drafts...)
	check := func(when string) {
		t.Helper()
		for _, test := range []struct {
			text     string
			excluded []string
			hidden   []string
		}{
			{`report -"red car"`, []string{"red car"}, texts[:2]},
			{`from:ivy -"red car"`, []string{"red car"}, texts[:2]},
			{`report -"ÉÉN"`, []string{"ÉÉN"}, texts[5:6]},
			{`report -car`, []string{"car"}, texts[:5]},
			{`report -"red car" -carpet`, []string{"carpet", "red car"}, texts[:3]},
			{`report -"red" -red`, []string{"red", "red"}, texts[:5]},
		} {
			var want []domain.MessageID
			for _, message := range slices.Backward(messages) {
				if !slices.Contains(test.hidden, message.Text) {
					want = append(want, message.ID)
				}
			}
			req := SearchRequest{Text: test.text, Limit: 31}
			if got := ids(archiveHits(t, r, req)); !slices.Equal(got, want) {
				t.Errorf("%s, search %q found %d messages, want %d", when, test.text, len(got), len(want))
			}
			page, err := r.reader.Search(t.Context(), req)
			if err != nil || !slices.Equal(page.Query.Excluded, test.excluded) {
				t.Errorf("%s, search %q reports %q as left out, want %q: %v", when, test.text, page.Query.Excluded, test.excluded, err)
			}
		}
	}
	check("before compression")
	sealForTest(t, r, r.lounge, messages[383].ID)
	check("half compressed")
	sealForTest(t, r, r.lounge, messages[len(messages)-1].ID)
	check("after compression")
}

func TestInterleavedSearchKeepsSparseMatchesInOrder(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE search_ranges SET last_id=251"); err != nil {
		t.Fatal(err)
	}
	var drafts []Draft
	var want []domain.MessageID
	for n := range 80 {
		for i := range 6 {
			q := "some other message"
			if i == 3 && n%9 == 0 {
				q = "comet RareComet"
			}
			drafts = append(drafts, line(r.help, n, "user", q))
			if i == 3 && n%9 == 0 {
				want = append(want, domain.MessageID(len(drafts)))
			}
		}
		drafts = append(drafts, line(r.lounge, n, "bot", fmt.Sprintf("comet in a repeating long line with a different number %d", n)))
		want = append(want, domain.MessageID(len(drafts)))
	}
	r.say(t, drafts...)
	sealForTest(t, r, r.lounge, 560)
	sealForTest(t, r, r.help, 280)
	slices.Reverse(want)
	for _, limit := range []int{1, 2, 7, 40, 200} {
		got := archiveHits(t, r, SearchRequest{Text: "comet", Limit: limit})
		if !slices.Equal(ids(got), want) {
			t.Fatalf("limit %d got %d mixed matches, want %d", limit, len(got), len(want))
		}
	}
}

func TestSearchingCompressedTextPreservesOriginalSpellingAndStyle(t *testing.T) {
	r := openRooms(t)
	drafts := make([]Draft, 768)
	for i := range drafts {
		word := "LOUD"
		if i%13 == 0 {
			word = "LOUD Kilo Åland"
		}
		d := line(r.lounge, i, "announcer", fmt.Sprintf("%s item %d", word, i))
		d.Style = []domain.Span{{Text: d.Text, Bold: true}}
		drafts[i] = d
	}
	messages := r.say(t, drafts...)
	want := map[SearchRequest][]domain.Message{}
	for _, text := range []string{"LOUD -item", "lOuD ÅLAND", "kilo", "loud -åland", "\"LOUD\" -ITEM", "loud -Åland", "LOUD item 12"} {
		req := SearchRequest{Text: text, Limit: 31}
		want[req] = archiveHits(t, r, req)
	}
	sealForTest(t, r, r.lounge, messages[len(messages)-1].ID)
	for req, original := range want {
		got := archiveHits(t, r, req)
		if !reflect.DeepEqual(got, original) {
			t.Fatalf("%q changed after compression, got %d messages, want %d", req.Text, len(got), len(original))
		}
	}
	got, _, err := r.reader.Since(t.Context(), 0, len(messages))
	if err != nil || !reflect.DeepEqual(got, messages) {
		t.Fatalf("read after search returned %d of %d messages: %v", len(got), len(messages), err)
	}
}

func TestSearchIgnoresTheCaseOfEveryLetter(t *testing.T) {
	r := openRooms(t)
	drafts := make([]Draft, 768)
	for i := range drafts {
		drafts[i] = line(r.lounge, i, "ivy", fmt.Sprintf("filler %d", i))
	}
	drafts[100].Text = "Øyeblikk, jeg er PÅ vei"
	drafts[200].Text = "et øyeblikk på vei"
	drafts[300].Text = "Привет всем"
	messages := r.say(t, drafts...)
	check := func(when string) {
		t.Helper()
		for text, want := range map[string][]domain.MessageID{
			"øyeblikk":       {messages[200].ID, messages[100].ID},
			"ØYEBLIKK":       {messages[200].ID, messages[100].ID},
			"på":             {messages[200].ID, messages[100].ID},
			"привет":         {messages[300].ID},
			"vei -øyeblikk":  nil,
			"всем -ПРИВЕТИК": {messages[300].ID},
		} {
			if got := archiveHits(t, r, SearchRequest{Text: text, Limit: 20}); !slices.EqualFunc(got, want, func(m domain.Message, id domain.MessageID) bool { return m.ID == id }) {
				t.Errorf("%s, search %q found %v, want %v", when, text, ids(got), want)
			}
		}
	}
	check("before compression")
	sealForTest(t, r, r.lounge, messages[len(messages)-1].ID)
	check("after compression")
}
