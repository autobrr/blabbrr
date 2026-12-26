package history

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const upkeepLines = 1500

func (b backfilled) fill(t *testing.T, room domain.BufferID, count int) []string {
	t.Helper()
	texts := make([]string, count)
	lines := make([]Draft, count)
	for i := range lines {
		texts[i] = "old needle " + strconv.Itoa(i)
		lines[i] = said(room, i*1000, "nick"+strconv.Itoa(i%7), texts[i])
		lines[i].Time -= domain.UnixMilli(100 * 24 * time.Hour / time.Millisecond)
	}
	b.stage(t, room, "", "end", lines...)
	return texts
}

func (b backfilled) chatter(t *testing.T, room domain.BufferID, name string, count int) []string {
	t.Helper()
	texts := make([]string, count)
	lines := make([]Draft, count)
	for i := range lines {
		texts[i] = name + " needle " + strconv.Itoa(i)
		lines[i] = said(room, i*1000, "nick"+strconv.Itoa(i%7), texts[i])
	}
	b.say(t, lines...)
	return texts
}

func findAll(t *testing.T, reader *Reader, text string, room domain.BufferID) []string {
	t.Helper()
	var found []string
	for before := domain.MessageID(0); ; {
		result, err := reader.Search(t.Context(), SearchRequest{Text: text, Scope: room, Before: before, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, textsOf(result.Hits)...)
		if before = result.Next; before == 0 {
			slices.Reverse(found)
			return found
		}
	}
}

func (b backfilled) plainLines(t *testing.T, room domain.BufferID) int {
	t.Helper()
	var plain int
	if err := b.store.reader.QueryRowContext(t.Context(), `SELECT count(*) FROM message_log WHERE buffer_id=? AND block_id IS NULL`, room).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	return plain
}

func TestOldMessagesBelowACompressedChatAreCompressedToo(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	live := b.chatter(t, room, "live", 1024)
	sealForTest(t, b.rooms, room, newestPossibleID)
	if plain := b.plainLines(t, room); plain != 0 {
		t.Fatalf("%d live lines are still plain", plain)
	}
	old := b.fill(t, room, upkeepLines)
	b.settle(t)
	for range 4 {
		if _, err := b.store.PlaceBackfill(t.Context(), b.network); err != nil {
			t.Fatal(err)
		}
	}
	sealForTest(t, b.rooms, room, newestPossibleID)
	b.place(t)
	want := slices.Concat(old, live)
	check := func(when string) {
		t.Helper()
		if got := b.texts(t, room); !slices.Equal(got, want) {
			t.Fatalf("%s the chat has %d lines, want %d in order", when, len(got), len(want))
		}
		if got := findAll(t, b.reader, "needle", room); !slices.Equal(got, want) {
			t.Fatalf("%s a search in the chat finds %d lines, want %d in order", when, len(got), len(want))
		}
		if got := findAll(t, b.reader, "needle", 0); !slices.Equal(got, want) {
			t.Fatalf("%s a search everywhere finds %d lines, want %d in order", when, len(got), len(want))
		}
		verifyCopy(t, b.rooms)
	}
	check("after placing")
	sealForTest(t, b.rooms, room, newestPossibleID)
	if plain := b.plainLines(t, room); plain != 0 {
		t.Fatalf("%d of %d lines are still plain", plain, len(want))
	}
	check("after compressing")
}

func TestBackupAndCompactCopyKeepOldMessages(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	live := b.chatter(t, room, "live", 300)
	want := slices.Concat(b.fill(t, room, upkeepLines), live)
	b.settle(t)
	if _, err := b.store.PlaceBackfill(t.Context(), b.network); err != nil {
		t.Fatal(err)
	}
	source := verifyCopy(t, b.rooms)
	copied := func() error { return nil }
	backup, compacted := filepath.Join(t.TempDir(), "backup.db"), filepath.Join(t.TempDir(), "compact.db")
	if err := Backup(t.Context(), source, backup, copied); err != nil {
		t.Fatal(err)
	}
	totals, err := CompactCopy(t.Context(), source, compacted, copied, CompactOptions{All: true, Days: 1})
	if err != nil || totals.Messages < placedPerStep {
		t.Fatalf("compressed %+v: %v", totals, err)
	}
	for _, path := range []string{backup, compacted} {
		store := openStore(t, path, Options{})
		restored := backfilled{rooms: rooms{store: store, reader: store.Reader()}, network: b.network}
		restored.place(t)
		if got := restored.texts(t, room); !slices.Equal(got, want) {
			t.Fatalf("%s has %d lines, want %d in order", filepath.Base(path), len(got), len(want))
		}
		if got := findAll(t, restored.reader, "needle", 0); !slices.Equal(got, want) {
			t.Fatalf("a search in %s finds %d lines, want %d in order", filepath.Base(path), len(got), len(want))
		}
		verifyCopy(t, restored.rooms)
	}
}

func (b backfilled) expire(t *testing.T, rule Retention) {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	settings, err := b.reader.Storage(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.SetRetention(ctx, RetentionChange{Rule: &rule}, settings.Revision, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := b.reader.Due(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range jobs {
		for {
			batch, more, err := job.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				break
			}
			if _, _, err := b.store.PruneStep(ctx, batch, now); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRetentionTreatsOldMessagesAsEarlierHistory(t *testing.T) {
	for _, test := range []struct {
		name    string
		rule    Retention
		oldKept bool
		live    int
	}{
		{name: "days", rule: Retention{Days: 30}, oldKept: true, live: 40},
		{name: "count", rule: Retention{Count: 10}, oldKept: true, live: 10},
		{name: "days and earlier history", rule: Retention{Days: 30, IncludeEarlier: true}, live: 40},
		{name: "count and earlier history", rule: Retention{Count: 10, IncludeEarlier: true}, live: 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := openReserved(t)
			room := b.open(t, b.network, "#room")
			live := b.chatter(t, room, "live", 40)
			old := b.fill(t, room, 300)
			b.settle(t)
			b.place(t)
			b.expire(t, test.rule)
			want := live[40-test.live:]
			if test.oldKept {
				want = slices.Concat(old, want)
			}
			if got := b.texts(t, room); !slices.Equal(got, want) {
				t.Fatalf("%d lines remain, want %d", len(got), len(want))
			}
			verifyCopy(t, b.rooms)
		})
	}
}

func TestASmallNewHistoryPreparesCompressionAtOnce(t *testing.T) {
	b := openReserved(t)
	b.chatter(t, b.open(t, b.network, "#room"), "live", 20)
	ready, err := b.store.prepareCompression(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	state, err := compressionStatus(t.Context(), b.store.reader)
	if err != nil || !ready || !state.native || state.incremental {
		t.Fatalf("twenty lines left compression at %+v (ready %v): %v", state, ready, err)
	}
}

func TestOldMessagesArriveWhileCompressionPrepares(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	live := b.chatter(t, room, "live", preparationBatch*2+100)
	old := b.fill(t, room, 700)
	b.settle(t)
	for ready := false; !ready; {
		var err error
		if ready, err = b.store.prepareCompression(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := b.store.PlaceBackfill(t.Context(), b.network); err != nil {
			t.Fatal(err)
		}
		verifyCopy(t, b.rooms)
	}
	b.place(t)
	verifyCopy(t, b.rooms)
	want := slices.Concat(old, live)
	if got := findAll(t, b.reader, "needle", room); !slices.Equal(got, want) {
		t.Fatalf("a search finds %d lines, want %d in order", len(got), len(want))
	}
}

func TestAnOfflineImportAddsNetworksAfterReservedIDs(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	live := b.chatter(t, room, "live", 30)
	path := verifyCopy(t, b.rooms)
	var imported domain.BufferID
	if err := Offline(t.Context(), path, "", nil, func(ctx context.Context, batch *Batch) error {
		network, err := batch.AddNetwork(ctx, domain.NetworkConfig{Name: "imported"})
		if err != nil {
			return err
		}
		if imported, err = batch.AddBuffer(ctx, BufferDraft{Network: network, Name: "#imported", Kind: domain.BufferChannel}); err != nil {
			return err
		}
		return batch.Append(ctx, line(imported, 1, "oak", "imported needle"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := Verify(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, path, Options{})
	after := backfilled{rooms: rooms{store: store, reader: store.Reader()}, network: b.network}
	old := after.fill(t, room, 300)
	after.settle(t)
	after.place(t)
	if got, want := after.texts(t, room), slices.Concat(old, live); !slices.Equal(got, want) {
		t.Fatalf("the chat has %d lines, want %d in order", len(got), len(want))
	}
	if got := after.texts(t, imported); !slices.Equal(got, []string{"imported needle"}) {
		t.Fatalf("the imported chat reads %q", got)
	}
	verifyCopy(t, after.rooms)
}
