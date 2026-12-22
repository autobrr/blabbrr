package compat

import (
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"regexp"
)

//go:embed compat.json
var source []byte

type Versions struct {
	MinimumServer string   `json:"minimumServerVersion"`
	MinimumClient string   `json:"minimumClientVersion"`
	Features      []string `json:"features"`
}

var release = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

func Read() Versions {
	versions, err := parse(source)
	if err != nil {
		panic(err)
	}
	return versions
}

func parse(file []byte) (Versions, error) {
	var versions Versions
	if err := json.Unmarshal(file, &versions, json.RejectUnknownMembers(true)); err != nil {
		return Versions{}, fmt.Errorf("read compat.json: %w", err)
	}
	for name, version := range map[string]string{"minimumServerVersion": versions.MinimumServer, "minimumClientVersion": versions.MinimumClient} {
		if !release.MatchString(version) {
			return Versions{}, fmt.Errorf("compat.json: %s is %q, want a release such as 1.2.0", name, version)
		}
	}
	return versions, nil
}
