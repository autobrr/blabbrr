package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

func savedNetwork(t *testing.T, path, name string) *history.Store {
	t.Helper()
	store, err := history.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{})
	var group errgroup.Group
	group.Go(func() error { return chat.Run(ctx) })
	_, err = chat.AddNetwork(ctx, domain.NetworkConfig{Name: name, Nick: "ivy", Address: "127.0.0.1:1", Disabled: true})
	cancel()
	if err := errors.Join(err, group.Wait()); err != nil {
		t.Fatal(err)
	}
	return store
}

func startHistory(t *testing.T, dir string) ([]domain.Network, error) {
	t.Helper()
	done := errors.New("stop before connecting")
	var networks []domain.Network
	err := run(t.Context(), settings{DataDir: dir, UploadLimit: "0"}, hooks{
		beforeStart: func(ctx context.Context, s *history.Store, _ zerolog.Logger) error {
			var err error
			networks, err = s.Networks(ctx)
			if err != nil {
				return err
			}
			return done
		},
	})
	if !errors.Is(err, done) {
		return nil, err
	}
	return networks, nil
}

func TestServerRenamesHistoryWithCommittedWritesAfterCrash(t *testing.T) {
	const child = "BLABBRR__TEST_CRASH_LEGACY"
	if dir := os.Getenv(child); filepath.IsAbs(dir) && filepath.Base(dir) == "data #1" {
		savedNetwork(t, filepath.Join(dir, "snug.db"), "from WAL")
		os.Exit(73)
	}
	dir := filepath.Join(t.TempDir(), "data #1")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestServerRenamesHistoryWithCommittedWritesAfterCrash$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), child+"="+dir)
	if out, err := cmd.CombinedOutput(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 73 {
		t.Fatalf("create interrupted server: %v %s", err, out)
	}
	if info, err := os.Stat(filepath.Join(dir, "snug.db-wal")); err != nil || info.Size() == 0 {
		t.Fatalf("no pending writes in the fixture: %v", err)
	}
	for range 2 {
		networks, err := startHistory(t, dir)
		if err != nil || len(networks) != 1 || networks[0].Config.Name != "from WAL" {
			t.Fatalf("expected the committed network after startup: %d networks, %v", len(networks), err)
		}
		if _, err := os.Stat(filepath.Join(ownDir(t, dir), "blabbrr.db")); err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"", "-shm", "-wal"} {
			if _, err := os.Lstat(filepath.Join(dir, "snug.db"+suffix)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("old file left behind %q: %v", suffix, err)
			}
		}
	}
	if _, err := runBlabbrr(t, "", "storage", "verify", "--data-dir", dir); err != nil {
		t.Fatal(err)
	}
}

func TestServerLeavesAnOpenLegacyDatabaseInPlace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snug.db")
	store, err := history.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(t.Context())
	if _, err := startHistory(t, dir); !errors.Is(err, history.ErrInUse) {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blabbrr.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no new database: %v", err)
	}
}

func TestStorageRefusesAmbiguousDataDirectories(t *testing.T) {
	for _, files := range [][]string{
		{"snug.db", "blabbrr.db"}, {"snug.db", "blabbrr.db-wal"}, {"blabbrr.db", "snug.db-journal"},
		{"snug.db-shm"}, {"blabbrr.db-wal"}, {"snug.db"},
	} {
		t.Run(strings.Join(files, "+"), func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := startHistory(t, dir); err == nil {
				t.Fatal("started with conflicting or invalid data")
			}
			for _, args := range [][]string{{"storage", "inspect"}, {"storage", "verify"}, {"create-user", "--username", "ivy", "--password", "local fixture"}} {
				if _, err := runBlabbrr(t, "", append(args, "--data-dir", dir)...); err == nil {
					t.Fatalf("%s accepted conflicting or invalid data", args[0])
				}
			}
			for _, name := range files {
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != name {
					t.Fatalf("changed %q: %v", name, err)
				}
			}
			for _, name := range []string{"snug.db", "blabbrr.db"} {
				if _, err := os.Stat(filepath.Join(dir, name)); !slices.Contains(files, name) && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected %s: %v", name, err)
				}
			}
		})
	}
}

func TestServerRequiresAChoiceBetweenTwoValidDatabases(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"blabbrr.db", "snug.db"} {
		s := savedNetwork(t, filepath.Join(dir, name), name)
		if err := s.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := startHistory(t, dir); err == nil || !strings.Contains(err.Error(), "both blabbrr.db and snug.db") {
		t.Fatalf("ambiguous startup: %v", err)
	}
	if _, err := runBlabbrr(t, "", "storage", "backup", filepath.Join(t.TempDir(), "backup"), "--data-dir", dir); err == nil {
		t.Fatal("backed up one database without asking which to use")
	}
	saved := t.TempDir()
	if err := os.Rename(filepath.Join(dir, "blabbrr.db"), filepath.Join(saved, "blabbrr.db")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{dir: "snug.db", saved: "blabbrr.db"} {
		networks, err := startHistory(t, path)
		if err != nil || len(networks) != 1 || networks[0].Config.Name != want {
			t.Fatalf("lost the network from %s: %v", want, err)
		}
	}
}

func TestStorageUpgradeDoesNotFollowLinks(t *testing.T) {
	original, store := recoveryStore(t)
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"snug.db", "blabbrr.db", "blabbrr.db-wal"} {
		dir := t.TempDir()
		if err := os.Symlink(filepath.Join(original, "snug.db"), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := startHistory(t, dir); err == nil {
			t.Fatalf("used a linked %s", name)
		}
	}
}

func TestStorageRefusesLinkedJournalsBesideAnExistingDatabase(t *testing.T) {
	dir, store := recoveryStore(t)
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(target, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-shm", "-wal", "-journal"} {
		link := filepath.Join(dir, "snug.db"+suffix)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if db, err := findDatabase(dir); err == nil {
			if err := db.close(); err != nil {
				t.Fatal(err)
			}
			t.Errorf("selected a database with a linked %s", suffix)
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
}

func TestServerRenameNeverOverwritesAnInterveningDatabase(t *testing.T) {
	dir := t.TempDir()
	old, current := filepath.Join(dir, "snug.db"), filepath.Join(dir, "blabbrr.db")
	for _, path := range []string{old, current} {
		if err := os.WriteFile(path, []byte(filepath.Base(path)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := renameDatabase(old, current); err == nil {
		t.Fatal("overwrote the new database")
	}
	for _, path := range []string{old, current} {
		if got, err := os.ReadFile(path); err != nil || string(got) != filepath.Base(path) {
			t.Fatalf("changed %q: %v", path, err)
		}
	}
}

func TestServerLeavesACancelledUpgradeReadyToRetry(t *testing.T) {
	dir, store := recoveryStore(t)
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := startupDatabase(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel upgrade: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "snug.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := startHistory(t, dir); err != nil {
		t.Fatal(err)
	}
}
