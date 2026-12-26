package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
)

var errServerRunning = errors.New("blabbrr is running on this data folder; stop it, run the import again, then start it")

type migrationTarget struct {
	database   string
	checkSpace func(history.ImportSpace) error
	close      func() error
}

func prepareMigration(ctx context.Context, config settings) (migrationTarget, error) {
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return migrationTarget{}, fmt.Errorf("create data folder: %w", err)
	}
	limits, err := config.spaceLimits()
	if err != nil {
		return migrationTarget{}, err
	}
	db, err := findDatabase(config.DataDir)
	if err != nil {
		return migrationTarget{}, err
	}
	disk, err := capacity.ForDatabase(ctx, db.path, limits)
	if err != nil {
		return migrationTarget{}, errors.Join(err, db.close())
	}
	return migrationTarget{database: db.path, close: db.close, checkSpace: func(space history.ImportSpace) error {
		report, err := disk.Report()
		if err != nil {
			return err
		}
		database := cmp.Or(space.Database, report.Database+space.Additional)
		if limits.Storage > 0 && database > limits.Storage-report.Files {
			return fmt.Errorf("import exceeds --storage-budget: %w", capacity.ErrSpace)
		}
		return capacity.Require(config.DataDir, limits.Reserve+space.Additional)
	}}, nil
}

func counted(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", count, noun)
}
