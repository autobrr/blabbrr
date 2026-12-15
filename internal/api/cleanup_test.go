package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestCleanupConfirmationOnlyAppliesToReviewedEvents(t *testing.T) {
	rig := startRig(t, Config{})
	rig.joinLounge(t)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	_, events, err := rig.chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	server := httptest.NewServer(rig.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "/api/")
	rig.irc.Join("willow", "#lounge")
	rig.irc.Say("zeph", "#lounge", "checkpoint")
	waitForLine(t, events, "checkpoint")
	rooms, err := rig.reader.Buffers(ctx)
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
		t.Fatal("missing channel")
	}
	const route = "storage/cleanup"
	client.expect("no chat removal", http.MethodPost, route+"/preview", `{"kinds":["message"]}`, http.StatusBadRequest)
	client.expect("no empty confirmation", http.MethodPut, route, "{}", http.StatusBadRequest)
	client.expect("no guessed confirmation", http.MethodPut, route, `{"confirmation":"invalid"}`, http.StatusConflict)
	preview := func(revision int) string {
		t.Helper()
		text := client.expect("review saved joins", http.MethodPost, route+"/preview", fmt.Sprintf(`{"kinds":["join"],"revision":%d,"buffer":%d}`, revision, lounge), http.StatusOK)
		var review bouncer.CleanupPreview
		if err := json.Unmarshal([]byte(text), &review); err != nil || review.Confirmation == "" || review.Total != 2 || review.ByKind["join"].Removing != 2 || review.ByKind["join"].Protected != 1 {
			t.Fatalf("%v %v", text, err)
		}
		return fmt.Sprintf(`{"confirmation":%q}`, review.Confirmation)
	}
	first := preview(0)
	client.expect("logging alone keeps rows", http.MethodPut, "storage/logging", `{"revision":0,"rule":{"quit":"skip"}}`, http.StatusOK)
	client.expect("changed since review", http.MethodPut, route, first, http.StatusConflict)
	confirmation := preview(1)
	rig.irc.Join("cedar", "#lounge")
	rig.irc.Say("zeph", "#lounge", "newer")
	waitForLine(t, events, "newer")
	running := client.expect("remove reviewed joins", http.MethodPut, route, confirmation, http.StatusOK)
	var progress bouncer.CleanupStatus
	if err := json.Unmarshal([]byte(running), &progress); err != nil || progress.State != "running" || progress.ID == "" || progress.Total != 2 {
		t.Fatalf("progress %s (%v)", running, err)
	}
	client.expect("repeated confirmation", http.MethodPut, route, confirmation, http.StatusConflict)
	for {
		select {
		case <-ctx.Done():
			t.Fatal("no timeline refresh")
		case ev := <-events.Events():
			if update, ok := ev.(domain.BufferChanged); ok && update.Buffer.ID == lounge && update.Buffer.ExpiredThrough > 0 {
				page, err := rig.reader.Page(ctx, lounge, history.Latest(), 50)
				if err != nil {
					t.Fatal(err)
				}
				var later, chat bool
				for _, m := range page.Messages {
					if m.Nick == "willow" && m.Kind == "join" {
						t.Fatal("previewed join survived")
					}
					if m.Nick == "cedar" && m.Kind == "join" {
						later = true
					}
					if m.Text == "checkpoint" {
						chat = true
					}
				}
				if !later || !chat {
					t.Fatal("lost later join or chat")
				}
				return
			}
		}
	}
}
