package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestBudgetFlagsAndEnvironment(t *testing.T) {
	for _, option := range []settings{{StorageBudget: "-1"}, {StorageBudget: "too large"}, {StorageReserve: "12.4"}, {UploadBudget: "4294967296"}} {
		if _, err := option.spaceLimits(); err == nil {
			t.Fatalf("invalid limits were accepted: %+v", option)
		}
	}
	options := settings{StorageBudget: "0", UploadBudget: "8192", StorageReserve: "128"}
	got, err := options.spaceLimits()
	if err != nil || got != (capacity.Limits{Uploads: 8192 * megabyte, Reserve: 128 * megabyte}) {
		t.Fatalf("limits %+v %v", got, err)
	}
	t.Setenv("BLABBRR__STORAGE_BUDGET", "abc")
	root := rootCommand()
	root.SetArgs([]string{"serve", "--data-dir", t.TempDir(), "--listen", "invalid"})
	if err := root.ExecuteContext(t.Context()); err == nil || err.Error() != "--storage-budget must be a nonnegative whole number of MiB" {
		t.Fatalf("invalid environment %v", err)
	}
}

func TestHistoryStartsEvenWhenTheUploadFolderCannotOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "uploads")
	if err := os.WriteFile(path, []byte("leave me alone"), 0600); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("history opened")
	settings := settings{DataDir: dir, UploadLimit: "5"}
	err := run(t.Context(), settings, hooks{beforeStart: func(ctx context.Context, s *history.Store, _ zerolog.Logger) error {
		if _, err := s.Reader().Head(ctx); err != nil {
			return err
		}
		return stopped
	}})
	if !errors.Is(err, stopped) {
		t.Fatalf("uploads blocked IRC startup: %v", err)
	}
	if contents, err := os.ReadFile(path); err != nil || string(contents) != "leave me alone" {
		t.Fatalf("replaced unreadable uploads path: %q, %v", contents, err)
	}
}
