package history

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestPreviewDuringExpiryOrPolicyChange(t *testing.T) {
	for _, action := range []string{"expire", "change settings"} {
		t.Run(action, func(t *testing.T) {
			r := openRooms(t)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			now := time.Now()
			r.say(t, archiveFixture(t, r.lounge, 0, 17)...)
			sealForTest(t, r, r.lounge, 12)
			change := RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 1}}
			if err := r.store.SetRetention(ctx, change, 0, now); err != nil {
				t.Fatal(err)
			}
			jobs, err := r.reader.Due(ctx, now)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("expiry jobs: %d %v", len(jobs), err)
			}
			batch, ok, err := jobs[0].Next(ctx)
			if err != nil || !ok {
				t.Fatalf("batch: %v %v", ok, err)
			}
			want, err := r.reader.PreviewRetention(ctx, change, now)
			if err != nil || len(want.Rooms) != 1 || want.Rooms[0].Expiring != 16 {
				t.Fatalf("initial preview %+v: %v", want, err)
			}

			var readers [8]Reader
			start, resume := make(chan struct{}), make(chan struct{})
			scanning := make(chan struct{}, len(readers))
			for i := range readers {
				db, err := openReader(r.store.path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				readers[i].db = db
				db.SetMaxOpenConns(1)
				conn, err := db.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				pause := sync.OnceFunc(func() {
					select {
					case scanning <- struct{}{}:
					case <-ctx.Done():
						return
					}
					select {
					case <-resume:
					case <-ctx.Done():
					}
				})
				err = conn.Raw(func(raw any) error {
					return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(op sqlite.AuthorizerActionCode, table, column, _, _ string) sqlite.AuthorizerReturnCode {
						if op == sqlite.AuthRead && table == "message_log" && column == "original_bytes" {
							pause()
						}
						return sqlite.AuthorizerOK
					})
				})
				if err := errors.Join(err, conn.Close()); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			for i := range readers {
				wg.Go(func() {
					<-start
					got, err := readers[i].PreviewRetention(ctx, change, now)
					if action == "change settings" {
						if !errors.Is(err, ErrStaleRetention) {
							t.Errorf("stale preview %+v: %v", got, err)
						}
					} else if err != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("preview across expiry %+v, want %+v: %v", got, want, err)
					}
				})
			}
			close(start)
			defer wg.Wait()
			defer close(resume)
			for range readers {
				select {
				case <-scanning:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if action == "change settings" {
				if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge}, want.Revision, now); err != nil {
					t.Fatal(err)
				}
			} else if _, n, err := r.store.PruneStep(ctx, batch, now); err != nil || n != 16 {
				t.Fatalf("expired %d: %v", n, err)
			}
		})
	}
}

func TestPreviewMatchesAllMessageHeadersAfterCompression(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	const initial = 1024
	now := time.Unix(1_788_000_000, 0).UTC()
	drafts := archiveFixture(t, r.lounge, 0, initial)
	for i := range drafts {
		drafts[i].Time = domain.UnixMilli((now.Unix() - 86400*int64(i%19+9)) * 1000)
		switch i % 23 {
		case 0:
			drafts[i].Self = true
		case 1:
			drafts[i].Highlight = true
		case 2:
			drafts[i].ClientTag = drafts[i].MsgID
		case 3:
			drafts[i].Style = []domain.Span{{Text: drafts[i].Text, Bold: true}}
		}
	}
	r.say(t, drafts...)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=CASE WHEN id%5=0 THEN NULL ELSE ?-86400*(id%7+15) END", now.Unix()); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Bookmark(ctx, 31, true); err != nil {
		t.Fatal(err)
	}
	checks := []Retention{{Days: 1}, {Days: 1, IncludeEarlier: true}, {Days: 18, IncludeEarlier: true}, {Days: 19, Count: 426}, {Count: 77}, {Count: 256, IncludeEarlier: true}, {Count: 1800}, {Count: 1, IncludeEarlier: true}}
	preview := func() []RetentionPreview {
		t.Helper()
		var got []RetentionPreview
		for _, policy := range checks {
			result, err := r.reader.PreviewRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &policy}, now)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, result)
		}
		return got
	}
	want := preview()
	sealForTest(t, r, r.lounge, initial-72)
	if got := preview(); !reflect.DeepEqual(got, want) {
		t.Fatalf("compressed preview %+v, want %+v", got, want)
	}
	var blocks int
	if err := r.store.writer.QueryRowContext(ctx, "SELECT count(*) FROM history_block_counts").Scan(&blocks); err != nil || blocks < 2 {
		t.Fatalf("compressed summaries %d (%v)", blocks, err)
	}
	if err := r.store.Bookmark(ctx, 8, true); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Bookmark(ctx, 31, false); err != nil {
		t.Fatal(err)
	}
	before := preview()
	if reflect.DeepEqual(before, want) {
		t.Fatal("bookmark changes did not affect the preview")
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_block_counts SET summary=x'00' WHERE block_id=(SELECT max(block_id) FROM history_block_counts)"); err != nil {
		t.Fatal(err)
	}
	if got := preview(); !reflect.DeepEqual(got, before) {
		t.Fatal("damaged summary changed the result")
	}
	if err := verifyIndexes(ctx, r.store.writer); !errors.Is(err, errBlock) {
		t.Fatalf("accepted damaged summary: %v", err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "DELETE FROM history_block_counts"); err != nil {
		t.Fatal(err)
	}
	if got := preview(); !reflect.DeepEqual(got, before) {
		t.Fatal("missing summaries changed the result")
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewAfterPartOfABlockExpires(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	r.say(t, archiveFixture(t, r.lounge, 0, 128)...)
	sealForTest(t, r, r.lounge, 128)
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 120}}, 0, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expiry jobs: %d %v", len(jobs), err)
	}
	batch, ok, err := jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("batch: %v %v", ok, err)
	}
	if _, n, err := r.store.PruneStep(ctx, batch, now); err != nil || n != 8 {
		t.Fatalf("deleted %d: %v", n, err)
	}
	r.say(t, archiveFixture(t, r.lounge, 128, 4)...)
	got, err := r.reader.PreviewRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 2}}, now)
	if err != nil || len(got.Rooms) != 1 || got.Rooms[0].Expiring != 122 || got.Rooms[0].Protected != 0 {
		t.Fatalf("after repack: %+v %v", got, err)
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestRoomLinkSearchSkipsCompressedBlocksWithoutLinks(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	const n = 2048
	var drafts []Draft
	for i := range n + 1 {
		text := "a plain line in a quiet room without links"
		if i == 0 {
			text = "https://example.invalid/first"
		}
		drafts = append(drafts, line(r.lounge, i, "ivy", text))
	}
	r.say(t, drafts...)
	sealForTest(t, r, r.lounge, n)
	room := r.lounge
	lookup := func(t *testing.T) {
		t.Helper()
		for _, req := range []SearchRequest{{Text: "has:link", Scope: room, Limit: 5}, {Text: "in:#lounge has:link", Limit: 5}} {
			page, err := r.reader.Search(ctx, req)
			if err != nil || len(page.Hits) != 1 || page.Hits[0].ID != 1 || page.Next != 0 {
				t.Fatalf("first search stopped after %d of %d messages, hits %v, next %d (%v)", n+2-int(page.Next), n+1, ids(page.Hits), page.Next, err)
			}
		}
	}
	lookup(t)
	live := r.say(t, line(room, n+1, "ivy", "https://example.invalid/live"))[0]
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET flags=flags|? WHERE id=1500", flagLink); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE history_block_counts SET summary=x'00' WHERE block_id=(SELECT min(block_id) FROM history_block_counts)"); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{1, 2, 40} {
		got := archiveHits(t, r, SearchRequest{Text: "has:link", Scope: room, Limit: limit})
		if !reflect.DeepEqual(ids(got), []domain.MessageID{live.ID, 1500, 1}) {
			t.Fatalf("after live update and invalidation, limit %d: %v", limit, ids(got))
		}
	}
}
