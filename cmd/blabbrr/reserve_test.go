//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/capacity"
)

func TestStorageCopiesLeaveTheDiskReserve(t *testing.T) {
	source, s := recoveryStore(t)
	if err := s.Close(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"backup", "compact"} {
		target := filepath.Join(t.TempDir(), "copy")
		_, err := runBlabbrr(t, "", "storage", action, "--data-dir", source, "--storage-reserve", "4294967295", target)
		if !errors.Is(err, capacity.ErrSpace) {
			t.Errorf("%s would run with no space left: %v", action, err)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Errorf("created %s without preflight", target)
		}
	}
}

func TestLoungeImportChecksFreeSpaceBeforeOpeningHistory(t *testing.T) {
	home, data := loungeHomeWith(t, "demo"), t.TempDir()
	_, err := runBlabbrr(t, "", "import-thelounge", "--data-dir", data, "--from", home, "--storage-reserve", "4294967295")
	if !errors.Is(err, capacity.ErrSpace) {
		t.Errorf("import used the storage reserve: %v", err)
	}
	users, err := os.ReadDir(filepath.Join(data, "users"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, user := range users {
		path := filepath.Join(data, "users", user.Name(), "blabbrr.db")
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("import created %s before checking free space: %v", path, err)
		}
	}
}
