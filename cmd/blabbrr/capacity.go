package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/capacity"
)

func (s settings) spaceLimits() (capacity.Limits, error) {
	var limits capacity.Limits
	for _, option := range []struct {
		key, value string
		target     *int64
	}{
		{"storage-budget", s.StorageBudget, &limits.Storage},
		{"storage-reserve", s.StorageReserve, &limits.Reserve},
		{"upload-budget", s.UploadBudget, &limits.Uploads},
	} {
		if option.value == "" {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(option.value), 10, 32)
		if err != nil {
			return capacity.Limits{}, fmt.Errorf("--%s must be a nonnegative whole number of MiB", option.key)
		}
		*option.target = int64(n) * megabyte
	}
	return limits, nil
}

func watchSpace(ctx context.Context, b *capacity.Budget, log zerolog.Logger) error {
	check := time.NewTicker(time.Minute)
	defer check.Stop()
	var previous string
	var nextScan time.Time
	for {
		report, err := b.Sample(time.Now())
		if err != nil {
			if previous != "unknown" {
				log.Warn().Err(err).Msg("could not check free storage")
			}
			previous = "unknown"
		} else if current := report.State(); previous != current {
			if current == "ok" {
				if previous != "" {
					log.Info().Msg("storage has room for uploads again")
				}
			} else {
				log.Warn().Str("state", current).Int64("database_bytes", report.Database).Int64("upload_bytes", report.Files).Msg("storage is running low, check Storage in Settings")
			}
			previous = current
		}
		select {
		case <-ctx.Done():
			return nil
		case now := <-check.C:
			if now.After(nextScan) {
				nextScan = now.Add(10 * time.Minute)
				if err := b.Refresh(ctx); err != nil && ctx.Err() == nil {
					log.Warn().Err(err).Msg("could not recount uploads")
				}
			}
		}
	}
}
