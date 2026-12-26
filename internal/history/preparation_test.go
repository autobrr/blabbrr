package history

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestBackgroundCompressionPassesRecentMessagesWithoutAdvancingPastThem(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	r.say(t, archiveFixture(t, r.help, 0, 254+256+DefaultRecentMessages)...)
	cutoff := now.AddDate(0, 0, -DefaultCompressionDays).Unix()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=CASE WHEN id<=254 THEN ?1 ELSE ?1-1 END", cutoff); err != nil {
		t.Fatal(err)
	}
	for {
		ready, err := r.store.prepareCompression(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			break
		}
	}
	options := CompactOptions{Days: DefaultCompressionDays, Recent: DefaultRecentMessages, All: true}
	jobs, err := r.reader.CompressionJobs(ctx, options, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs %+v %v", jobs, err)
	}
	first, err := r.store.Seal(ctx, jobs[0])
	if err != nil || first.Next != 254 || first.Records != 0 {
		t.Fatalf("stalled behind a recent line: %+v %v", first, err)
	}
	jobs[0].after = &first.Next
	fresh, err := r.reader.CompressionJobs(ctx, options, now)
	if err != nil {
		t.Fatal(err)
	}
	jobs = resumeCompressionJobs(jobs, fresh)
	result, err := r.store.Seal(ctx, jobs[0])
	if err != nil || result.Records != 256 || result.Next != 510 {
		t.Fatalf("older messages remain behind recent ones: %+v %v", result, err)
	}
	jobs, err = r.reader.CompressionJobs(ctx, options, now.Add(time.Second))
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	result, err = r.store.Seal(ctx, jobs[0])
	if err != nil || result.Records != 254 || result.Next != 254 {
		t.Fatalf("skipped the exact cutoff forever: %+v %v", result, err)
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundCompressionReusesEmptyBlocksAfterExpiry(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	r.say(t, archiveFixture(t, r.help, 0, 3072)...)
	now := time.Now()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", now.AddDate(0, 0, -12).Unix()); err != nil {
		t.Fatal(err)
	}
	for {
		ready, err := r.store.prepareCompression(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			break
		}
	}
	compress := func() {
		t.Helper()
		jobs, err := r.reader.CompressionJobs(ctx, CompactOptions{Days: DefaultCompressionDays, Recent: DefaultRecentMessages, All: true}, now)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("jobs %+v %v", jobs, err)
		}
		result, err := r.store.Seal(ctx, jobs[0])
		if err != nil || result.Records != 256 {
			t.Fatalf("sealed %+v %v", result, err)
		}
	}
	compress()
	compress()
	if _, err := r.store.writer.ExecContext(ctx, "DELETE FROM history_blocks WHERE id=1"); err == nil {
		t.Fatal("deleted referenced block")
	}
	state, err := r.reader.Storage(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.help, Rule: &Retention{Count: 2816, IncludeEarlier: true}}, state.Revision, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("cannot expire: %v", err)
	}
	total := 0
	for {
		batch, ok, err := jobs[0].Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		_, n, err := r.store.PruneStep(ctx, batch, now)
		if err != nil {
			t.Fatal(err)
		}
		total += n
	}
	if total != 256 {
		t.Fatalf("expired %d", total)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET block_id=1,text=NULL,style=NULL,original_bytes=10 WHERE id=513"); err == nil {
		t.Fatal("attached a message to an empty block")
	}
	compress()
	var keys, active int
	if err := r.store.reader.QueryRowContext(ctx, "SELECT count(*),sum(free=0) FROM history_block_keys").Scan(&keys, &active); err != nil || keys != 2 || active != 2 {
		t.Fatalf("keys=%d active=%d %v", keys, active, err)
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_block_keys SET free=1 WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if err := verifyIndexes(ctx, r.store.writer); err == nil {
		t.Error("verified an active key marked for reuse")
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_block_keys SET free=0 WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_blocks SET first_id=first_id+1 WHERE id=2"); err == nil {
		t.Error("updated a block past its first reference")
	}
	networks, err := r.store.Networks(ctx)
	if err != nil || len(networks) != 1 {
		t.Fatal(err)
	}
	if err := r.store.DeleteNetwork(ctx, networks[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	if err := r.store.reader.QueryRowContext(ctx, "SELECT count(*) FROM history_block_keys WHERE free=0").Scan(&active); err != nil || active != 0 {
		t.Fatalf("retained %d active keys after removing the network: %v", active, err)
	}
}

func TestSearchKeepsConversationPagesDuringCatchUp(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	left, right := archiveFixture(t, r.help, 0, 3200), archiveFixture(t, r.lounge, 0, 3200)
	var input []Draft
	for i := range left {
		input = append(input, left[i], right[i])
	}
	r.say(t, input...)
	queries := []SearchRequest{
		{Text: "1080p", Scope: r.help, Before: 577, Limit: 40},
		{Text: "1080p in:#lounge", Before: 1147, Limit: 40},
		{Text: "1080p in:#lounge in:#help", Before: 618, Limit: 40},
		{Text: "水", Limit: 32},
		{Text: "ß", Scope: r.help, Limit: 19},
	}
	want := make([][]domain.MessageID, len(queries))
	for n, query := range queries {
		want[n] = ids(archiveHits(t, r, query))
		if len(want[n]) <= query.Limit {
			t.Fatalf("expected several pages for %q", query.Text)
		}
	}
	for {
		ready, err := r.store.prepareCompression(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			break
		}
	}
	sealForTest(t, r, r.help, 512)
	sealForTest(t, r, r.lounge, 1024)
	for n, query := range queries {
		got := ids(archiveHits(t, r, query))
		if !slices.Equal(got, want[n]) {
			t.Fatalf("wrong page order for %q, got %d matches, want %d", query.Text, len(got), len(want[n]))
		}
	}
}

func TestSearchKeepsMessagesWhenOlderServerFinishesIndexing(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	r.say(t, archiveFixture(t, r.help, 0, 3072)...)
	short := SearchRequest{Scope: r.help, Text: "水", Limit: 40}
	want := ids(archiveHits(t, r, short))
	if ready, err := r.store.prepareCompression(ctx); err != nil || ready {
		t.Fatalf("first batch ready=%v: %v", ready, err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS messages_archived ON message_log(block_id) WHERE block_id IS NOT NULL;
 CREATE INDEX messages_hot ON message_log(id) WHERE block_id IS NULL;
 CREATE INDEX messages_hot_rooms ON message_log(buffer_id) WHERE block_id IS NULL`); err != nil {
		t.Fatal(err)
	}
	sealForTest(t, r, r.help, 256)
	if got := ids(archiveHits(t, r, short)); len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("got %d matches after upgrade, want %d", len(got), len(want))
	}
}

func TestUpgradeKeepsHistoryAvailableDuringIndexPreparation(t *testing.T) {
	for _, size := range []int{249999, 250000, 250001} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "upgrade.db")
			store, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := store.Close(ctx); err != nil {
					t.Error(err)
				}
			}()
			network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "old", Address: "127.0.0.1:1", Nick: "Reader"})
			if err != nil {
				t.Fatal(err)
			}
			forgetReservedIDs(t, store.writer)
			b, _, err := store.EnsureBuffer(ctx, network.ID, "#room", domain.BufferChannel, false)
			if err != nil {
				t.Fatal(err)
			}
			r := rooms{store: store, reader: store.Reader(), help: b.ID}
			r.say(t, archiveFixture(t, b.ID, 0, 256)...)
			if _, err := store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, 0, -12).Unix()); err != nil {
				t.Fatal(err)
			}
			if _, err := store.writer.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?1)
     INSERT INTO message_log(buffer_id,ts,kind,nick,nick_folded,text,flags)
     SELECT ?2,i,'part','p','p','',0 FROM n`, size-256, b.ID); err != nil {
				t.Fatal(err)
			}
			if ready, err := store.prepareCompression(ctx); err != nil || ready {
				t.Fatalf("first batch ready=%v: %v", ready, err)
			}
			first, err := compressionStatus(ctx, store.reader)
			if err != nil || !first.incremental || first.through != preparationBatch || int(first.target) != size {
				t.Fatalf("first checkpoint %+v, %v", first, err)
			}
			expectProgress := func(indexes string, blocks int64) {
				t.Helper()
				state, count, err := CompressionProgress(ctx, path)
				if err != nil || count != blocks || state != indexes {
					t.Fatalf("compression progress while running %q, %d: %v", state, count, err)
				}
			}
			expectProgress("preparing through ID 2048 of "+strconv.Itoa(size), 0)
			check := func(want []domain.MessageID) {
				t.Helper()
				for _, scope := range []domain.BufferID{0, b.ID} {
					for _, q := range []string{"rarecomet", "水"} {
						found := ids(archiveHits(t, r, SearchRequest{Scope: scope, Text: q, Limit: 3}))
						if !slices.Equal(found, want) {
							t.Fatalf("%q got %v, want %v", q, found, want)
						}
					}
				}
			}
			wanted := []domain.MessageID{247, 206, 165, 124, 83, 42, 1}
			check(wanted)
			canceled, stop := context.WithCancel(ctx)
			stop()
			if _, err := store.prepareCompression(canceled); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled: %v", err)
			}
			store.waitingPages.Store(maxPendingPages + 1)
			if ready, err := store.prepareCompression(ctx); err != nil || ready {
				t.Fatalf("WAL pause %v: %v", ready, err)
			}
			store.waitingPages.Store(0)
			live := r.say(t, line(b.ID, 0, "new", "RareComet 水"))
			wanted = append([]domain.MessageID{live[0].ID}, wanted...)
			check(wanted)
			if err := store.Close(ctx); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			store = reopened
			r.store = store
			r.reader = store.Reader()
			if got, err := compressionStatus(ctx, store.reader); err != nil || got != first {
				t.Fatalf("progress after restart %+v, want %+v: %v", got, first, err)
			}
			if _, err := store.writer.ExecContext(ctx, "DELETE FROM message_log WHERE id IN (320,2300)"); err != nil {
				t.Fatal(err)
			}
			for step := 1; ; step++ {
				ready, err := store.prepareCompression(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if ready {
					break
				}
				if step > size/preparationBatch {
					t.Fatal("preparation stalled")
				}
			}
			check(wanted)
			options := CompactOptions{Days: DefaultCompressionDays, Recent: DefaultRecentMessages, All: true}
			jobs, err := r.reader.CompressionJobs(ctx, options, time.Now())
			if err != nil || len(jobs) != 1 {
				t.Fatalf("groups %v: %v", jobs, err)
			}
			if got, err := store.Seal(ctx, jobs[0]); err != nil || got.Records != 256 {
				t.Fatalf("compression %+v: %v", got, err)
			}
			check(wanted)
			expectProgress("ready", 1)
			if err := verifyIndexes(ctx, store.writer); err != nil {
				t.Fatal(err)
			}
			if _, err := store.writer.ExecContext(ctx, "DELETE FROM messages_plain WHERE id=?", live[0].ID); err != nil {
				t.Fatal(err)
			}
			if err := verifyIndexes(ctx, store.writer); err == nil {
				t.Fatal("accepted an incomplete search index")
			}
		})
	}
}
