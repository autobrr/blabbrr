//go:build !windows

package history

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func TestBulkImportKeepsTheGroup(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	other := slices.IndexFunc(groups, func(group int) bool { return group != os.Getegid() })
	if other < 0 {
		t.Skip("this user has only one group")
	}
	path := filepath.Join(t.TempDir(), "history.db")
	if err := bulkImport(t.Context(), path, "first", 10, 10, BulkOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, -1, groups[other]); err != nil {
		t.Fatal(err)
	}
	if err := bulkImport(t.Context(), path, "second", 10, 10, BulkOptions{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if owner := info.Sys().(*syscall.Stat_t); int(owner.Gid) != groups[other] {
		t.Fatalf("group %d became %d", groups[other], owner.Gid)
	}
}
