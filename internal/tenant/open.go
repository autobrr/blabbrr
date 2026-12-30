package tenant

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

const closeGrace = 5 * time.Second

// Config opens each tenant the same way. The storage budget and upload limit
// apply to each user separately.
type Config struct {
	Log         zerolog.Logger
	History     history.Options
	Bouncer     bouncer.Options
	Push        push.Options
	UploadLimit int64
	Uploads     history.UploadPolicy
	Storage     capacity.Limits
	Compression *history.CompactOptions
	// Session reports whether session id is signed in to user. It guards
	// push registrations and upload destinations.
	Session func(ctx context.Context, user, id string) (bool, error)
	// Opened runs after the history database opens and before the tenant
	// starts, for startup reports and demo data.
	Opened func(ctx context.Context, user string, store *history.Store, log zerolog.Logger) error
}

// Open opens the tenant of user in dir.
func (c Config) Open(ctx context.Context, user, dir string) (_ *Runtime, err error) {
	if c.Session == nil {
		return nil, errors.New("tenant: missing session check")
	}
	log := c.Log.With().Str("user", user).Logger()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create the user folder: %w", err)
	}
	var cleanup []func() error
	defer func() {
		if err != nil {
			for i := len(cleanup) - 1; i >= 0; i-- {
				err = errors.Join(err, cleanup[i]())
			}
		}
	}()
	files, err := uploads.Open(filepath.Join(dir, "uploads"), c.UploadLimit)
	switch {
	case err != nil && c.UploadLimit == 0:
		log.Warn().Err(err).Msg("could not clean up unfinished uploads")
		files, err = &uploads.Store{}, nil
	case err != nil:
		log.Warn().Err(err).Msg("file sharing unavailable, check the uploads folder and restart blabbrr")
		files, err = nil, nil
	default:
		cleanup = append(cleanup, files.Close)
	}
	path := filepath.Join(dir, DatabaseName)
	disk, err := capacity.ForDatabase(ctx, path, c.Storage)
	if err != nil {
		return nil, err
	}
	store, err := history.OpenWith(ctx, path, c.History)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() error {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeGrace)
		defer cancel()
		return store.Close(closeCtx)
	})
	if err := store.DropLegacyAccount(ctx); err != nil {
		return nil, err
	}
	if c.Opened != nil {
		if err := c.Opened(ctx, user, store, log); err != nil {
			return nil, err
		}
	}
	check := func(ctx context.Context, id string) (bool, error) { return c.Session(ctx, user, id) }
	chat := bouncer.New(store, hub.New(), log, c.Bouncer)
	pushOptions := c.Push
	pushOptions.CheckSession = check
	if pushOptions.DoNotDisturb == nil {
		pushOptions.DoNotDisturb = chat.DoNotDisturb
	}
	if pushOptions.AlertAtOnce == nil {
		pushOptions.AlertAtOnce = chat.AlertAtOnce
	}
	notifier, err := push.New(ctx, store, store.Reader(), log, pushOptions)
	if err != nil {
		return nil, err
	}
	if err := notifier.Prune(ctx); err != nil {
		log.Warn().Err(err).Msg("could not drop the notification devices of ended sign-ins")
	}
	runtime := &Runtime{
		User: user, Dir: dir, Store: store, Chat: chat, Notifier: notifier, Uploads: files, Storage: disk,
		Destinations: bouncer.NewUploadDestinations(store, check, c.Uploads),
	}
	runtime.Run = func(ctx context.Context) error { return c.run(ctx, runtime, log) }
	runtime.Close = func(ctx context.Context) error {
		var errs []error
		if files != nil {
			errs = append(errs, files.Close())
		}
		return errors.Join(append(errs, store.Close(ctx))...)
	}
	return runtime, nil
}

func (c Config) run(ctx context.Context, t *Runtime, log zerolog.Logger) error {
	var paused bool
	haveSpace := func() bool {
		report, err := t.Storage.Report()
		ready := err == nil && report.CanGrowHistory(32<<20)
		if ready == paused {
			if ready {
				log.Info().Msg("free space available, resuming history maintenance")
			} else {
				log.Warn().Msg("history maintenance paused, check free space and the storage budget")
			}
			paused = !ready
		}
		return ready
	}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error { return t.Chat.Run(ctx) })
	group.Go(func() error {
		return t.Store.Checkpoint(ctx, func(err error) { log.Warn().Err(err).Msg("could not checkpoint history") })
	})
	group.Go(func() error { return t.Chat.Maintain(ctx) })
	group.Go(func() error {
		return t.Store.MaintainWhileIdle(ctx, c.Compression, func() bool { return t.Chat.Ingestion().Queued == 0 && haveSpace() }, func(err error) {
			log.Warn().Err(err).Msg("background history maintenance paused")
		})
	})
	group.Go(func() error { return WatchSpace(ctx, t.Storage, log) })
	group.Go(func() error {
		return t.Notifier.Run(ctx, func(ctx context.Context) (push.Feed, error) {
			_, feed, err := t.Chat.Watch(ctx)
			if err != nil {
				return nil, err
			}
			return feed, nil
		})
	})
	return group.Wait()
}

// WatchSpace logs when a tenant's storage runs low and recounts its uploads.
func WatchSpace(ctx context.Context, b *capacity.Budget, log zerolog.Logger) error {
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
