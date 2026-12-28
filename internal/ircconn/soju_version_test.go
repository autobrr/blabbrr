package ircconn

import (
	"errors"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOnlyALimitWithoutTimestampsMeansAnOldSoju(t *testing.T) {
	for name, test := range map[string]struct {
		support  map[string]string
		outdated bool
	}{
		"soju 0.5.2":                       {map[string]string{"CHATHISTORY": "1000"}, true},
		"soju 0.6.0":                       {map[string]string{"CHATHISTORY": "1000", "MSGREFTYPES": "timestamp"}, false},
		"more ways to name a message":      {map[string]string{"CHATHISTORY": "200", "MSGREFTYPES": "msgid,timestamp"}, false},
		"no timestamps":                    {map[string]string{"CHATHISTORY": "200", "MSGREFTYPES": "msgid"}, true},
		"no stored messages or no network": {map[string]string{"CASEMAPPING": "ascii"}, false},
	} {
		if got := outdatedSoju(test.support); got != test.outdated {
			t.Errorf("%s: outdated is %v", name, got)
		}
	}
}

func TestRealSojuTellsWhetherItIsTooOldBeforeAndAfterANetworkIsChosen(t *testing.T) {
	for _, soju := range []struct {
		version, store string
		outdated       bool
	}{
		{"v0.5.2", "fs", true}, {"v0.5.2", "memory", true},
		{"v0.6.0", "fs", false}, {"v0.6.0", "db", false}, {"v0.6.0", "memory", false},
		{"v0.8.2", "fs", false}, {"v0.8.2", "db", false}, {"v0.8.2", "memory", false},
		{"v0.11.1", "fs", false}, {"v0.11.1", "db", false}, {"v0.11.1", "memory", false},
	} {
		t.Run(soju.version+" "+soju.store, func(t *testing.T) {
			t.Parallel()
			server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
			if err != nil {
				t.Fatal(err)
			}
			behind := backlogtest.StartSoju(t, soju.version, soju.store, server.Addr(), backlogtest.SojuTalk{})
			login := BouncerLogin{Address: behind.Address, Username: "silt", Password: "disposable"}
			var wantErr error
			wantNetworks := 1
			if soju.outdated {
				wantErr, wantNetworks = ErrSojuOutdated, 0
			}
			if listed, err := ListBouncerNetworks(t.Context(), login); !errors.Is(err, wantErr) || len(listed) != wantNetworks {
				t.Errorf("listed %d networks, error %v, want %d and %v", len(listed), err, wantNetworks, wantErr)
			}
			login.AllowOutdated = true
			if listed, err := ListBouncerNetworks(t.Context(), login); err != nil || len(listed) != 1 {
				t.Errorf("with any version allowed, soju lists %+v: %v", listed, err)
			}
			control, err := OpenSojuControl(t.Context(), HistoryLogin{Address: behind.Address, Account: "silt/sim@blabbrr-move", Password: "disposable", Network: "sim", Nick: "silt"})
			if err != nil {
				t.Fatal(err)
			}
			defer control.Close()
			if control.Outdated() != soju.outdated || control.KeepsHistory() != (soju.store != "memory") {
				t.Errorf("bound to a network, soju is outdated: %v, and keeps messages: %v", control.Outdated(), control.KeepsHistory())
			}
		})
	}
}
