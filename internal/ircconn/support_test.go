package ircconn

import (
	"slices"
	"testing"
)

func TestISupportKeepsEveryTokenInOrderAndFollowsLaterChanges(t *testing.T) {
	var tokens isupport
	tokens.apply([]string{"CASEMAPPING=ascii", "CHANTYPES=#&", "WHOX", "NETWORK=Old"})
	tokens.apply([]string{"NETWORK=New", "-WHOX", "MONITOR=100"})
	want := []string{"CASEMAPPING=ascii", "CHANTYPES=#&", "NETWORK=New", "MONITOR=100"}
	if got := tokens.tokens(); !slices.Equal(got, want) {
		t.Fatalf("tokens = %q, want %q", got, want)
	}
	tokens.apply([]string{"WHOX"})
	if got := tokens.tokens(); got[len(got)-1] != "WHOX" {
		t.Fatalf("a token the server offers again goes last, got %q", got)
	}
}

func TestChannelModesFollowChangesAndLeaveListsAndRanksOut(t *testing.T) {
	var support isupport
	support.apply([]string{"CHANMODES=beI,kf,l,imnpst", "PREFIX=(qaohv)~&@%+"})
	kinds := support.modeKinds()
	var modes channelModes
	modes = modes.apply("#Chat", kinds, "+ntk", []string{"sekrit"}, true)
	steps := []struct {
		changes string
		args    []string
		want    string
		params  []string
	}{
		{"+lb-n", []string{"10", "*!*@spam"}, "+klt", []string{"sekrit", "10"}},
		{"+o-v+s", []string{"zeph", "bitowl"}, "+klst", []string{"sekrit", "10"}},
		{"-k+f-l", []string{"*", "#overflow"}, "+fst", []string{"#overflow"}},
		{"-I+e", []string{"*!*@a", "*!*@b"}, "+fst", []string{"#overflow"}},
	}
	for _, step := range steps {
		modes = modes.apply("#chat", kinds, step.changes, step.args, false)
		got, params, known := modes.describe("#CHAT")
		if !known || got != step.want || !slices.Equal(params, step.params) {
			t.Fatalf("after %s %q the modes are %q %q (%v), want %q %q", step.changes, step.args, got, params, known, step.want, step.params)
		}
	}
	modes = modes.apply("#chat", kinds, "+m", nil, true)
	if got, params, _ := modes.describe("#chat"); got != "+m" || len(params) != 0 {
		t.Fatalf("a fresh RPL_CHANNELMODEIS replaces the modes, got %q %q", got, params)
	}
	if _, _, known := modes.describe("#elsewhere"); known {
		t.Fatal("a channel without a MODE answer has unknown modes")
	}
}
