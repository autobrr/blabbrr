package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/history"
)

func TestDemoHistoryIsStandaloneAndRequiresANewDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "seed")
	const address = "127.0.0.1:16710"
	if err := createDemoHistory(t.Context(), dir, address, "silt", 51); err != nil {
		t.Fatal(err)
	}
	if err := createDemoHistory(t.Context(), dir, address, "other", 1); !errors.Is(err, os.ErrExist) {
		t.Fatalf("reused an existing directory: %v", err)
	}

	// Each simulator gets a private copy of the closed database and its demo key.
	copyDir := t.TempDir()
	root, err := os.OpenRoot(copyDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, file := range []string{databaseName, history.KeyFileName} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(t.Context(), filepath.Join(copyDir, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	networks, err := store.Networks(t.Context())
	if err != nil || len(networks) != 1 || networks[0].Config.Address != address || networks[0].Config.Nick != "silt" {
		t.Fatalf("unexpected simulator network in copy: %v", err)
	}
	secrets := networks[0].Config.Secrets
	if secrets.AccountPassword != demoAccountPass || secrets.InviteSecrets["irc_key"] != demoInviteKey {
		t.Fatal("the copied simulator cannot read its own login and invite key")
	}
	if head, err := store.Reader().Head(t.Context()); err != nil || head != 51 {
		t.Fatalf("got head %d, want all 51 messages: %v", head, err)
	}
}
