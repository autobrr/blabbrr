package history

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestCompactCopyPreservesSourceAndRecentText(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.lounge, 0, 320)...)
	r.say(t, archiveFixture(t, r.help, 0, 160)...)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetChannelType(ctx, r.help, "chat"); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Bookmark(ctx, 103, true); err != nil {
		t.Fatal(err)
	}
	req := SearchRequest{Text: "RareComet", Limit: 5}
	expected := archiveHits(t, r, req)
	var original []domain.Message
	original, _, err := r.reader.Since(ctx, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source.db")
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", source); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "copy.db")
	var copied bool
	result, err := CompactCopy(ctx, source, target, func() error { copied = true; return nil }, CompactOptions{Days: 7, Recent: 64, AnnounceSource: func(string, string) string { return "match" }})
	if err != nil || !copied || result.Messages != 256 || result.Blocks != 1 {
		t.Fatalf("compressed %+v: %v", result, err)
	}
	for _, entry := range []struct {
		path string
		want int
	}{{target, 256}, {source, 0}} {
		store, err := Open(ctx, entry.path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close(context.WithoutCancel(ctx))
		got, _, err := store.Reader().Since(ctx, 0, 500)
		if err != nil || !reflect.DeepEqual(got, original) {
			t.Fatalf("replay changed %d %v", len(got), err)
		}
		if actual := archiveHits(t, rooms{store: store, reader: store.Reader()}, req); !reflect.DeepEqual(actual, expected) {
			t.Fatal("search changed after restoring a compressed database")
		}
		var n, through int
		if err := store.writer.QueryRowContext(ctx, `SELECT count(*),coalesce(max(id),0) FROM message_log WHERE block_id IS NOT NULL AND text IS NULL`).Scan(&n, &through); err != nil || n != entry.want || through != entry.want {
			t.Fatalf("%d compressed through %d, want %d: %v", n, through, entry.want, err)
		}
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
}

func TestCompactAgeLimitAndLargerRecentWindowOnAnExistingCopy(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.lounge, 0, 256)...)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=? WHERE id<=128", time.Now().AddDate(0, 0, -8).Unix()); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source.db")
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", source); err != nil {
		t.Fatal(err)
	}
	for _, recent := range []int{0, 2048} {
		target := filepath.Join(t.TempDir(), "copy.db")
		_, err := CompactCopy(ctx, source, target, func() error { return nil }, CompactOptions{Days: 7, Recent: recent, All: true})
		if err != nil {
			t.Fatal(err)
		}
		db, err := openReader(target)
		if err != nil {
			t.Fatal(err)
		}
		var compressed, plain int
		err = db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE id<=128 AND block_id IS NOT NULL),
 count(*) FILTER (WHERE id>128 AND block_id IS NULL) FROM message_log`).Scan(&compressed, &plain)
		if err := errors.Join(err, db.Close()); err != nil || compressed != 128 || plain != 128 {
			t.Fatalf("recent %d: %d old messages compressed, %d recent messages plain: %v", recent, compressed, plain, err)
		}
		source = target
	}
}

func TestCompactCopyPreservesOverlappingWindowsAcrossAnotherPass(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	for i, start := range []int{blockSpan - 192, 4*blockSpan - 192} {
		if _, err := r.store.writer.ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name='message_log'; INSERT INTO sqlite_sequence(name,seq)VALUES('message_log',?)", start); err != nil {
			t.Fatal(err)
		}
		left := archiveFixture(t, r.lounge, 256*i, 192)
		right := archiveFixture(t, r.help, 256*i, 192)
		rows := make([]Draft, 0, 2*len(left))
		for n := range left {
			rows = append(rows, left[n], right[n])
		}
		r.say(t, rows...)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
		t.Fatal(err)
	}
	expected, _, err := r.reader.Since(ctx, 0, 1000)
	if err != nil || len(expected) != 768 {
		t.Fatalf("fixture %d: %v", len(expected), err)
	}
	source := filepath.Join(t.TempDir(), "source.db")
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", source); err != nil {
		t.Fatal(err)
	}
	for pass, recent := range []int{96, 0, 0} {
		dst := filepath.Join(t.TempDir(), "copy.db")
		totals, err := CompactCopy(ctx, source, dst, func() error { return nil }, CompactOptions{Days: 7, Recent: recent, All: true})
		want := []int64{576, 192, 0}[pass]
		if err != nil || totals.Messages != want {
			t.Fatalf("pass %d compressed %+v, want %d: %v", pass, totals, want, err)
		}
		s, err := Open(ctx, dst)
		if err != nil {
			t.Fatal(err)
		}
		var indexes int
		if err := s.writer.QueryRowContext(ctx, "SELECT count(*) FROM search_ranges").Scan(&indexes); err != nil {
			t.Fatal(err)
		}
		if indexes != []int{2, 1, 1}[pass] {
			t.Fatalf("pass %d retained %d search indexes", pass, indexes)
		}
		got := archiveHits(t, rooms{store: s, reader: s.Reader()}, SearchRequest{Text: "RareComet", Limit: 3})
		expectedHits := archiveHits(t, r, SearchRequest{Text: "RareComet", Limit: 3})
		if !reflect.DeepEqual(got, expectedHits) {
			t.Fatalf("pass %d skipped a retired range", pass)
		}
		messages, _, err := s.Reader().Since(ctx, 0, 1000)
		if err != nil || !reflect.DeepEqual(messages, expected) {
			t.Fatalf("pass %d altered retained messages: %v", pass, err)
		}
		if err := s.Close(ctx); err != nil {
			t.Fatal(err)
		}
		source = dst
	}
}

func TestCompactUsesTheSelectedNetworkAndKeepsChannelTypesSeparateFromRetention(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	second, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "second", Address: "127.0.0.1:2", Nick: "reader", Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := r.store.EnsureBuffer(ctx, second.ID, "#lounge", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []domain.BufferID{r.lounge, other.ID} {
		r.say(t, archiveFixture(t, room, 0, 320)...)
	}
	now := time.Now()
	old := now.AddDate(0, 0, -45).Unix()
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?1; UPDATE receipt_windows SET started=?1", old); err != nil {
		t.Fatal(err)
	}
	search := SearchRequest{Text: "Example.Scene", Limit: 50, Scope: r.lounge}
	expectedHits := archiveHits(t, r, search)
	search.Scope = 0
	expected, _, err := r.reader.Since(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	detect := func(address, channel string) string {
		if address == "127.0.0.1:1" && channel == "#lounge" {
			return "North"
		}
		return ""
	}
	for _, manual := range []bool{false, true} {
		want := r.lounge
		if manual {
			want = other.ID
			if err := r.store.SetChannelType(ctx, r.lounge, "chat"); err != nil {
				t.Fatal(err)
			}
			if err := r.store.SetChannelType(ctx, other.ID, "announce"); err != nil {
				t.Fatal(err)
			}
		}
		path := t.TempDir()
		src, dst := filepath.Join(path, "source.db"), filepath.Join(path, "compact.db")
		if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", src); err != nil {
			t.Fatal(err)
		}
		result, err := CompactCopy(ctx, src, dst, func() error { return nil }, CompactOptions{Days: 7, Recent: 64, AnnounceSource: detect})
		if err != nil || result.Messages != 256 {
			t.Fatalf("manual=%v: compressed %+v: %v", manual, result, err)
		}
		s, err := Open(ctx, dst)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close(context.WithoutCancel(ctx))
		var compressed int
		if err := s.writer.QueryRowContext(ctx, "SELECT count(*) FROM message_log WHERE block_id IS NOT NULL AND buffer_id=?", want).Scan(&compressed); err != nil || compressed != 256 {
			t.Fatalf("compressed %d messages on %d: %v", compressed, want, err)
		}
		got, _, err := s.Reader().Since(ctx, 0, 1000)
		if err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("manual=%v: history changed after compression: %v", manual, err)
		}
		if !manual {
			continue
		}
		change := RetentionChange{Buffer: other.ID, Rule: &Retention{Days: 30}}
		preview, err := s.Reader().PreviewRetention(ctx, change, now)
		if err != nil || len(preview.Rooms) != 1 || preview.Rooms[0].Buffer != other.ID || preview.Rooms[0].Expiring != 320 {
			t.Fatalf("preview %+v: %v", preview, err)
		}
		if err := s.SetRetention(ctx, change, preview.Revision, now); err != nil {
			t.Fatal(err)
		}
		report, err := s.Reader().Storage(ctx, func(string, string) string { return "Changed preset" })
		if err != nil {
			t.Fatal(err)
		}
		for _, room := range report.Rooms {
			if room.ID == other.ID && (room.Type != "announce" || room.Source != "buffer" || room.Effective.Days != 30) {
				t.Fatalf("manual announce %+v", room)
			}
			if room.ID == r.lounge && (room.Type != "chat" || !room.Effective.Forever()) {
				t.Fatalf("manual chat %+v", room)
			}
		}
		jobs, err := s.Reader().Due(ctx, now)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("due %d %v", len(jobs), err)
		}
		for {
			batch, ok, err := jobs[0].Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			if _, _, err := s.PruneStep(ctx, batch, now); err != nil {
				t.Fatal(err)
			}
		}
		kept := archiveHits(t, rooms{store: s, reader: s.Reader()}, search)
		if len(kept) != 320 || !reflect.DeepEqual(kept, expectedHits) {
			t.Fatalf("after the second network expires, got %d messages", len(kept))
		}
		if err := verifyIndexes(ctx, s.writer); err != nil {
			t.Fatal(err)
		}
	}
}
