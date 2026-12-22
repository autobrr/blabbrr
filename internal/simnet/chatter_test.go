package simnet

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestChurnKeepsDemoRoles(t *testing.T) {
	server, err := Listen(t.Context(), "127.0.0.1:0", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, nick := range regulars {
		server.Join(nick, LoungeChannel)
	}
	for _, role := range demoRoles {
		server.Mode("ChanServ", role.channel, role.change, role.nick)
	}
	corpus := NewCorpus(1)
	for range 1024 {
		churn(server, corpus)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	room := server.channelLocked(LoungeChannel)
	if len(room.members) == len(regulars) {
		t.Error("no ordinary members left during churn")
	}
	for _, role := range demoRoles {
		if role.channel == LoungeChannel && room.roles[domain.Fold(role.nick)] == "" {
			t.Errorf("%s lost %s in %s", role.nick, role.change, role.channel)
		}
	}
}

func TestAStillDemoLeavesTheChannelToYou(t *testing.T) {
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for _, still := range []bool{true, false} {
		server, err := Listen(t.Context(), "127.0.0.1:0", Options{})
		if err != nil {
			t.Fatal(err)
		}
		RunChatter(stopped, server, NewCorpus(1), ChatterOptions{UserNick: "silt", HoldNick: time.Hour, Still: still})
		members := server.Members(LoungeChannel)
		if !slices.Contains(members, regulars[0]) || !slices.Contains(members, BridgeBot) {
			t.Errorf("still %t: %s holds %v, want the regulars and the relay in it", still, LoungeChannel, members)
		}
		server.mu.Lock()
		answering := server.heard != nil
		for _, role := range demoRoles {
			if server.channelLocked(role.channel).roles[domain.Fold(role.nick)] == "" {
				t.Errorf("still %t: %s has no %s in %s", still, role.nick, role.change, role.channel)
			}
		}
		server.mu.Unlock()
		if answering == still || slices.Contains(members, "silt") == still {
			t.Errorf("still %t: answering %t and your nick held %t, want members that answer you and hold your nick only when the demo is not still", still, answering, slices.Contains(members, "silt"))
		}
	}
}
