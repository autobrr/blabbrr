//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestServerWaitsForLegacyCopiesBeforeRenaming(t *testing.T) {
	dir, s := recoveryStore(t)
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("stop before writing the backup")
	err := copyData(t.Context(), settings{DataDir: dir}, filepath.Join(t.TempDir(), "backup"), 1,
		func(_ context.Context, source, _ string, _ func() error) error {
			if _, err := startHistory(t, dir); err == nil {
				t.Fatal("renamed the database during a legacy copy")
			}
			if _, err := os.Stat(source); err != nil {
				t.Fatal(err)
			}
			return stopped
		})
	if !errors.Is(err, stopped) {
		t.Fatal(err)
	}
	if _, err := startHistory(t, dir); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveResumeAfterInterruptedVerification(t *testing.T) {
	ctx := t.Context()
	file := snapshotFile(t)
	source, err := backlog.OpenSoju(ctx, file, backlog.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	p, err := history.PreviewImport(ctx, "", source.Archive, source.ArchiveSource, history.ImportOptions{Compress: true})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "history")
	base := dest + ".partial"
	work := filepath.Join(base, "work-"+p.Signature())
	if err := os.MkdirAll(filepath.Join(work, "uploads"), 0700); err != nil {
		t.Fatal(err)
	}
	for f, body := range map[string]string{
		"snapshot": p.Signature(),
		filepath.Join("work-"+p.Signature(), "uploads", "unfinished"): "interrupted",
	} {
		if err := os.WriteFile(filepath.Join(base, f), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stop := errors.New("stop just before uploading")
	_, err = p.Write(ctx, history.CopyOptions{Target: filepath.Join(base, "history.db"), CopyFiles: func() error { return stop }})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	handle, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if err := lockDirectory(handle, true); err != nil {
		t.Fatal(err)
	}
	args := []string{"--empty", "--compress", "--from", file, "--output", dest, "--resume", "--json"}
	if _, err := archiveCLI(t, args...); err == nil {
		t.Fatal("two imports used the staging directory at once")
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := archiveCLI(t, append(args, "--skip-events", "join")...); err == nil {
		t.Fatal("resumed with changed filters")
	}
	if _, err := os.Stat(filepath.Join(work, "uploads", "unfinished")); err != nil {
		t.Fatal("a rejected resume altered the partial copy", err)
	}
	if _, err := archiveCLI(t, args...); err != nil {
		t.Fatal(err)
	}
	if err := history.Verify(ctx, filepath.Join(dest, "blabbrr.db")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{base, filepath.Join(dest, "uploads")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("left incomplete file %s", path)
		}
	}
}
