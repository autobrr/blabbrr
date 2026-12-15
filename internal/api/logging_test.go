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
	head, err := rig.reader.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rig.irc.Join("willow", "#lounge")
	rig.irc.Mode("zeph", "#lounge", "+v", "willow")
	rig.irc.Say("willow", "#lounge", "still here")
	waitForLine(t, events, "still here")
	members, err := rig.chat.Members(ctx, lounge)
	if err != nil || !slices.ContainsFunc(members, func(m domain.Member) bool { return m.Nick == "willow" && m.Role == domain.RoleVoice }) {
		t.Fatal(members, err)
	}
	rig.irc.Quit("willow", "quiet")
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
