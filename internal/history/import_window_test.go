package history

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func packedIDs(t *testing.T, path string) []domain.MessageID {
	t.Helper()
	var ids []domain.MessageID
	ctx := t.Context()
	if err := Verify(ctx, path); err != nil {
		t.Fatal(err)
	}
	err := withExclusiveStore(ctx, path, func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT id FROM message_log WHERE block_id IS NOT NULL ORDER BY id")
		if err != nil {
			return err
		}
		ids, err = collect(rows, func(row *sql.Rows) (domain.MessageID, error) {
			var id domain.MessageID
			err := row.Scan(&id)
			return id, err
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestImportProtectsTheNewestStoredMessages(t *testing.T) {
	large := strings.Repeat("compressible content from a private chat ", 110)
	for _, n := range []int{2047, 2048, 2049, 4097} {
		rows := archiveRows(n + 1)
		rows[0].Text = large
		rows[17].Kind = domain.KindJoin
		f := previewArchive(t, "", testArchive(), rows, ImportOptions{Skip: domain.AllEvents, Compress: true})
		if f.Report.Total.Added != int64(n) {
			t.Fatal(f.Report)
		}
		file, _ := writeArchive(t, f)
		ids := packedIDs(t, file)
		if n <= 2048 && len(ids) != 0 || n > 2048 && (len(ids) == 0 || ids[0] != 1 || ids[len(ids)-1] > domain.MessageID(n+1-2048)) {
			t.Fatalf("%d lines, packed %d outside the count window", n, len(ids))
		}
	}
}

func TestImportProtectsSevenDaysInBusyRooms(t *testing.T) {
	f := archiveRows(6100)
	for i := range f {
		if i >= 300 {
			f[i].Time = domain.UnixMilli(time.Now().Add(-6*24*time.Hour).UnixMilli() + int64(i))
		}
	}
	p := previewArchive(t, "", testArchive(), f, ImportOptions{Compress: true})
	file, _ := writeArchive(t, p)
	ids := packedIDs(t, file)
	if len(ids) < 256 || ids[len(ids)-1] > 300 {
		t.Fatalf("packed %d lines, want only old messages", len(ids))
	}
}

func TestResumeKeepsTheOriginalSevenDayCutoff(t *testing.T) {
	testCompressionWithClock(t, func(t *testing.T) {
		ctx := t.Context()
		rows := archiveRows(6100)
		cutoff := time.Now().UTC().AddDate(0, 0, -7).UnixMilli()
		for i := range rows {
			rows[i].Time = domain.UnixMilli(cutoff + int64(i) - 2560)
			rows[i].Text += strings.Repeat(" repeated history", 5)
		}
		a := testArchive()
		o := ImportOptions{Compress: true}
		first := previewArchive(t, "", a, rows, o)
		estimate := first.Report.Estimate
		path := filepath.Join(t.TempDir(), "resumed.db")
		calls := 0
		full := errors.New("pause after one chunk")
		_, err := first.Write(ctx, CopyOptions{Target: path, CheckSpace: func(int64) error {
			calls++
			if calls == 3 {
				return full
			}
			return nil
		}})
		if !errors.Is(err, full) {
			t.Fatalf("expected pause, got %v", err)
		}
		<-time.After(24 * time.Hour)
		retry := previewArchive(t, "", a, rows, o)
		if retry.Report.Estimate >= estimate {
			t.Fatalf("the second day did not move the preview window: %d / %d", retry.Report.Estimate, estimate)
		}
		resume := CopyOptions{Target: path, Resume: true}
		if _, err := previewArchive(t, "", a, rows, ImportOptions{Compress: true, AnnounceSource: func(string, string) string { return "" }}).Write(ctx, resume); err == nil {
			t.Fatal("resumed an all-chats copy with a different policy")
		}
		network, err := retry.Write(ctx, resume)
		if err != nil {
			t.Fatal(err)
		}
		if retry.Report.Estimate != estimate {
			t.Fatal("did not keep the original estimate")
		}
		ids := packedIDs(t, path)
		if len(ids) != 2560 || ids[len(ids)-1] != 2560 || slices.Contains(ids, 2561) {
			t.Fatalf("want only messages strictly before the first cutoff, packed %d", len(ids))
		}
		if got := previewArchive(t, path, a, rows, ImportOptions{Into: network, Compress: true}).Report.Total; got.Added != 0 || got.Processed != 6100 {
			t.Fatal(got)
		}
	})
}

func TestAnnounceOnlyImportUsesTheSavedNetworkAndChannelType(t *testing.T) {
	ctx := t.Context()
	a := testArchive()
	rows := archiveRows(2304)
	for _, tc := range []struct {
		kind   string
		preset string
		want   int
	}{
		{"auto", "fixture", 256},
		{"chat", "fixture", 0},
		{"announce", "", 256},
		{"auto", "", 0},
	} {
		t.Run(tc.kind+"/"+tc.preset, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "existing.db")
			store, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			net, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "saved", Address: "irc.example.test", Nick: "one"})
			if err == nil {
				var room domain.Buffer
				room, _, err = store.EnsureBuffer(ctx, net.ID, "#help", domain.BufferChannel, false)
				if err == nil && tc.kind != "auto" {
					err = store.SetChannelType(ctx, room.ID, tc.kind)
				}
			}
			if err = errors.Join(err, store.Close(ctx)); err != nil {
				t.Fatal(err)
			}
			options := ImportOptions{Into: net.ID, Compress: true, AnnounceSource: func(address, channel string) string {
				if address != "irc.example.test" || channel != "#help" {
					t.Fatalf("checked %q %q", address, channel)
				}
				return tc.preset
			}}
			destination, _ := writeArchive(t, previewArchive(t, path, a, rows, options))
			if got := len(packedIDs(t, destination)); got != tc.want {
				t.Fatalf("packed %d, want %d", got, tc.want)
			}
		})
	}
}

func TestImportCountsAfterMatchingAndFillsTheSavedPrefix(t *testing.T) {
	a := testArchive()
	rows := archiveRows(4500)
	saved, network := writeArchive(t, previewArchive(t, "", a, rows[:2000], ImportOptions{}))
	options := ImportOptions{Into: network, Compress: true, Overlap: "match"}
	p := previewArchive(t, saved, a, rows[1800:3500], options)
	if p.Report.Total.Existing != 200 || p.Report.Total.Added != 1500 {
		t.Fatal(p.Report)
	}
	merged, _ := writeArchive(t, p)
	ids := packedIDs(t, merged)
	if len(ids) < 1280 || ids[0] != 1 || ids[len(ids)-1] > 3500-2048 {
		t.Fatalf("packed %d after appending to a quiet conversation", len(ids))
	}
	again := previewArchive(t, merged, a, rows[1800:3500], options)
	if again.Report.Total.Added != 0 {
		t.Fatal(again.Report)
	}
}
