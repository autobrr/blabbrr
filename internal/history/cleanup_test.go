package history

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (r rooms) cleanup(t *testing.T, c CleanupRequest) *CleanupPlan {
	t.Helper()
	plan, err := r.reader.PreviewCleanup(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func (r rooms) cleanAll(t *testing.T, plan *CleanupPlan) int {
	t.Helper()
	n := 0
	for {
		batch, ok, err := plan.Next(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return n
		}
		changed, count, err := r.store.CleanEvents(t.Context(), batch)
		if err != nil || count == 0 || changed.ID == 0 {
			t.Fatal(n, count, changed.ID, err)
		}
		n += count
	}
}

func TestCleanupProtectsSavedExceptionsAndNewerRows(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	room, err := r.reader.Buffer(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	rev := int64(0)
	for _, c := range []LoggingChange{
		{Rule: EventRule{"part": "skip"}},
		{Network: room.Network, Rule: EventRule{"join": "save"}},
		{Buffer: r.lounge, Rule: EventRule{"join": "skip", "part": "save"}},
	} {
		c.Revision = rev
		if _, err := r.store.SetLogging(ctx, c); err != nil {
			t.Fatal(err)
		}
		rev++
	}
	var in []Draft
	for i, k := range []domain.MessageKind{"message", "notice", "action", "error", "join", "part", "quit", "join", "join", "join", "join", "join", "part", "join"} {
		d := line(r.lounge, i, "ivy", fmt.Sprintf("item %02d", i))
		d.Kind = k
		switch i {
		case 7:
			d.Self = true
		case 8:
			d.Highlight = true
		case 9:
			d.ClientTag = "in-flight"
		case 12, 13:
			d.Buffer = r.help
		}
		in = append(in, d)
	}
	added := r.say(t, in...)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=NULL WHERE id=?", added[10].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET flags=flags | ? WHERE id=?", flagBookmark, added[11].ID); err != nil {
		t.Fatal(err)
	}
	c := CleanupRequest{Revision: rev, Kinds: []domain.MessageKind{"join", "part"}}
	plan := r.cleanup(t, c)
	if impact := plan.Impact; impact.Total != 2 || impact.ByKind["join"] != (CleanupCount{Removing: 1, Protected: 6}) || impact.ByKind["part"] != (CleanupCount{Removing: 1, Protected: 1}) {
		t.Fatalf("global %+v", impact)
	}
	c.Network = room.Network
	if got := r.cleanup(t, c).Impact.Total; got != 3 {
		t.Fatal("network", got)
	}
	c.Buffer, c.Network = r.lounge, 0
	if got := r.cleanup(t, c).Impact.Total; got != 2 {
		t.Fatal("room", got)
	}
	c.IncludeEarlier = true
	if got := r.cleanup(t, c).Impact.Total; got != 3 {
		t.Fatal("earlier", got)
	}
	later := r.say(t, in[4])[0]
	if n := r.cleanAll(t, plan); n != 2 {
		t.Fatal(n)
	}
	if current, complete, err := r.reader.Since(ctx, 0, 50); err != nil || complete || len(current) != 0 {
		t.Fatalf("replayed across cleanup: %v, %v", complete, err)
	}
	for i, want := range append(added, later) {
		got, err := r.reader.Message(ctx, want.ID)
		if i == 4 || i == 12 {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected event %d to be removed: %v", i, err)
			}
		} else if err != nil || got.Text != want.Text || got.Kind != want.Kind {
			t.Fatalf("lost %d: %+v %v", i, got, err)
		}
	}
	if rows, complete, err := r.reader.Since(ctx, added[12].ID, 50); err != nil || !complete || !slices.Equal(ids(rows), []domain.MessageID{added[13].ID, later.ID}) {
		t.Fatalf("tail replay %v %v %v", ids(rows), complete, err)
	}
	if got := r.cleanup(t, CleanupRequest{Revision: rev, Kinds: c.Kinds}).Impact.Total; got != 1 {
		t.Fatal(got)
	}
}

func TestCleanupInvalidOrStaleSelection(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	event := line(r.lounge, 1, "ivy", "joins")
	event.Kind = "join"
	r.say(t, event, event)
	kinds := []domain.MessageKind{"join"}
	for _, c := range []CleanupRequest{{}, {Kinds: []domain.MessageKind{"message"}}, {Kinds: []domain.MessageKind{"join", "kick", "notice"}}, {Kinds: []domain.MessageKind{"join", "join"}}, {Buffer: -1, Kinds: kinds}, {Network: 99, Kinds: kinds}, {Buffer: r.lounge, Network: 1, Kinds: kinds}, {Revision: 1, Kinds: kinds}} {
		if _, err := r.reader.PreviewCleanup(ctx, c); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	plan := r.cleanup(t, CleanupRequest{Kinds: kinds})
	kinds[0] = "message"
	batch, ok, err := plan.Next(ctx)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if _, err := r.store.SetLogging(ctx, LoggingChange{Rule: EventRule{"join": "skip"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.store.CleanEvents(ctx, batch); !errors.Is(err, ErrStaleCleanup) {
		t.Fatal(err)
	}
	c := CleanupRequest{Revision: 1, Kinds: []domain.MessageKind{"join"}}
	plan = r.cleanup(t, c)
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET flags=flags|? WHERE id=2", flagBookmark); err != nil {
		t.Fatal(err)
	}
	if _, _, err := plan.Next(ctx); !errors.Is(err, ErrStaleCleanup) {
		t.Fatal("changed eligibility accepted", err)
	}
	plan = r.cleanup(t, c)
	batch, ok, err = plan.Next(ctx)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET flags=flags|? WHERE id=1", flagBookmark); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.store.CleanEvents(ctx, batch); !errors.Is(err, ErrStaleCleanup) {
		t.Fatal("queued stale ids accepted", err)
	}
	if all, _, err := r.reader.Since(ctx, 0, 3); err != nil || len(all) != 2 {
		t.Fatal(len(all), err)
	}
}

func TestCleanupAcrossCompressedPages(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	var drafts []Draft
	for i := range 8500 {
		d := line(r.lounge, i, "friend", fmt.Sprintf("preserved %05d ", i)+strings.Repeat("text ", 30))
		if i%2 == 1 {
			d.Kind = "part"
			d.Text = "left"
		}
		drafts = append(drafts, d)
	}
	for rows := range slices.Chunk(drafts, 256) {
		r.say(t, rows...)
	}
	for {
		result, err := r.store.Seal(ctx, SealRequest{Buffer: r.lounge, Cutoff: time.Now().Add(time.Hour), Through: 8500})
		if err != nil {
			t.Fatal(err)
		}
		if result.Next == 0 {
			break
		}
	}
	var count int
	if err := r.store.reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM message_log WHERE block_id IS NOT NULL").Scan(&count); err != nil || count < 4096 {
		t.Fatal("fixture not compressed", count, err)
	}
	c := CleanupRequest{Kinds: []domain.MessageKind{"part"}}
	plan := r.cleanup(t, c)
	if plan.Impact.Total != 4250 {
		t.Fatal(plan.Impact)
	}
	if n := r.cleanAll(t, plan); n != 4250 {
		t.Fatal(n)
	}
	if got := r.cleanup(t, c).Impact.Total; got != 0 {
		t.Fatal(got)
	}
	hits, err := r.reader.Search(ctx, SearchRequest{Scope: r.lounge, Text: "preserved", Limit: 40})
	if err != nil || len(hits.Hits) != 40 {
		t.Fatal(len(hits.Hits), err)
	}
	page, err := r.reader.Page(ctx, r.lounge, Latest(), 40)
	if err != nil || len(page.Messages) != 40 {
		t.Fatal(err)
	}
	for i, m := range page.Messages {
		if m.ID != domain.MessageID(8421+2*i) || m.Text != drafts[m.ID-1].Text {
			t.Fatal(i, m.ID)
		}
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupYieldsToPendingCheckpoints(t *testing.T) {
	r := openRooms(t)
	d := line(r.lounge, 0, "visitor", "leaving")
	d.Kind = domain.KindPart
	r.say(t, d)
	p := r.cleanup(t, CleanupRequest{Kinds: []domain.MessageKind{domain.KindPart}})
	r.store.waitingPages.Store(maxPendingPages)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, ok, err := p.Next(ctx); ok || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cleanup advanced before the checkpoint finished: %t, %v", ok, err)
		}
	})
	r.store.waitingPages.Store(0)
	if removed := r.cleanAll(t, p); removed != 1 {
		t.Fatalf("resumed cleanup removed %d events", removed)
	}
}
