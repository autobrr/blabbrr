package history

import (
	"errors"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestHistoryRetentionStartsAtForeverAndOverridesIndependently(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	networks, err := r.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	network := networks[0].ID
	settings := func() Storage {
		t.Helper()
		got, err := r.reader.Storage(ctx, func(address, channel string) string {
			if address == networks[0].Config.Address && channel == "#lounge" {
				return "fixture"
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	room := func(id domain.BufferID) RoomRetention {
		t.Helper()
		for _, room := range settings().Rooms {
			if room.ID == id {
				return room
			}
		}
		t.Fatalf("no room %d", id)
		return RoomRetention{}
	}
	start := settings()
	if start.Revision != 0 || !start.Default.Forever() || start.DatabaseBytes == 0 || start.ReusableBytes > start.DatabaseBytes {
		t.Fatalf("default storage %+v", start)
	}
	initial := room(r.lounge)
	if initial.Type != "auto" || initial.DetectedBy != "fixture" || initial.Source != "default" || initial.Rule != nil || !initial.Effective.Forever() {
		t.Fatalf("initial policy %+v", initial)
	}
	if err := r.store.SetChannelType(ctx, r.lounge, "chat"); err != nil {
		t.Fatal(err)
	}
	if got := room(r.lounge); got.Type != "chat" || got.DetectedBy != "fixture" || got.Rule != nil || !got.Effective.Forever() {
		t.Fatalf("manual chat override %+v", got)
	}
	save := func(change RetentionChange) {
		t.Helper()
		preview, err := r.reader.PreviewRetention(ctx, change, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := r.store.SetRetention(ctx, change, preview.Revision, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := r.store.SetRetention(ctx, change, preview.Revision, time.Now()); !errors.Is(err, ErrStaleRetention) {
			t.Fatalf("stale confirmation got %v", err)
		}
	}
	save(RetentionChange{Rule: &Retention{Days: 365}})
	save(RetentionChange{Network: network, Rule: &Retention{Count: 200}})
	save(RetentionChange{Buffer: r.lounge, Rule: &Retention{}})
	if got := room(r.lounge); got.Source != "buffer" || !got.Effective.Forever() || got.Type != "chat" {
		t.Fatalf("forever exception %+v", got)
	}
	if got := room(r.help); got.Source != "network" || got.Effective.Count != 200 {
		t.Fatalf("network rule %+v", got)
	}
	preview, err := r.reader.PreviewRetention(ctx, RetentionChange{Network: network, Rule: &Retention{Count: 10}}, time.Now())
	if err != nil || len(preview.Rooms) != 1 || preview.Rooms[0].Buffer != r.help {
		t.Fatalf("included a protected conversation %+v (%v)", preview, err)
	}
	if err := r.store.SetChannelType(ctx, r.lounge, "announce"); err != nil {
		t.Fatal(err)
	}
	if got := room(r.lounge); got.Type != "announce" || !got.Effective.Forever() {
		t.Fatalf("classification shortened retention %+v", got)
	}
	save(RetentionChange{Buffer: r.lounge})
	save(RetentionChange{Network: network})
	if got := room(r.lounge); got.Source != "default" || got.Effective.Days != 365 {
		t.Fatalf("return to inheritance %+v", got)
	}
	for _, invalid := range []RetentionChange{{}, {Buffer: r.lounge, Network: network}, {Rule: &Retention{Count: -1}}, {Rule: &Retention{Days: 36501}}, {Rule: &Retention{IncludeEarlier: true}}} {
		if _, err := r.reader.PreviewRetention(ctx, invalid, time.Now()); !errors.Is(err, ErrRetention) {
			t.Fatalf("accepted invalid rule %+v: %v", invalid, err)
		}
	}
}

func TestRetentionPreviewUsesLocalReceiptTimeAndProtectsExceptions(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for i := range 10 {
		drafts = append(drafts, line(r.lounge, i, "ivy", "line"))
	}
	drafts[1].Self = true
	drafts[2].Highlight = true
	drafts[3].ClientTag = "retry"
	drafts[7].Time = 1
	messages := r.say(t, drafts...)
	if err := r.store.Bookmark(ctx, messages[4].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=NULL WHERE id=?", messages[5].ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	preview := func(rule Retention, at time.Time) RoomImpact {
		t.Helper()
		got, err := r.reader.PreviewRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &rule}, at)
		if err != nil || len(got.Rooms) != 1 {
			t.Fatalf("preview %+v (%v)", got, err)
		}
		return got.Rooms[0]
	}
	if got := preview(Retention{Days: 1}, now); got.Expiring != 0 || got.Oldest != 1 {
		t.Fatalf("expired a backdated message %+v", got)
	}
	if got := preview(Retention{Count: 3}, now); got.Expiring != 2 || got.Protected != 5 || got.PayloadBytes != 8 {
		t.Fatalf("count preview %+v", got)
	}
	if got := preview(Retention{Count: 3, IncludeEarlier: true}, now); got.Expiring != 3 || got.Protected != 4 {
		t.Fatalf("import choice %+v", got)
	}
	if got := preview(Retention{Count: 3, Days: 1}, now.Add(25*time.Hour)); got.Expiring != 5 || got.Protected != 5 {
		t.Fatalf("earlier limit %+v", got)
	}
	if got, complete, err := r.reader.Since(ctx, 0, 20); err != nil || !complete || len(got) != 10 {
		t.Fatalf("preview changed history %+v (%v)", got, err)
	}
}

func TestPruningRechecksBookmarksAndRulesAndKeepsSearchAndReplayConsistent(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for i := range 40 {
		drafts = append(drafts, line(r.lounge, i, "ivy", "needle release"))
	}
	messages := r.say(t, drafts...)
	now := time.Now()
	change := RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 3}}
	if err := r.store.SetRetention(ctx, change, 0, now); err != nil {
		t.Fatal(err)
	}
	start := func() Expiry {
		t.Helper()
		jobs, err := r.reader.Due(ctx, now)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("jobs %+v (%v)", jobs, err)
		}
		return jobs[0]
	}
	next := func(job *Expiry) ExpiryBatch {
		t.Helper()
		batch, ok, err := job.Next(ctx)
		if err != nil || !ok {
			t.Fatalf("next expiry found=%t (%v)", ok, err)
		}
		return batch
	}
	stale := start()
	batch := next(&stale)
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{}}, 1, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.store.PruneStep(ctx, batch, now); !errors.Is(err, ErrStaleRetention) {
		t.Fatalf("stale policy applied: %v", err)
	}
	if jobs, err := r.reader.Due(ctx, now); err != nil || len(jobs) != 0 {
		t.Fatalf("forever scheduled work %+v (%v)", jobs, err)
	}
	if err := r.store.SetRetention(ctx, change, 2, now); err != nil {
		t.Fatal(err)
	}
	job := start()
	batch = next(&job)
	if err := r.store.Bookmark(ctx, messages[0].ID, true); err != nil {
		t.Fatal(err)
	}
	buffer, count, err := r.store.PruneStep(ctx, batch, now)
	if err != nil || count != expiryBatchSize-1 || buffer.HistoryVersion != 1 || buffer.Unread != 40-count {
		t.Fatalf("first expiry %+v count=%d (%v)", buffer, count, err)
	}
	job = start()
	for {
		batch, ok, err := job.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		_, removed, err := r.store.PruneStep(ctx, batch, now)
		if err != nil || removed > expiryBatchSize {
			t.Fatalf("pruned %d (%v)", removed, err)
		}
		count += removed
	}
	if count != 36 {
		t.Fatalf("expired %d, want 36", count)
	}
	found, err := r.reader.Search(ctx, SearchRequest{Text: "needle", Limit: 50})
	if err != nil || len(found.Hits) != 4 || found.Hits[3].ID != messages[0].ID {
		t.Fatalf("results %+v (%v)", found, err)
	}
	var indexCount int
	if err := r.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'nee'`).Scan(&indexCount); err != nil || indexCount != 4 {
		t.Fatalf("FTS contains %d documents (%v)", indexCount, err)
	}
	if _, complete, err := r.reader.Since(ctx, 1, 100); err != nil || complete {
		t.Fatalf("replayed across an expiry gap (%v)", err)
	}
	if got, complete, err := r.reader.Since(ctx, 37, 100); err != nil || !complete || len(got) != 3 {
		t.Fatalf("intact replay %+v (%v)", got, err)
	}
	if got, err := r.reader.Storage(ctx, nil); err != nil || got.Expired != 36 {
		t.Fatalf("reported totals %+v (%v)", got, err)
	}
}

func TestQueuedExpiryStopsAfterTheClockMovesBack(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for i := range expiryBatchSize + 1 {
		drafts = append(drafts, line(r.lounge, i, "ivy", "needle"))
	}
	r.say(t, drafts...)
	now := time.Now()
	later := now.Add(25 * time.Hour)
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Days: 1}}, 0, later); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, later)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expiry jobs %+v (%v)", jobs, err)
	}
	batch, ok, err := jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("no batch (%v)", err)
	}
	if _, removed, err := r.store.PruneStep(ctx, batch, later); err != nil || removed != expiryBatchSize {
		t.Fatalf("healthy batch removed %d messages (%v)", removed, err)
	}
	batch, ok, err = jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("no second batch (%v)", err)
	}
	if _, err := r.reader.Due(ctx, now); !errors.Is(err, ErrClockGap) {
		t.Fatalf("expected a clock gap (%v)", err)
	}
	if _, removed, err := r.store.PruneStep(ctx, batch, now); !errors.Is(err, ErrClockGap) || removed != 0 {
		t.Fatalf("queued batch removed %d messages after clock reversal (%v)", removed, err)
	}
	if result, err := r.reader.Search(ctx, SearchRequest{Text: "needle", Limit: 10}); err != nil || len(result.Hits) != 1 {
		t.Fatalf("lost the remaining message from search: %+v (%v)", result, err)
	}
}

func TestAgeExpiryKeepsTheAppendCursorAfterTheLastMessageDisappears(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	before := r.say(t, line(r.lounge, 1, "ivy", "original"))[0]
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Days: 1}}, 0, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.Due(ctx, now.Add(30*24*time.Hour)); !errors.Is(err, ErrClockGap) {
		t.Fatalf("large jump accepted %v", err)
	}
	if _, err := r.reader.Due(ctx, now.Add(-time.Hour)); !errors.Is(err, ErrClockGap) {
		t.Fatalf("backwards clock accepted %v", err)
	}
	jobs, err := r.reader.Due(ctx, now.Add(25*time.Hour))
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expiry jobs %+v (%v)", jobs, err)
	}
	batch, ok, err := jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("age selection %t (%v)", ok, err)
	}
	room, removed, err := r.store.PruneStep(ctx, batch, now.Add(25*time.Hour))
	if err != nil || room.Newest != 0 || removed != 1 {
		t.Fatalf("expiry %+v %d (%v)", room, removed, err)
	}
	if head, err := r.reader.Head(ctx); err != nil || head != before.ID {
		t.Fatalf("head moved to %d (%v)", head, err)
	}
	after := r.say(t, line(r.lounge, 2, "ivy", "new"))[0]
	if after.ID <= before.ID {
		t.Fatalf("reused an expired id %d", before.ID)
	}
}

func TestExpiredHistoryRollsBackItsSearchDeletionOnFailure(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, line(r.help, 1, "ivy", "rollback needle"), line(r.help, 2, "ivy", "last"))
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.help, Rule: &Retention{Count: 1}}, 0, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expiry jobs %+v (%v)", jobs, err)
	}
	batch, ok, err := jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("selection %t (%v)", ok, err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER reject_expiry BEFORE DELETE ON message_log BEGIN SELECT RAISE(ABORT, 'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.store.PruneStep(ctx, batch, now); err == nil {
		t.Fatal("expected rollback")
	}
	found, err := r.reader.Search(ctx, SearchRequest{Text: "needle", Limit: 10})
	if err != nil || len(found.Hits) != 1 {
		t.Fatalf("lost search result %+v (%v)", found, err)
	}
	if room, err := r.reader.Buffer(ctx, r.help); err != nil || room.HistoryVersion != 0 || room.Unread != 2 {
		t.Fatalf("expiry partially committed %+v (%v)", room, err)
	}
}

func TestExpiredReplyTargetsStayUnavailableAndAnchorsNeverJumpToAnotherMessage(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	kept := line(r.lounge, 0, "ivy", "preserved before the target")
	kept.Self = true
	original := r.say(t, kept, line(r.lounge, 1, "ivy", "old target"))[1]
	answer := line(r.lounge, 2, "iris", "my reply")
	answer.Reply = ReplyTarget{ID: original.ID}
	id := r.say(t, answer)[0].ID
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
		t.Fatalf("no batch (%v)", err)
	}
	if _, n, err := r.store.PruneStep(ctx, batch, now); err != nil || n != 1 {
		t.Fatalf("pruned %d (%v)", n, err)
	}
	if page, err := r.reader.Page(ctx, r.lounge, Around(original.ID), 30); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired link opened %+v (%v)", page, err)
	}
	message, err := r.reader.Message(ctx, id)
	if err != nil || message.Reply == nil || !message.Reply.Unavailable || message.Reply.To != original.ID || message.Reply.Snippet != "" {
		t.Fatalf("missing original %+v (%v)", message, err)
	}
}

func TestClockGapsNeedTheirOwnPreviewAndCannotResumeWithUnrelatedEdits(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, line(r.lounge, 0, "ivy", "old line"))
	earlier := time.Now().Add(-4 * 24 * time.Hour)
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Days: 1}}, 0, earlier); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Rule: &Retention{}}, 1, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.Due(ctx, now); !errors.Is(err, ErrClockGap) {
		t.Fatalf("unrelated change restarted expiry (%v)", err)
	}
	current, err := r.reader.Storage(ctx, nil)
	if err != nil || !current.Paused || current.FileBytes == 0 || current.WALBytes == 0 {
		t.Fatalf("storage %+v (%v)", current, err)
	}
	resume := RetentionChange{Resume: true}
	preview, err := r.reader.PreviewRetention(ctx, resume, now)
	if err != nil || len(preview.Rooms) != 1 || preview.Rooms[0].Buffer != r.lounge {
		t.Fatalf("resume %+v (%v)", preview, err)
	}
	if err := r.store.SetRetention(ctx, resume, preview.Revision, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.Due(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.PreviewRetention(ctx, resume, now); !errors.Is(err, ErrStaleRetention) {
		t.Fatalf("already running (%v)", err)
	}
}

func TestReceiptWindowsRespectPreciseAgesEvenAfterAClockReversal(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	now := time.Now().Truncate(5 * time.Minute).Add(34 * time.Second)
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Days: 1}}, 0, now); err != nil {
		t.Fatal(err)
	}
	items := r.say(t, line(r.lounge, 0, "ivy", "one"), line(r.lounge, 1, "ivy", "two"))
	var n int
	if err := r.store.writer.QueryRowContext(ctx, "SELECT count(*) FROM receipt_windows").Scan(&n); err != nil || n != 1 {
		t.Fatalf("one append recorded %d receipt windows (%v)", n, err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE receipt_windows SET started=?1", now.Unix()/300*300); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?1+(id-?2)*10", now.Unix(), items[0].ID); err != nil {
		t.Fatal(err)
	}
	first := now.Add(24 * time.Hour)
	for _, tc := range []struct {
		at       time.Time
		expected int
	}{{first.Add(-time.Hour), 0}, {first.Add(-time.Second), 0}, {first, 1}, {first.Add(10 * time.Second), 2}} {
		jobs, err := r.reader.Due(ctx, tc.at)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("jobs %+v (%v)", jobs, err)
		}
		batch, _, err := jobs[0].Next(ctx)
		if err != nil || len(batch.ids) != tc.expected {
			t.Fatalf("at %v got %+v (%v), want %d", tc.at, batch.ids, err, tc.expected)
		}
	}
	if _, err := r.store.writer.ExecContext(ctx, "INSERT INTO receipt_windows (first_id,started) VALUES(3,?1),(8,?2),(10,?3)", now.Unix()+3600, now.Unix()-3600, now.Unix()+7200); err != nil {
		t.Fatal(err)
	}
	if until, err := ageBoundary(ctx, r.store.writer, now.Unix(), 13); err != nil || until != 9 {
		t.Fatalf("reversed clock hid messages, got %d (%v)", until, err)
	}
}

func TestRetentionPreviewCountsAcrossBoundedPages(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if _, err := r.store.writer.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<?1)
	INSERT INTO message_log(buffer_id,ts,kind,nick,nick_folded,text,flags,received)
	SELECT ?2,?1+100-i,'message','nick','nick','sent',?3,1 FROM seq`, 2*previewBatchSize, r.lounge, flagConversational); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Bookmark(ctx, previewBatchSize+3, true); err != nil {
		t.Fatal(err)
	}
	got, err := r.reader.PreviewRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 1}}, time.Now())
	if err != nil || len(got.Rooms) != 1 {
		t.Fatalf("preview %+v (%v)", got, err)
	}
	room := got.Rooms[0]
	if room.Expiring != 2*previewBatchSize-2 || room.Protected != 1 || room.PayloadBytes != 4*room.Expiring || room.Oldest != 100 {
		t.Fatalf("boundary lost rows: %+v", room)
	}
}
