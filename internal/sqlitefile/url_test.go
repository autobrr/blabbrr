//go:build !windows

package sqlitefile

import (
	"path/filepath"
	"testing"
)

func TestURL(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/data/50% of #1?.db": "file:///data/50%25%20of%20%231%3F.db?mode=ro",
		"relative.db":         "file://" + filepath.ToSlash(folder) + "/relative.db?mode=ro",
	} {
		if got := URL(path, "mode=ro"); got != want {
			t.Errorf("URL(%q) = %q, want %q", path, got, want)
		}
	}
}
