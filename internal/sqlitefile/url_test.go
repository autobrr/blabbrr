//go:build !windows

package sqlitefile

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestURL(t *testing.T) {
	folder, err := os.MkdirTemp(t.TempDir(), "space % #")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := url.URL{Path: filepath.ToSlash(wd)}
	for path, want := range map[string]string{
		"/data/50% of #1?.db": "file:///data/50%25%20of%20%231%3F.db?mode=ro",
		"relative.db":         "file://" + dir.EscapedPath() + "/relative.db?mode=ro",
	} {
		if got := URL(path, "mode=ro"); got != want {
			t.Errorf("URL(%q) = %q, want %q", path, got, want)
		}
	}
}
