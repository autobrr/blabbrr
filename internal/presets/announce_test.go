package presets

import (
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestAnnounceDetectionRequiresAnUnambiguousNetworkAndChannel(t *testing.T) {
	index := announceIndex([]Preset{
		{Name: "North", Address: "irc.EXAMPLE.invalid:6697", Announce: []string{"#Feed", "#overlap"}, Chat: []string{"#lounge"}},
		{Name: "South", Address: "irc.example.invalid", Announce: []string{"#OVERLAP"}},
		{Name: "West", Address: "irc.elsewhere.invalid:6667", Announce: []string{"#feed"}},
	})
	for where, want := range map[location]string{
		{"irc.example.invalid", "#feed"}:    "North",
		{"irc.elsewhere.invalid", "#feed"}:  "West",
		{"irc.example.invalid", "#overlap"}: "",
		{"irc.example.invalid", "#lounge"}:  "",
		{"irc.example.invalid", "feed"}:     "",
		{"other.invalid", "#feed"}:          "",
	} {
		if got := index[where]; got != want {
			t.Errorf("%+v classified as %q, want %q", where, got, want)
		}
	}
	catalog, err := All()
	if err != nil {
		t.Fatal(err)
	}
	var matches int
	for _, p := range catalog.Presets {
		for _, channel := range p.Announce {
			if !domain.IsChannelName(channel) {
				continue
			}
			source := AnnounceSource(strings.ToUpper(bareHost(p.Address))+".:6697", strings.ToLower(channel))
			if source != "" {
				matches++
				if source != p.Name {
					t.Fatalf("expected preset %q, got %q", p.Name, source)
				}
			}
		}
	}
	if matches == 0 {
		t.Fatal("none of the bundled autobrr definitions matched")
	}
}
