package history

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestSearchKeepsWildcardsLiteralAcrossUnicodeCaseChanges(t *testing.T) {
	r := openRooms(t)
	msgs := r.say(t,
		line(r.lounge, 0, "ivy", "ÉX_abc"),
		line(r.lounge, 1, "ivy", "ÉX%abc"),
		line(r.lounge, 2, "ivy", "ÉX-abc"),
		line(r.lounge, 3, "ivy", "ÉXabc"),
	)
	for i, term := range []string{"éx_abc", "éx%abc"} {
		for _, suffix := range []string{"", " before:2027-01-01"} {
			q := term + suffix
			page, err := r.reader.Search(t.Context(), SearchRequest{Text: q, Limit: 1})
			if err != nil || len(page.Hits) != 1 || page.Hits[0].ID != msgs[i].ID || page.Next != 0 {
				t.Errorf("search %q got %v, next %d, error %v", q, ids(page.Hits), page.Next, err)
			}
		}
	}
}

func TestShortSearchMakesProgressThroughEmptyWindows(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	first := r.say(t, line(r.lounge, 0, "ivy", "π₁ before everything"))[0]
	fillSearchHistory(t, r.store, r.lounge, "ivy", "the quick brown fox")
	for _, scope := range []domain.BufferID{0, r.lounge} {
		request := SearchRequest{Scope: scope, Text: "π₁", Limit: 4}
		if scope != 0 {
			request.Before = first.ID + 40002
		}
		result, err := r.reader.Search(ctx, request)
		if err != nil || len(result.Hits) > 0 || result.Next == 0 || result.Empty {
			t.Fatalf("first page must make partial progress without claiming a miss, got %+v %v", result, err)
		}
		r.say(t, line(r.lounge, 1, "ivy", "π₁ new arrival"))
		var ids []domain.MessageID
		for round := range 16 {
			request.Before = result.Next
			result, err = r.reader.Search(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			for _, hit := range result.Hits {
				ids = append(ids, hit.ID)
			}
			if result.Next == 0 {
				break
			}
			if result.Next >= request.Before || round == 15 {
				t.Fatalf("cursor stalled at %d after %d", result.Next, request.Before)
			}
		}
		if !slices.Equal(ids, []domain.MessageID{first.ID}) {
			t.Fatalf("hit ids %v, want only %v", ids, first.ID)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.reader.Search(canceled, SearchRequest{Text: "π₁"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel returned %v", err)
	}
}

func TestAShortSearchReachesOldMessagesInOneCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := openRooms(t)
		first := r.say(t, line(r.lounge, 0, "ivy", "gg"))[0]
		fillSearchHistory(t, r.store, r.lounge, "ivy", "the quick brown fox")
		request := SearchRequest{Text: "gg", Limit: 4}
		stretch, err := r.reader.Search(t.Context(), request)
		if err != nil || len(stretch.Hits) != 0 || stretch.Next == 0 {
			t.Fatalf("one stretch found %v and more from %d, want only more: %v", ids(stretch.Hits), stretch.Next, err)
		}
		holdReader(t, r.store, 500*time.Millisecond)
		result, err := r.reader.SearchBack(t.Context(), request)
		if err != nil || !slices.Equal(ids(result.Hits), []domain.MessageID{first.ID}) {
			t.Fatalf("found %v and more from %d, want %d: %v", ids(result.Hits), result.Next, first.ID, err)
		}
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := r.reader.SearchBack(canceled, request); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel returned %v", err)
		}
	})
}

func TestAShortSearchGoesOnFromWhereItsTimeRanOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := openRooms(t)
		first := r.say(t, line(r.lounge, 0, "ivy", "gg"))[0]
		fillSearchHistory(t, r.store, r.lounge, "ivy", "the quick brown fox")
		request := SearchRequest{Text: "gg", Limit: 4}
		stretch, err := r.reader.Search(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		holdReader(t, r.store, 500*time.Millisecond+time.Nanosecond)
		result, err := r.reader.SearchBack(t.Context(), request)
		if err != nil || len(result.Hits) != 0 || result.Next == 0 || result.Next != stretch.Next {
			t.Fatalf("out of time with %v and more from %d, want only more from %d: %v", ids(result.Hits), result.Next, stretch.Next, err)
		}
		request.Before = result.Next
		result, err = r.reader.SearchBack(t.Context(), request)
		if err != nil || !slices.Equal(ids(result.Hits), []domain.MessageID{first.ID}) || result.Next != 0 {
			t.Fatalf("went on to %v and more from %d, want %d: %v", ids(result.Hits), result.Next, first.ID, err)
		}
	})
}

func holdReader(t *testing.T, store *Store, hold time.Duration) {
	t.Helper()
	store.reader.SetMaxOpenConns(1)
	busy, err := store.reader.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(hold, func() {
		if err := busy.Close(); err != nil {
			t.Error(err)
		}
	})
}

func TestSearchInAnUnknownRoomEndsAtOnce(t *testing.T) {
	r := openRooms(t)
	fillSearchHistory(t, r.store, r.lounge, "ivy", "foxes")
	for _, text := range []string{"fox in:#lou", "ox in:#lou in:#hel"} {
		result, err := r.reader.Search(t.Context(), SearchRequest{Text: text, Limit: 4})
		if err != nil || len(result.Hits) != 0 || result.Next != 0 || result.Empty {
			t.Fatalf("%q gave %+v, want no matches and nothing older: %v", text, result, err)
		}
	}
}

func TestShortSearchFindsSparseMatchesWithoutPagingPastUnrelatedRooms(t *testing.T) {
	r := openRooms(t)
	first := r.say(t, line(r.lounge, 0, "ivy", "xy"))[0]
	if err := r.store.Bookmark(t.Context(), first.ID, true); err != nil {
		t.Fatal(err)
	}
	fillSearchHistory(t, r.store, r.help, "bot", "irrelevant")
	for _, request := range []SearchRequest{{Scope: r.lounge, Text: "xy"}, {Text: "xy from:ivy"}, {Text: "xy is:bookmark"}, {Text: "xy in:#lounge"}} {
		t.Run(fmt.Sprintf("%d-%s", request.Scope, request.Text), func(t *testing.T) {
			result, err := r.reader.Search(t.Context(), request)
			if err != nil || result.Next != 0 || len(result.Hits) != 1 || result.Hits[0].ID != first.ID {
				t.Fatalf("first page missed a sparse match: %+v %v", result, err)
			}
		})
	}
}

func TestSearchPagesPastManyIndexedLookalikes(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	first := r.say(t, line(r.lounge, 0, "ivy", "old word fox"))[0]
	fillSearchHistory(t, r.store, r.lounge, "ivy", "foxes")

	for _, text := range []string{`"fox"`, "fox -foxes"} {
		req := SearchRequest{Text: text, Limit: 10}
		var ids []domain.MessageID
		for i := range 16 {
			page, err := r.reader.Search(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 && (page.Next == 0 || len(page.Hits) != 0) {
				t.Fatalf("unbounded lookalikes returned %+v", page)
			}
			for _, hit := range page.Hits {
				ids = append(ids, hit.ID)
			}
			if page.Next == 0 {
				break
			}
			if req.Before != 0 && page.Next >= req.Before {
				t.Fatal("cursor did not move")
			}
			req.Before = page.Next
		}
		if !slices.Equal(ids, []domain.MessageID{first.ID}) {
			t.Fatalf("lost match behind lookalikes %v", ids)
		}
	}
}

func fillSearchHistory(t *testing.T, store *Store, room domain.BufferID, nick, text string) {
	t.Helper()
	ctx := t.Context()
	head, err := store.Reader().Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<40000)
 INSERT INTO message_log(buffer_id,ts,kind,nick,nick_folded,text,flags)
 SELECT ?1,i,'message',?2,?2,?3,8 FROM n`, room, nick, text); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `INSERT INTO messages_fts(rowid,text) SELECT id,text FROM message_log WHERE id>?`, head); err != nil {
		t.Fatal(err)
	}
}

func TestSearchSeeksIntoAnOlderDateRange(t *testing.T) {
	r := openRooms(t)
	fillSearchHistory(t, r.store, r.lounge, "ivy", "joined the chat")
	query := Query{Terms: []string{"chat"}, Before: 4000}
	request := search{query: query, limit: 40}
	plan, err := r.reader.choosePlan(t.Context(), r.reader.db, request, newestPossibleID)
	if err != nil {
		t.Fatal(err)
	}
	statement, args := request.statement(plan, newestPossibleID)
	checkIndex(t, r.reader, "messages_time", statement, args...)
	hits, err := queryMessages(t.Context(), r.reader.db, statement, args...)
	if err != nil || len(hits) != 41 || hits[0].ID != 4000 || hits[40].ID != 3960 {
		t.Fatalf("older matches %v %v", ids(hits), err)
	}
}

func TestRoomLinkSearchCanYieldBeforeFetchingEveryMessage(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	link := r.say(t, line(r.lounge, 0, "ivy", "https://example.invalid/first"))[0]
	var drafts []Draft
	for n := range 1100 {
		drafts = append(drafts, line(r.lounge, n+1, "ivy", "plain message"), line(r.help, n+1, "bee", "https://example.invalid/other"))
	}
	r.say(t, drafts...)
	for _, req := range []SearchRequest{{Text: "has:link", Scope: r.lounge}, {Text: "in:#lounge has:link"}} {
		first, err := r.reader.Search(ctx, req)
		if err != nil || len(first.Hits) != 0 || first.Next == 0 {
			t.Fatalf("expected progress on a quiet room, got %v, next %d (%v)", ids(first.Hits), first.Next, err)
		}
		for round := range 16 {
			req.Before = first.Next
			first, err = r.reader.Search(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if first.Next == 0 {
				if !slices.Equal(ids(first.Hits), []domain.MessageID{link.ID}) {
					t.Fatalf("lost original link: %v", ids(first.Hits))
				}
				break
			}
			if first.Next >= req.Before || len(first.Hits) > 0 || round == 15 {
				t.Fatalf("no progress at %d: %v", first.Next, ids(first.Hits))
			}
		}
	}
}
