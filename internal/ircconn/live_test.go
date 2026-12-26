package ircconn_test

import (
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAnnounceFeedKeepsOnlyLiveChannelPayloads(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("feedbot", "#feed")
	_, sink := startSession(t, server, ircconn.Config{
		Nick: "silt", Channels: []ircconn.Channel{{Name: "#feed"}}, Live: true,
	})
	sink.waitFor(t, "membership", hasLine(func(l ircconn.Line) bool {
		return l.Self && l.Kind == domain.KindJoin && l.Joined != nil
	}))
	const raw = "\x0307release\x0f  keeps spacing "
	before := time.Now()
	server.Say("feedbot", "#feed", raw)
	server.Say("feedbot", "@#feed", "ops only")
	server.Say("feedbot", "+#feed", "voiced only")
	server.Say("feedbot", "silt", "private")
	server.Say("feedbot", "#feed", "\x01ACTION nods\x01")
	server.Notice("feedbot", "#feed", "notice")
	server.SayTagged("feedbot", "#feed", "backfill", map[string]string{"batch": "history"})
	server.Say("silt", "#feed", "echo")
	server.Say("feedbot", "#feed", "end")
	sink.waitFor(t, "end of sequence", hasLine(func(l ircconn.Line) bool { return l.Text == "end" }))
	var bodies []string
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, line := range sink.lines {
		if line.LiveText == "" {
			continue
		}
		if line.Received.Before(before) || line.Target != "#feed" || line.Nick != "feedbot" || line.Kind != domain.KindMessage {
			t.Fatalf("unexpected live line: %+v", line)
		}
		if line.LiveText == raw && (line.Text != "release  keeps spacing " || len(line.Style) == 0) {
			t.Fatalf("lost chat formatting: %+v", line)
		}
		bodies = append(bodies, line.LiveText)
	}
	if len(bodies) != 2 || bodies[0] != raw || bodies[1] != "end" {
		t.Fatalf("got %q", bodies)
	}
}
