package bouncer

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

func TestEventCleanupStopAndRetryAlongsideFeed(t *testing.T) {
	b, sink, password := feedFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	feed := openFeedFixture(t, b, sink, password)
	if err := feed.Join(ctx, "#lounge"); err != nil {
		t.Fatal(err)
	}
	rooms, err := b.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var lounge domain.BufferID
	for _, room := range rooms {
		if room.Name == "#lounge" {
			lounge = room.ID
		}
	}
	if lounge == 0 {
		t.Fatal(rooms)
	}
	const events = 2048
	var lines []history.Draft
	for i := range events {
		lines = append(lines, history.Draft{Buffer: lounge, Kind: domain.KindPart, Nick: "member", Text: "left", Time: domain.UnixMilli(i + 1)})
	}
	if _, err := b.store.Append(ctx, lines...); err != nil {
		t.Fatal(err)
	}
	request := history.CleanupRequest{Buffer: lounge, Kinds: []domain.MessageKind{"part"}}
	preview := func(want int64) string {
		t.Helper()
		check, done := context.WithTimeout(t.Context(), waitLimit)
		defer done()
		plan, err := b.PreviewCleanup(check, request)
		if err != nil || plan.Total != want || (want > 0) != (plan.Confirmation != "") {
			t.Fatal(want, plan.Total, err)
		}
		return plan.Confirmation
	}
	first := preview(events)
	b.cleanup.mu.Lock()
	b.cleanup.until = time.Now().Add(-time.Hour)
	b.cleanup.mu.Unlock()
	if _, err := b.ConfirmCleanup(ctx, first); !errors.Is(err, history.ErrStaleCleanup) {
		t.Fatal(err)
	}
	run := func(token string) CleanupStatus {
		t.Helper()
		progress, err := b.ConfirmCleanup(ctx, token)
		if err != nil || progress.State != "running" {
			t.Fatal(progress, err)
		}
		return progress
	}
	updates := b.hub.Subscribe(64)
	defer updates.Close()
	active := run(preview(events))
	if _, err := b.StopCleanup("wrong"); !errors.Is(err, history.ErrStaleCleanup) {
		t.Fatal(err)
	}
	for i := range 32 {
		text := "real announcement " + strconv.Itoa(i)
		sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "bot", Received: time.Now(), Time: time.Now(), Text: text, LiveText: text})
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case event := <-updates.Events():
			if _, ok := event.(domain.BufferChanged); !ok {
				continue
			}
		}
		break
	}
	if state, err := b.StopCleanup(active.ID); err != nil || state.State != "stopping" {
		t.Fatal(state, err)
	}
	b.cleanup.worker.Wait()
	stopped := b.CleanupStatus()
	if stopped.State != "stopped" || stopped.Removed <= 0 || stopped.Removed >= events {
		t.Fatal(stopped)
	}
	for i := range 32 {
		select {
		case m := <-feed.Messages():
			if m.Text != "real announcement "+strconv.Itoa(i) {
				t.Fatal(i, m)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	next := run(preview(events - stopped.Removed))
	if next.ID == active.ID {
		t.Fatal("cleanup identity reused")
	}
	if _, err := b.StopCleanup(active.ID); !errors.Is(err, history.ErrStaleCleanup) {
		t.Fatal(err)
	}
	b.cleanup.worker.Wait()
	done := b.CleanupStatus()
	if done.State != "done" || done.Total != done.Removed || done.Removed+stopped.Removed != events {
		t.Fatal(done)
	}
	preview(0)
	if len(feed.Messages()) > 0 || b.Ingestion().Failures != 0 || b.Ingestion().Interruptions != 0 {
		t.Fatal(b.Ingestion())
	}
}
