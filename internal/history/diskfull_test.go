package history

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestFullDiskKeepsHistorySearchable(t *testing.T) {
	for _, step := range []string{"append", "seal", "expire"} {
		t.Run(step, func(t *testing.T) {
			r := openRooms(t)
			ctx := t.Context()
			exec := func(q string) {
				t.Helper()
				if _, err := r.store.writer.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			r.say(t, archiveFixture(t, r.lounge, 0, 320)...)
			if err := r.store.Bookmark(ctx, 3, true); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			var run func() error
			switch step {
			case "append":
				run = func() error {
					_, err := r.store.Append(ctx, line(r.lounge, 500, "ivy", strings.Repeat("More history ", 2048)))
					return err
				}
			case "seal":
				run = func() error {
					result, err := r.store.Seal(ctx, SealRequest{Buffer: r.lounge, Through: 300, Cutoff: now.Add(time.Hour)})
					if err == nil && result.Records == 0 {
						t.Fatal("seal returned success without compressing any messages")
					}
					return err
				}
			case "expire":
				sealForTest(t, r, r.lounge, 300)
				if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 24}}, 0, now); err != nil {
					t.Fatal(err)
				}
				jobs, err := r.reader.Due(ctx, now)
				if err != nil || len(jobs) != 1 {
					t.Fatalf("jobs %v %v", jobs, err)
				}
				batch, ok, err := jobs[0].Next(ctx)
				if err != nil || !ok {
					t.Fatalf("batch %v %v", ok, err)
				}
				exec(`CREATE TABLE spill(x BLOB); CREATE TRIGGER spill_pressure AFTER DELETE ON message_log BEGIN INSERT INTO spill VALUES(zeroblob(131072)); END`)
				run = func() error {
					_, removed, err := r.store.PruneStep(ctx, batch, now)
					if err != nil {
						return err
					}
					if removed != len(batch.ids) {
						t.Fatalf("expired %d of %d messages", removed, len(batch.ids))
					}
					for _, id := range batch.ids {
						if _, err := r.reader.Message(ctx, id); !errors.Is(err, ErrNotFound) {
							t.Fatalf("expired message %d: %v", id, err)
						}
					}
					return nil
				}
			}
			req := SearchRequest{Scope: r.lounge, Text: "Example.Scene", Limit: 41}
			want := archiveHits(t, r, req)
			if len(want) != 320 || !want[len(want)-3].Bookmarked {
				t.Fatal("missing initial bookmark")
			}
			exec("VACUUM")
			var pages int
			if err := r.store.writer.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
				t.Fatal(err)
			}
			exec(fmt.Sprintf("PRAGMA max_page_count=%d", pages))
			err := run()
			const sqliteFull = 13
			if cause, ok := errors.AsType[*sqlite.Error](err); !ok || cause.Code()&0xff != sqliteFull {
				t.Fatalf("want SQLITE_FULL, got %v", err)
			}
			if got := archiveHits(t, r, req); !reflect.DeepEqual(got, want) {
				t.Fatalf("history changed after disk full: %d", len(got))
			}
			exec("PRAGMA max_page_count=1000000")
			if step == "expire" {
				exec("DROP TRIGGER spill_pressure")
			}
			if err := run(); err != nil {
				t.Fatalf("retry: %v", err)
			}
			if err := verifyIndexes(ctx, r.store.writer); err != nil {
				t.Fatal(err)
			}
			if original, err := r.reader.Message(ctx, 3); err != nil || !original.Bookmarked {
				t.Fatalf("bookmark missing: %v", err)
			}
			last := r.say(t, line(r.lounge, 901, "ivy", "still here"))[0]
			wantID := want[0].ID + 1
			if step == "append" {
				wantID++
			}
			if last.ID != wantID {
				t.Fatalf("message ID %d after retry, want %d", last.ID, wantID)
			}
		})
	}
}
