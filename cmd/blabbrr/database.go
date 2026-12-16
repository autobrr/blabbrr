package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	databaseName   = "blabbrr.db"
	legacyDatabase = "snug.db"
)

type databaseFile struct {
	path  string
	guard *os.File
}

func (db databaseFile) close() error {
	if db.guard != nil {
		return db.guard.Close()
	}
	return nil
}

func findDatabase(dir string) (_ databaseFile, err error) {
	current := filepath.Join(dir, databaseName)
	old := filepath.Join(dir, legacyDatabase)
	legacy, err := databaseExists(old)
	if err != nil {
		return databaseFile{}, err
	}
	if !legacy {
		if _, err := databaseExists(current); err != nil {
			return databaseFile{}, err
		}
		return databaseFile{path: current}, nil
	}
	parent, err := os.Open(dir)
	if err != nil {
		return databaseFile{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, parent.Close())
		}
	}()
	if err := lockDirectory(parent, false); err != nil {
		return databaseFile{}, fmt.Errorf("another process may be upgrading snug.db: %w", err)
	}
	found, err := databaseExists(current)
	if err != nil {
		return databaseFile{}, err
	}
	if found {
		return databaseFile{}, errors.New("found both blabbrr.db and snug.db. Stop all servers and keep a backup of each database with its journals. Choose one database for this directory")
	}
	found, err = databaseExists(old)
	if err != nil {
		return databaseFile{}, err
	}
	if !found {
		return databaseFile{}, errors.New("snug.db moved during startup. Check the data directory and try again")
	}
	return databaseFile{path: old, guard: parent}, nil
}

func databaseExists(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("expected a regular database file at %s", path)
		}
		return true, checkJournals(path, true)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return false, checkJournals(path, false)
}

func checkJournals(path string, allowRegular bool) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if info, err := os.Lstat(path + suffix); err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("expected a regular journal file at %s%s", path, suffix)
			}
			if allowRegular {
				continue
			}
			return fmt.Errorf("found %s%s without a closed database. Stop all servers and restore a matching database and journals together", path, suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func startupDatabase(ctx context.Context, dir string) (string, error) {
	db, err := findDatabase(dir)
	if err != nil {
		return "", err
	}
	defer db.close()
	path := db.path
	if filepath.Base(path) != legacyDatabase {
		return path, nil
	}
	original, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if err := history.PrepareRename(ctx, path); err != nil {
		return "", fmt.Errorf("prepare snug.db for upgrade: %w", err)
	}
	if err := checkJournals(path, false); err != nil {
		return "", err
	}
	ready, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !os.SameFile(original, ready) {
		return "", errors.New("snug.db changed during the upgrade")
	}
	target := filepath.Join(dir, databaseName)
	if err := checkJournals(target, false); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := renameDatabase(path, target); err != nil {
		return "", fmt.Errorf("rename snug.db to blabbrr.db: %w", err)
	}
	if runtime.GOOS != "windows" {
		if err := db.guard.Sync(); err != nil {
			return "", fmt.Errorf("save the database rename: %w", err)
		}
	}
	return target, nil
}
