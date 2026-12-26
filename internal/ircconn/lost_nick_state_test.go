package ircconn

import "testing"

func TestLostNickCountsEachWantedNickApart(t *testing.T) {
	var lost lostNick
	for _, step := range []struct{ preferred, from, to, next string }{
		{"mira", "Guest1", "mira", "mira"},
		{"mira", "mira", "Guest2", "mira"},
		// The person picks another nick, which gets its own tries.
		{"silt", "Guest2", "silt", "silt"},
		{"silt", "silt", "Guest3", "silt"},
		{"silt", "silt", "Guest4", "Guest4"},
		{"Guest4", "Guest4", "Guest5", "Guest5"},
	} {
		if next := lost.renamed(step.preferred, step.from, step.to); next != step.next {
			t.Errorf("after %s became %s we prefer %s, want %s", step.from, step.to, next, step.next)
		}
	}
	if lost.wanted != "silt" || lost.given != "Guest5" {
		t.Errorf("remembers %s and %s, want silt and Guest5", lost.wanted, lost.given)
	}
}
