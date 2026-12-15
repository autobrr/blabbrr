package ircconn_test

import (
	"reflect"
	"testing"

	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestDiscoveringChannelsAsksAboutOneNetworkAndKeepsPartialResults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replies  []string
		want     []ircconn.BouncerChannel
		complete bool
	}{
		{"regular", []string{"#a [joined]", "#b [parted, detached]", "#c [joined, detached]", "&d [disconnected]", "#e [parted]"}, []ircconn.BouncerChannel{
			{Name: "#a", State: "joined"}, {Name: "#b", State: "parted", Detached: true}, {Name: "#c", State: "joined", Detached: true}, {Name: "&d", State: "disconnected"}, {Name: "#e", State: "parted"},
		}, true},
		{"empty", []string{"No channel configured."}, nil, true},
		{"partial", []string{"#kept [parted]", "#a [unknown]", "not-a-channel [joined]", "#a,#b [joined]", "#space chat [joined]"}, []ircconn.BouncerChannel{{Name: "#kept", State: "parted"}}, false},
		{"silent", nil, nil, false},
		{"inconsistent", []string{"#Room [joined]", "#room [parted]"}, []ircconn.BouncerChannel{{Name: "#Room", State: "unknown"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := startNetwork(t, simnet.Options{
				Accounts: map[string]string{"reader": "fixture"},
				Upstreams: []simnet.Upstream{
					{Name: "other", Host: "other.test", Channels: []string{"#other [joined]"}},
					{Name: "friends \"two\"", Host: "friends.test", TLS: true, Username: "reader42", Realname: "My Name", Channels: tc.replies},
				},
			})
			networks, err := ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: server.Addr(), Username: "reader", Password: "fixture", ChannelNetwork: "2"})
			if err != nil {
				t.Fatal(err)
			}
			if len(networks) != 2 || networks[0].ID != "2" || networks[0].Username != "reader42" || networks[0].Realname != "My Name" || networks[1].Channels != nil {
				t.Fatalf("listed %+v", networks)
			}
			got := networks[0].Channels
			if got == nil || got.Complete != tc.complete || !reflect.DeepEqual(got.Rooms, tc.want) {
				t.Fatalf("discovered %+v, want %+v complete %t", got, tc.want, tc.complete)
			}
		})
	}
}
