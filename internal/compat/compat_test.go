package compat

import (
	"slices"
	"testing"
)

func TestTheMinimumVersionsAreReleases(t *testing.T) {
	if _, err := parse(source); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{
		"a missing minimum":    `{"minimumServerVersion":"1.0.0","features":[]}`,
		"a tag":                `{"minimumServerVersion":"v1.0.0","minimumClientVersion":"1.0.0","features":[]}`,
		"a nightly":            `{"minimumServerVersion":"1.0.0","minimumClientVersion":"1.0.1-nightly.20261218153000","features":[]}`,
		"a misspelled setting": `{"minimumServerVersion":"1.0.0","minimumClientVersion":"1.0.0","feature":["edits"]}`,
	} {
		if versions, err := parse([]byte(file)); err == nil {
			t.Errorf("%s was read as %+v", name, versions)
		}
	}
}

func TestOnlyAReleasedServerTurnsClientsAway(t *testing.T) {
	file := Versions{MinimumServer: "1.1.0", MinimumClient: "1.2.0", Features: []string{"edits"}}
	for version, minimum := range map[string]string{"1.4.0": "1.2.0", "1.4.1-nightly.20261218153000+8d548ba": "1.2.0", "dev": "0.0.0"} {
		if got := file.For(version); got.MinimumClient != minimum || !slices.Equal(got.Features, file.Features) {
			t.Errorf("a server built as %s says %+v, want the minimum client version %s", version, got, minimum)
		}
	}
}
