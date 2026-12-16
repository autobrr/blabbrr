//go:build linux || darwin

package encryption

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishingWithoutHardLinksNeverReplacesAKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "current.key")
	for i, value := range []string{"original", "other"} {
		tmp := filepath.Join(dir, "temporary")
		if err := os.WriteFile(tmp, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
		err := renameNew(tmp, path)
		if (i == 0 && err != nil) || (i == 1 && !errors.Is(err, fs.ErrExist)) {
			t.Fatalf("exclusive publication %d returned %v", i+1, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal("the second creator replaced the first key")
	}
}
