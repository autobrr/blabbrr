package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/history"
)

func recoveryStore(t *testing.T) (string, *history.Store) {
	t.Helper()
	dir := t.TempDir()
	ctx := t.Context()
	path := filepath.Join(dir, "snug.db")
	s, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	return dir, s
}

func TestStorageReportsProgressWhileServing(t *testing.T) {
	dir, s := recoveryStore(t)
	defer func() {
		if err := s.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	if err := os.WriteFile(filepath.Join(dir, "uploads"), []byte("no directory walk"), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := runBlabbrr(t, "", "storage", "progress", "--data-dir", dir)
	if err != nil || !strings.Contains(output, "Compression indexes: not prepared") || !strings.Contains(output, "Compressed blocks: 0") {
		t.Fatalf("progress %q: %v", output, err)
	}
}

func TestStorageBackupIsPrivateAndIncludesUploads(t *testing.T) {
	dir, s := recoveryStore(t)
	ctx := t.Context()
	dst := filepath.Join(t.TempDir(), "copy ?#1")
	upload := filepath.Join("uploads", "test-token", "hello.txt")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, upload)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, upload), []byte("private file"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(command string, args ...string) (string, error) {
		return runBlabbrr(t, "", append([]string{"storage", command, "--data-dir", dir}, args...)...)
	}
	inspect, err := run("inspect")
	if err != nil || !strings.Contains(inspect, "Search indexes") || !strings.Contains(inspect, "Uploads") || !strings.Contains(inspect, "Compression indexes") || strings.Contains(inspect, "private") {
		t.Fatalf("inspect %q %v", inspect, err)
	}
	if _, err := run("backup", dst); err == nil {
		t.Fatal("backed up an active store")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("incomplete backup: %v", err)
	}
	if err := s.Close(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	if _, err := run("backup", dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "snug.db")); err != nil {
		t.Fatalf("backup moved the source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blabbrr.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup published in the source directory: %v", err)
	}
	if _, err := run("backup", dst); err == nil {
		t.Fatal("overwrote a backup")
	}
	if _, err := runBlabbrr(t, "", "storage", "verify", "--data-dir", dst); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "blabbrr.db", upload} {
		info, err := os.Stat(filepath.Join(dst, name))
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("private copy of %q: %v %v", name, info, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dst, upload))
	if err != nil || string(data) != "private file" {
		t.Fatalf("restored file: %q %v", data, err)
	}
}

func TestStorageRecoveryRefusesEmptyAndPartialCopies(t *testing.T) {
	dir := t.TempDir()
	for _, action := range []string{"inspect", "verify", "backup"} {
		args := []string{"storage", action, "--data-dir", dir}
		if action == "backup" {
			args = append(args, filepath.Join(t.TempDir(), "copy"))
		}
		if _, err := runBlabbrr(t, "", args...); err == nil {
			t.Fatalf("%s created an empty database", action)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "blabbrr.db")); !os.IsNotExist(err) {
		t.Fatalf("expected no database: %v", err)
	}
	source, s := recoveryStore(t)
	if err := s.Close(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(source, "uploads"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(source, "snug.db"), filepath.Join(source, "uploads", "outside")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "backup")
	for _, dst := range []string{target, filepath.Join(source, "uploads", "nested")} {
		if _, err := runBlabbrr(t, "", "storage", "backup", "--data-dir", source, dst); err == nil {
			t.Fatalf("copied to %s", dst)
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Fatalf("partial copy at %s: %v", dst, err)
		}
	}
}

func TestCompactRequiresNewDestinationAndLeavesSourceIntact(t *testing.T) {
	dir, s := recoveryStore(t)
	dst := filepath.Join(t.TempDir(), "compressed")
	run := func(args ...string) (string, error) {
		return runBlabbrr(t, "", append([]string{"storage", "compact", dst, "--data-dir", dir}, args...)...)
	}
	if _, err := run(); err == nil {
		t.Fatal("compressed an open database")
	}
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "snug.db")
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--days=0"}, {"--recent=-1"}, {"--recent=20000000"}} {
		if _, err := run(args...); err == nil {
			t.Fatal("invalid setting accepted")
		}
	}
	help, err := runBlabbrr(t, "", "storage", "compact", "--help")
	if err != nil || !strings.Contains(help, "uncompressed source") {
		t.Errorf("compact help: %s %v", help, err)
	}
	text, err := run("--all", "--days=14", "--recent=20")
	if err != nil || !strings.Contains(text, "Compressed 0 messages") || !strings.Contains(text, "uncompressed source") {
		t.Fatalf("copy %s: %v", text, err)
	}
	if _, err := run(); err == nil {
		t.Fatal("overwrote a copy")
	}
	if _, err := runBlabbrr(t, "", "storage", "verify", "--data-dir", dst); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(source)
	if err != nil || !slices.Equal(before, after) {
		t.Fatalf("changed the original: %v", err)
	}
}

func TestBackupDoesNotPublishOrReplaceAnUnfinishedDirectory(t *testing.T) {
	for _, scenario := range []string{"interrupted", "claimed", "complete"} {
		t.Run(scenario, func(t *testing.T) {
			dir, store := recoveryStore(t)
			ctx := t.Context()
			if err := store.Close(ctx); err != nil {
				t.Fatal(err)
			}
			parent := t.TempDir()
			target := filepath.Join(parent, "copy")
			incoming := filepath.Join(target, "blabbrr.db")
			err := copyData(ctx, settings{DataDir: dir}, target, 1, func(_ context.Context, _, copyPath string, copyFiles func() error) error {
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Error("exposed destination before verification")
				}
				if err := os.WriteFile(copyPath, []byte("verified"), 0600); err != nil {
					t.Fatal(err)
				}
				if scenario == "interrupted" {
					return context.Canceled
				}
				if scenario == "claimed" {
					if err := os.MkdirAll(target, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(incoming, []byte("another server"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return copyFiles()
			})
			entries, readErr := os.ReadDir(parent)
			if readErr != nil {
				t.Fatal(readErr)
			}
			switch scenario {
			case "interrupted":
				if !errors.Is(err, context.Canceled) || len(entries) != 0 {
					t.Fatalf("left incomplete copy: %v %v", entries, err)
				}
			case "claimed", "complete":
				if len(entries) != 1 || entries[0].Name() != "copy" {
					t.Fatalf("unexpected files %v", entries)
				}
				data, readErr := os.ReadFile(incoming)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if scenario == "claimed" && (err == nil || string(data) != "another server") {
					t.Fatalf("replaced a database created during backup: %s %v", data, err)
				}
				if scenario == "complete" && (err != nil || string(data) != "verified") {
					t.Fatalf("incomplete backup: %s %v", data, err)
				}
			}
		})
	}
}
