package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestEventLoggingKeepsMembersCurrent(t *testing.T) {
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
	var lounge domain.BufferID
	rooms, err := rig.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range rooms {
		if room.Name == "#lounge" {
			lounge = room.ID
		}
	}
	if lounge == 0 {
		t.Fatal(rooms)
	}
	change := fmt.Sprintf(`{"buffer":%d,"revision":0,"rule":{"join":"skip","part":"skip","mode":"skip","quit":"skip"}}`, lounge)
	client.expect("unknown kind", http.MethodPut, "storage/logging", `{"rule":{"action":"skip"}}`, http.StatusBadRequest)
	reply := client.expect("skip activity", http.MethodPut, "storage/logging", change, http.StatusOK)
	var current history.Storage
	if err := json.Unmarshal([]byte(reply), &current); err != nil || current.Logging.Revision != 1 || current.Logging.Rooms[lounge]["join"] != "skip" {
		t.Fatalf("save failed %v, %s", err, reply)
	}
	client.expect("stale logging", http.MethodPut, "storage/logging", change, http.StatusConflict)
	stream := openStream(t, server, "")
	stream.next(t, "snapshot")
	rig.irc.Say("zeph", "#lounge", "ready for changes")
	stream.lineIDs(t, "ready for changes")
	wantChange := func(added, removed string) {
		t.Helper()
		event := stream.next(t, "members")
		var change struct {
			Buffer  domain.BufferID `json:"buffer"`
			Added   string          `json:"added"`
			Removed string          `json:"removed"`
		}
		if err := json.Unmarshal([]byte(event.data), &change); err != nil || change.Buffer != lounge || change.Added != added || change.Removed != removed {
			t.Fatalf("want +%s -%s in %d, got %s (%v)", added, removed, lounge, event.data, err)
		}
	}
	head, err := rig.reader.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rig.irc.Join("willow", "#lounge")
	wantChange("willow", "")
	rig.irc.Mode("zeph", "#lounge", "+v", "willow")
	wantChange("", "")
	rig.irc.Say("willow", "#lounge", "still here")
	waitForLine(t, events, "still here")
	members, err := rig.chat.Members(ctx, lounge)
	if err != nil || !slices.ContainsFunc(members, func(m domain.Member) bool { return m.Nick == "willow" && m.Role == domain.RoleVoice }) {
		t.Fatal(members, err)
	}
	rig.irc.Quit("willow", "quiet")
	wantChange("", "willow")
	rig.irc.Say("zeph", "#lounge", "after quit")
	waitForLine(t, events, "after quit")
	members, err = rig.chat.Members(ctx, lounge)
	if err != nil || slices.ContainsFunc(members, func(m domain.Member) bool { return m.Nick == "willow" }) {
		t.Fatal(members, err)
	}
	page, err := rig.reader.Page(ctx, lounge, history.After(head), 100)
	if err != nil || len(page.Messages) != 2 || page.Messages[0].Text != "still here" || page.Messages[1].Text != "after quit" {
		t.Fatal(page.Messages, err)
	}
}

func TestHistoryCarriesOnlyNamesFromThisPageAndChannel(t *testing.T) {
	rig := startRig(t, Config{})
	rig.joinLounge(t)
	server := httptest.NewServer(rig.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "/api/")
	snapshot, events, err := rig.chat.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	var lounge domain.BufferID
	for _, room := range snapshot.Buffers {
		if room.Name == "#lounge" {
			lounge = room.ID
		}
	}
	rig.irc.Join("Maple", "#lounge")
	rig.irc.Join("Cedar", "#lounge")
	rig.irc.Say("zeph", "#lounge", "Cedar was here")
	const text = "thanks [MAPLE], maple and reader! not Cedarwood"
	rig.irc.Say("zeph", "#lounge", text)
	waitForLine(t, events, text)
	read := func(want ...string) {
		t.Helper()
		body := client.expect("read channel", http.MethodGet, fmt.Sprintf("buffers/%d/messages?limit=1", lounge), "", http.StatusOK)
		var page struct {
			Names []string `json:"nicks"`
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil || !slices.Equal(page.Names, want) {
			t.Fatalf("want %v, got %s (%v)", want, body, err)
		}
	}
	read("Maple", "reader")
	rig.irc.Part("Maple", "#lounge", "gone")
	rig.irc.Say("zeph", "#lounge", text)
	waitForLine(t, events, text)
	read("reader")
}
