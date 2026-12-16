package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestTheKeyCommandsRotateBackUpAndRestoreWithAKeyOutsideTheData(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	key := filepath.Join(t.TempDir(), "mounted.key")
	database := filepath.Join(data, "blabbrr.db")
	run := func(args ...string) (string, error) {
		return runBlabbrr(t, "", append(args, "--data-dir", data, "--encryption-key-file", key)...)
	}
	if _, err := history.OpenWith(ctx, database, history.Options{KeyFile: key}); err == nil {
		t.Fatal("the store created the named key file by itself")
	}
	printed, err := run("encryption", "generate-key")
	if err != nil || !strings.HasPrefix(printed, "# key ") || len(strings.Fields(printed)) != 4 {
		t.Fatalf("generate-key printed %q %v, want one key under a comment with its id", printed, err)
	}
	if out, err := run("encryption", "generate-key", "--output", key); err != nil || !strings.Contains(out, key) {
		t.Fatalf("generate-key --output said %q %v", out, err)
	}
	if out, err := run("encryption", "generate-key", "--output", key); err == nil {
		t.Fatalf("a second generate-key replaced the key file: %q", out)
	}
	store, err := history.OpenWith(ctx, database, history.Options{KeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.KeepPushKeys(ctx, domain.PushKeys{Private: "disposable-signing", Public: "public"}); err != nil {
		t.Fatal(err)
	}
	if out, err := run("encryption", "rotate-key"); err == nil {
		t.Fatalf("rotate-key ran against a running server: %q", out)
	}
	if keys := keyLines(t, key); len(keys) != 1 {
		t.Fatalf("a refused rotation left %d keys in the file, want the one key", len(keys))
	}
	if err := store.Close(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, history.KeyFileName)); !os.IsNotExist(err) {
		t.Fatalf("a key appeared in the data folder beside the named key file (%v)", err)
	}

	backup := filepath.Join(t.TempDir(), "backup")
	out, err := run("storage", "backup", backup)
	if err != nil || !strings.Contains(out, "is not part of the copy") {
		t.Fatalf("storage backup said %q %v, want a note that the key stays behind", out, err)
	}
	if entries, err := os.ReadDir(backup); err != nil || len(entries) != 1 || entries[0].Name() != "blabbrr.db" {
		t.Fatalf("the backup holds %v (%v), want the database alone", entries, err)
	}

	out, err = run("encryption", "rotate-key")
	if err != nil || !strings.Contains(out, "re-encrypted 1 credentials") || !strings.Contains(out, "unused by this database") || !strings.Contains(out, "every database") {
		t.Fatalf("rotate-key said %q %v", out, err)
	}
	if out, err := run("encryption", "check"); err != nil || !strings.Contains(out, "seals 1 credentials and is in the key file") {
		t.Fatalf("check said %q %v", out, err)
	}
	if out, err := runBlabbrr(t, "", "encryption", "check", "--data-dir", backup, "--encryption-key-file", key); err != nil || !strings.Contains(out, "Every credential opens") {
		t.Fatalf("checking the backup from before the rotation said %q %v, want the earlier key still in the file", out, err)
	}

	keys := keyLines(t, key)
	if len(keys) != 2 {
		t.Fatalf("the key file has %d keys, want the new key above the earlier one", len(keys))
	}
	newest := filepath.Join(t.TempDir(), "newest.key")
	if err := os.WriteFile(newest, []byte(keys[0]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runBlabbrr(t, "", "encryption", "check", "--data-dir", backup, "--encryption-key-file", newest); err == nil || !strings.Contains(out, "MISSING from the key file") || !strings.Contains(out, "Could not decrypt the push signing key") {
		t.Fatalf("checking the backup without its key said %q %v, want the unreadable value named", out, err)
	}
	if out, err := runBlabbrr(t, "", "encryption", "rotate-key", "--data-dir", backup, "--encryption-key-file", newest); err == nil || !strings.Contains(err.Error(), "unreadable") || strings.Contains(out, "Added key") {
		t.Fatalf("rotating with an incomplete key file returned %v, want a refusal before writing", err)
	}
	if got := keyLines(t, newest); len(got) != 1 || got[0] != keys[0] {
		t.Fatal("a refused rotation changed the key file")
	}
	if out, err := runBlabbrr(t, "", "encryption", "check", "--data-dir", data, "--encryption-key-file", newest); err != nil {
		t.Fatalf("checking the rotated database with the new key alone said %q %v", out, err)
	}
	restored, err := history.OpenWith(ctx, filepath.Join(backup, "blabbrr.db"), history.Options{KeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	if report := restored.Credentials(); report.Resealed != 1 || len(report.Unreadable) != 0 {
		t.Fatalf("starting the backup with both keys re-encrypted %d values and left %v unreadable, want its one value moved to the first key", report.Resealed, report.Unreadable)
	}
	if err := restored.Close(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	if out, err := runBlabbrr(t, "", "encryption", "check", "--data-dir", backup, "--encryption-key-file", newest); err != nil {
		t.Fatalf("after a start with both keys the backup said %q %v, want the new key to open it", out, err)
	}
}

func TestStorageCopiesLeaveTheKeyOutEvenWhenItIsInUploads(t *testing.T) {
	dir, store := recoveryStore(t)
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	uploads := filepath.Join(dir, "uploads")
	if err := os.Mkdir(uploads, 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(uploads, "mounted.key")
	if err := os.Rename(filepath.Join(dir, history.KeyFileName), key); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"backup", "compact"} {
		target := filepath.Join(t.TempDir(), "copy")
		_, err := runBlabbrr(t, "", "storage", action, target, "--data-dir", dir, "--encryption-key-file", key)
		if err == nil || !strings.Contains(err.Error(), "key") {
			t.Errorf("%s must stop when the configured key is in uploads, got %v", action, err)
		}
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s published a copy with the key file", action)
		}
	}
}

func keyLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			keys = append(keys, line)
		}
	}
	return keys
}
