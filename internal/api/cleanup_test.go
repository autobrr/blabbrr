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

func TestDeletingAConversationDropsItFromEveryDevice(t *testing.T) {
	rig := startRig(t, Config{})
	rig.joinLounge(t)
	ctx := t.Context()
	_, events, err := rig.chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	server := httptest.NewServer(rig.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "/api/")
	stream := openStream(t, server, "")
	stream.next(t, "snapshot")
	rig.irc.Say("zeph", "#lounge", "soon gone")
	waitForLine(t, events, "soon gone")
	rooms, err := rig.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var lounge, status domain.BufferID
	var network domain.NetworkID
	for _, room := range rooms {
		switch room.Kind {
		case domain.BufferChannel:
			lounge, network = room.ID, room.Network
		case domain.BufferServer:
			status = room.ID
		case domain.BufferQuery:
		}
	}
	size := client.expect("count the messages", http.MethodGet, fmt.Sprintf("buffers/%d/deletion", lounge), "", http.StatusOK)
	var counted struct {
		Messages int64 `json:"messages"`
	}
	if err := json.Unmarshal([]byte(size), &counted); err != nil || counted.Messages < 1 {
		t.Fatal(size, err)
	}
	client.expect("no unknown conversation", http.MethodGet, "buffers/9999/deletion", "", http.StatusNotFound)
	client.expect("no server conversation", http.MethodDelete, fmt.Sprintf("buffers/%d", status), "", http.StatusBadRequest)
	client.expect("delete the channel", http.MethodDelete, fmt.Sprintf("buffers/%d", lounge), "", http.StatusNoContent)
	removed := stream.next(t, "buffer-removed")
	if removed.data != fmt.Sprintf(`{"id":%d,"network":%d}`, lounge, network) {
		t.Fatal(removed.data)
	}
	client.expect("no history", http.MethodGet, fmt.Sprintf("buffers/%d/messages", lounge), "", http.StatusNotFound)
	client.expect("no second delete", http.MethodDelete, fmt.Sprintf("buffers/%d", lounge), "", http.StatusNotFound)
	hits := client.expect("no search hit", http.MethodGet, "search?q=soon", "", http.StatusOK)
	if strings.Contains(hits, "soon gone") {
		t.Fatal(hits)
	}
}
