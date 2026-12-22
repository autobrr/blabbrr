package compat

import "testing"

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
