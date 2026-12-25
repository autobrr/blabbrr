package ircconn_test

import (
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
	"github.com/s0up4200/blabbrr/internal/sojutest"
)

func TestSayThroughSojuWithoutUpstreamLabels(t *testing.T) {
	server := startNetwork(t, simnet.Options{Lacks: []string{"message-tags", "labeled-response", "echo-message"}})
	server.Join("zeph", "#chat")
	address := sojutest.Start(t, sojutest.Newest, "db", server.Addr()).Address
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{
		Address: address, Nick: "silt", Account: sojutest.Username + "/" + sojutest.Network, AccountPassword: sojutest.Password, RequireSASL: true,
		Channels: []ircconn.Channel{{Name: "#chat"}},
	}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join through soju", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#chat"
	}))
	heard := hearing(t, server)
	start := time.Now()
	sent, err := session.Say(t.Context(), "#chat", "hello", ircconn.SayOptions{})
	took := time.Since(start)
	heard("the message through soju")
	server.Say("zeph", "#chat", "received")
	sink.waitFor(t, "a reply through soju", hasLine(func(line ircconn.Line) bool { return line.Nick == "zeph" && line.Text == "received" }))
	sink.mu.Lock()
	extra := ownTalk(sink.lines)
	sink.mu.Unlock()
	if err != nil || len(sent) != 1 || sent[0].Text != "hello" || took > 2*time.Second || len(extra) != 0 {
		t.Fatalf("send returned %+v (%v) after %v, extra copies: %+v", sent, err, took, extra)
	}
}
