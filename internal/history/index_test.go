package history

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestAnUnavailableTextIndexLeavesTheWholeBurstUncommitted(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	join := line(opened.lounge, 1, "ivy", "arrived")
	join.Kind = domain.KindJoin
	if _, err := opened.store.writer.ExecContext(ctx, "DROP TABLE messages_fts"); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.store.Append(ctx, join, line(opened.lounge, 2, "ivy", "hello")); !errors.Is(err, ErrAppendRolledBack) {
		t.Fatalf("want a confirmed rollback after indexing fails, got %v", err)
	}
	if head, err := opened.reader.Head(ctx); err != nil || head != 0 {
		t.Fatalf("partial burst in history at %d, err %v", head, err)
	}
	if _, err := opened.store.Append(ctx, join); err != nil {
		t.Fatalf("a join needs no text index: %v", err)
	}
}

func TestSearchUsesSelectiveIndexes(t *testing.T) {
	opened := openRooms(t)
	reader := opened.reader
	reader.window = 4
	var drafts []Draft
	for minute := range 40 {
		drafts = append(drafts, line(opened.lounge, minute, "puff", "common chat"))
	}
	opened.say(t, drafts...)
	for _, check := range []struct {
		text  string
		index string
	}{
		{"is:mention", "messages_mentions"},
		{"has:link", "messages_links"},
		{"from:missing", "messages_nick"},
		{"common is:mention", "messages_mentions"},
		{"common is:bookmark", "messages_bookmarked"},
		{"common from:missing", "messages_nick"},
		{"common in:#help", "messages_buffer"},
		{"common has:link", "messages_links"},
		{"after:2030-01-01", "messages_time"},
		{"before:2025-01-01", "messages_time"},
		{"zebra in:#lounge", "VIRTUAL TABLE INDEX"},
	} {
		t.Run(check.text, func(t *testing.T) {
			wanted := search{query: ParseQuery(check.text, time.Now()), limit: 10}
			plan, err := reader.choosePlan(t.Context(), reader.db, wanted, newestPossibleID)
			if err != nil {
				t.Fatal(err)
			}
			sql, args := wanted.statement(plan, newestPossibleID)
			checkIndex(t, reader, check.index, sql, args...)
		})
	}
	t.Run("a person in one room", func(t *testing.T) {
		wanted := search{query: ParseQuery("from:missing", time.Now()), scope: opened.lounge, limit: 10}
		sql, args := wanted.statement(planScan, newestPossibleID)
		checkIndex(t, reader, "messages_buffer_nick (buffer_id=? AND nick_folded=? AND id<?)", sql, args...)
	})
}

func checkIndex(t *testing.T, reader *Reader, index string, sql string, args ...any) {
	t.Helper()
	if steps := queryPlan(t, reader, sql, args...); !strings.Contains(strings.Join(steps, "\n"), index) {
		t.Errorf("wanted %s, SQLite used %v", index, steps)
	}
}

func queryPlan(t *testing.T, reader *Reader, sql string, args ...any) []string {
	t.Helper()
	rows, err := reader.db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return steps
}

func TestHistoryIndexesWithBoundValues(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for minute, tag := range []string{"a", "ab", "a#2", "a#10", "a#other", "a2", "a#"} {
		draft := line(opened.lounge, minute, "reader", "chat")
		draft.ClientTag = tag
		drafts = append(drafts, draft)
	}
	stored := opened.say(t, drafts...)
	messages, err := opened.reader.ByClientTag(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 || messages[0].ID != stored[0].ID || messages[1].ID != stored[2].ID || messages[2].ID != stored[3].ID {
		t.Fatalf("wrong lines for split send: %v", ids(messages))
	}
	for _, lookup := range []string{"messages_client_tag (client_tag=?", "messages_client_tag (client_tag>?"} {
		checkIndex(t, opened.reader, lookup, byClientTag, "a", "a#[0-9]*")
	}
	checkIndex(t, opened.reader, "messages_mentions", mentionsBefore, flagHighlight, newestPossibleID, 40)
	for _, index := range []string{"messages_buffer_mentions", "messages_unread"} {
		checkIndex(t, opened.reader, index, bufferSelect+" WHERE b.id = ?", opened.lounge)
	}
	for _, step := range queryPlan(t, opened.reader, bufferSelect) {
		if strings.Contains(step, "messages_buffer_time") || strings.Contains(step, "SCAN message_log") {
			t.Errorf("listing conversations reads their history with %s", step)
		}
	}
}

func TestUnreadCountsKeepTheirIndexBesideARoomWithoutChat(t *testing.T) {
	opened := openRooms(t)
	join := line(opened.help, 0, "ivy", "")
	join.Kind = domain.KindJoin
	drafts := []Draft{join}
	for minute := range 40 {
		drafts = append(drafts, line(opened.lounge, minute, "feed", "news"))
	}
	opened.say(t, drafts...)
	if _, err := opened.store.writer.ExecContext(t.Context(), "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	// A new connection reads the new statistics.
	opened.store.reader.SetMaxIdleConns(0)
	checkIndex(t, opened.reader, "messages_unread", bufferSelect)
}

func TestTimeSearchPagesByIDAcrossOutOfOrderTimestamps(t *testing.T) {
	opened := openRooms(t)
	stored := opened.say(t,
		line(opened.help, 3000, "a", "later"),
		line(opened.lounge, 1, "b", "earlier"),
		line(opened.help, 2000, "a", "middle"),
		line(opened.help, 0, "a", "first"))
	for _, check := range []struct {
		text string
		want []domain.MessageID
	}{
		{"after:2026-01-11", []domain.MessageID{stored[2].ID, stored[0].ID}},
		{"before:2026-01-10", []domain.MessageID{stored[3].ID, stored[1].ID}},
		{"before:2026-01-12 after:2026-01-11 from:a", []domain.MessageID{stored[2].ID, stored[0].ID}},
	} {
		var before domain.MessageID
		for _, id := range check.want {
			result, err := opened.reader.Search(t.Context(), SearchRequest{Text: check.text, Before: before, Limit: 1})
			if err != nil || len(result.Hits) != 1 || result.Hits[0].ID != id {
				t.Fatalf("search %q before %d got %v (%v), want %d", check.text, before, ids(result.Hits), err, id)
			}
			before = result.Next
		}
		if before != 0 {
			t.Errorf("search %q promised more results", check.text)
		}
	}
}
