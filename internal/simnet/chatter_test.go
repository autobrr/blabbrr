package simnet

import (
	"testing"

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
