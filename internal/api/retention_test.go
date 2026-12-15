package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestRetentionRequiresConfirmationAndOnlyInvalidatesTheAffectedConversation(t *testing.T) {
	rig := startRig(t, Config{})
	rig.joinLounge(t)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	_, events, err := rig.chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	for i := range 5 {
		rig.irc.Say("zeph", "#lounge", fmt.Sprintf("fixture %d", i))
	}
	waitForLine(t, events, "fixture 4")
	server := httptest.NewServer(rig.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "/api/")
	read := func(body string) history.Storage {
		t.Helper()
		var info history.Storage
		if err := json.Unmarshal([]byte(body), &info); err != nil {
			t.Fatal(err)
		}
		return info
	}
	reply := client.expect("initial policies", http.MethodGet, "storage", "", http.StatusOK)
	initial := read(reply)
	var health struct {
		Ingestion *bouncer.Ingestion `json:"ingestion"`
	}
	if err := json.Unmarshal([]byte(reply), &health); err != nil || health.Ingestion == nil || health.Ingestion.Failures != 0 || health.Ingestion.Interruptions != 0 {
		t.Fatalf("missing health counters: %+v %v", health, err)
	}
	var channel domain.BufferID
	for _, room := range initial.Rooms {
		if room.Name == "#lounge" {
			channel = room.ID
		}
	}
	if channel == 0 || initial.Revision != 0 {
		t.Fatalf("expected fresh channel %+v", initial)
	}
	changed := read(client.expect("mark as announce", http.MethodPut, fmt.Sprintf("buffers/%d/type", channel), `{"type":"announce"}`, http.StatusOK))
	for _, room := range changed.Rooms {
		if room.ID == channel && (room.Type != "announce" || room.Rule != nil || !room.Effective.Forever()) {
			t.Fatalf("channel settings changed retention %+v", room)
		}
	}
	input := fmt.Sprintf(`{"buffer":%d,"rule":{"count":2}}`, channel)
	preview := func() string {
		t.Helper()
		raw := client.expect("review impact", http.MethodPost, "storage/preview", input, http.StatusOK)
		var impact bouncer.RetentionPreview
		if err := json.Unmarshal([]byte(raw), &impact); err != nil || len(impact.Rooms) != 1 || impact.Rooms[0].Expiring < 3 || impact.Confirmation == "" {
			t.Fatalf("unexpected preview %q (%v)", raw, err)
		}
		return fmt.Sprintf(`{"confirmation":%q}`, impact.Confirmation)
	}
	first, second := preview(), preview()
	client.expect("no preview", http.MethodPut, "storage/retention", `{"confirmation":"absent"}`, http.StatusConflict)
	confirmed := client.expect("confirm", http.MethodPut, "storage/retention", first, http.StatusOK)
	if strings.Contains(confirmed, "confirmation") || read(confirmed).Revision != 1 {
		t.Fatalf("unexpected confirmation %q", confirmed)
	}
	client.expect("already used", http.MethodPut, "storage/retention", first, http.StatusConflict)
	client.expect("stale policy", http.MethodPut, "storage/retention", second, http.StatusConflict)
	finished := make(chan error, 1)
	go func() {
		err := rig.chat.Maintain(ctx)
		select {
		case finished <- err:
		default:
		}
	}()
	defer func() {
		cancel()
		if err := <-finished; err != nil {
			t.Error(err)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("no expiry notification")
		case event := <-events.Events():
			if update, ok := event.(domain.BufferChanged); ok && update.Buffer.HistoryVersion != 0 {
				if update.Buffer.ID != channel {
					t.Fatalf("invalidated the wrong buffer %+v", update)
				}
				result, err := rig.reader.Search(ctx, history.SearchRequest{Text: "fixture", Limit: 10})
				if err != nil || len(result.Hits) != 2 || result.Hits[0].Text != "fixture 4" || result.Hits[1].Text != "fixture 3" {
					t.Fatalf("unexpected survivors %+v (%v)", result, err)
				}
				messages := fmt.Sprintf("buffers/%d/messages?limit=2&around=", channel)
				expired := fmt.Sprint(update.Buffer.ExpiredThrough)
				client.expect("expired link", http.MethodGet, messages+expired, "", http.StatusNotFound)
				for _, marker := range []domain.MessageID{0, update.Buffer.ExpiredThrough} {
					body := client.expect("unread boundary", http.MethodGet, messages+fmt.Sprint(marker)+"&unread=1", "", http.StatusOK)
					var page history.Page
					if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Messages) == 0 || !page.HasNewer {
						t.Fatalf("unread page at %d: %s (%v)", marker, body, err)
					}
					if marker == 0 && page.HasOlder || marker != 0 && page.Messages[len(page.Messages)-1].Text != "fixture 3" {
						t.Fatalf("missed unread boundary at %d: %s", marker, body)
					}
				}
				return
			}
		}
	}
}
