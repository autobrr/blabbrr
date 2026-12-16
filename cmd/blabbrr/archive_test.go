package main

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
)

func snapshotFile(t *testing.T) string {
	t.Helper()
	return snapshotWithMessages(t, "")
}

func snapshotWithMessages(t *testing.T, extra string) string {
	t.Helper()
	return backlogtest.SQLite(t, `
 CREATE TABLE User (id INTEGER PRIMARY KEY, username TEXT, nick TEXT,password TEXT);
 CREATE TABLE Network (id INTEGER PRIMARY KEY,user INTEGER,name TEXT,nick TEXT,pass TEXT);
 CREATE TABLE MessageTarget (id INTEGER PRIMARY KEY,network INTEGER,target TEXT,muted INTEGER);
 CREATE TABLE ReadReceipt (network INTEGER,target TEXT,timestamp TEXT);
 CREATE TABLE Message(id INTEGER PRIMARY KEY,target INTEGER,time TEXT,raw TEXT);
 INSERT INTO User VALUES(6,'private-user','client','not-copied');
 INSERT INTO Network VALUES(100,6,'private-network',NULL,'not-copied');
 INSERT INTO MessageTarget VALUES(1,100,'#private-channel',0);
 INSERT INTO Message VALUES
 (100,1,'2024-01-03T08:03:00.010Z',':quiet JOIN #private-channel'),
 (101,1,'2024-01-03T08:03:00.010Z',':quiet PRIVMSG #private-channel :private-payload'),
 (102,1,'2024-01-03T08:03:00.010Z',':quiet PART #private-channel :bye'),
 (103,1,'2024-01-03T08:03:00.010Z',':quiet QUIT :bye'),
 (104,1,'2024-01-03T08:03:00.010Z',':quiet ACCOUNT account');
 `+extra)
}

func archiveCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := rootCommand()
	root.SetArgs(append([]string{"import-soju"}, args...))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	err := root.ExecuteContext(t.Context())
	return out.String(), err
}

func checkWindowsPreviewOnly(t *testing.T, output string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "Windows") {
		t.Errorf("expected a Windows preview-only error, got %v", err)
	}
	for _, path := range []string{output, output + ".partial"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unsupported import created a directory")
		}
	}
}

func TestArchiveCLI(t *testing.T) {
	ctx := t.Context()
	file := snapshotFile(t)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	dir, store := recoveryStore(t)
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "uploads"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uploads", "first"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "next")
	args := []string{"--data-dir", dir, "--from", file, "--skip-events", "join,part", "--skip-events", "quit", "--compress", "--json"}
	preview, err := archiveCLI(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	var report history.ImportReport
	if err := json.Unmarshal([]byte(preview), &report); err != nil {
		t.Fatal(err)
	}
	if report.Total != (history.ImportCounts{Added: 1, Skipped: 3, Unsupported: 1}) || strings.Contains(preview, "private-") || strings.Contains(preview, "not-copied") {
		t.Fatalf("invalid aggregate report %s", preview)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview published output")
	}
	if runtime.GOOS == "windows" {
		_, err := archiveCLI(t, append(args, "--output", dest)...)
		checkWindowsPreviewOnly(t, dest, err)
		return
	}
	if _, err := archiveCLI(t, append(args, "--output", dest, "--storage-budget", "1")...); !errors.Is(err, capacity.ErrSpace) {
		t.Fatalf("storage budget: %v", err)
	}
	result, err := archiveCLI(t, append(args, "--output", dest)...)
	if err != nil || result != preview {
		t.Fatalf("copy report: %s (%v)", result, err)
	}
	if _, err := archiveCLI(t, append(args, "--output", dest)...); err == nil {
		t.Fatal("overwrote a copy")
	}
	if _, err := os.Stat(dest + ".partial"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging directory remains")
	}
	if got, err := os.ReadFile(filepath.Join(dest, "uploads", "first")); err != nil || string(got) != "original" {
		t.Fatal("uploads missing")
	}
	copyFile := filepath.Join(dest, "blabbrr.db")
	if data, err := os.ReadFile(copyFile); err != nil || bytes.Contains(data, []byte("not-copied")) {
		t.Fatal("copied a soju password")
	}
	if data, err := os.ReadFile(file); err != nil || !bytes.Equal(data, before) {
		t.Fatal("changed the archive")
	}
	if err := history.Verify(ctx, copyFile); err != nil {
		t.Fatal(err)
	}
	byName := []string{"--data-dir", dest, "--from", file, "--into-name", "private-network (soju archive)", "--json"}
	named, err := archiveCLI(t, byName...)
	if err != nil {
		t.Fatal(err)
	}
	for _, more := range [][]string{{"--into", "1"}, {"--into-name", "Private-network (soju archive)"}, {"--name", "Extra"}, {"--empty"}} {
		if _, err := archiveCLI(t, append(byName, more...)...); err == nil {
			t.Fatalf("accepted conflicting target %v", more)
		}
	}
	again := filepath.Join(t.TempDir(), "added")
	out, err := archiveCLI(t, "--data-dir", dest, "--from", file, "--into", "1", "--output", again, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if named != out {
		t.Fatalf("different reports when choosing a network by name and ID: %q, %q", named, out)
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.Total.Added != 3 || report.Total.Processed != 1 {
		t.Fatalf("unexpected second import %s", out)
	}
	if err := history.Verify(ctx, filepath.Join(again, "blabbrr.db")); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveCLIBoundaries(t *testing.T) {
	file := snapshotFile(t)
	args := []string{"--from", file, "--empty"}
	for _, extra := range [][]string{{"--skip-events", "join,action"}, {"--into", "1"}, {"--overlap", "replace"}, {"--resume"}, {"--user", "9"}, {"--network", "11"}, {"--network", "-1"}} {
		if _, err := archiveCLI(t, append(args, extra...)...); err == nil {
			t.Errorf("accepted %v", extra)
		}
	}
	output := filepath.Join(t.TempDir(), "standalone")
	out, err := archiveCLI(t, append(args, "--output", output)...)
	if runtime.GOOS == "windows" {
		checkWindowsPreviewOnly(t, output, err)
		return
	}
	if err != nil || !strings.Contains(out, "Verified the copy") || strings.Contains(out, "private-payload") {
		t.Fatalf("archive: %v %s", err, out)
	}
	if _, err := archiveCLI(t, "--from", file, "--data-dir", output, "--name", "Next", "--output", filepath.Join(output, "bad")); err == nil {
		t.Fatal("accepted nested output")
	}
}
