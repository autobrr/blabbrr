package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/s0up4200/blabbrr/internal/capacity"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/api"
	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/autobrr"
	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/icons"
	"github.com/s0up4200/blabbrr/internal/presets"
	"github.com/s0up4200/blabbrr/internal/previews"
	"github.com/s0up4200/blabbrr/internal/publicweb"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/uploads"
	"github.com/s0up4200/blabbrr/web"
)

const (
	shutdownGrace  = 5 * time.Second
	megabyte       = 1 << 20
	maxUploadLimit = 1 << 20
	iconAgent      = "Mozilla/5.0 (compatible; blabbrr)"
)

type settings struct {
	OIDC                                        oidcSettings
	HistoryCompression                          string
	Listen                                      string
	DataDir                                     string
	KeyFile                                     string
	BaseURL                                     string
	SecureCookies                               bool
	PushContact                                 string
	PublicURL, UploadsURL                       string
	UploadsEnabled, ExternalUploadsEnabled      bool
	ExternalUploadProviders                     *string
	UploadLimit                                 string
	StorageBudget, UploadBudget, StorageReserve string
}

func main() {
	os.Exit(execute())
}

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rootCommand().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "blabbrr:", err)
		return 1
	}
	return 0
}

var uploadServices = strings.Join(slices.Sorted(maps.Keys(history.SupportedUploads())), ", ")

func rootCommand() *cobra.Command {
	config := viper.New()
	bind := func(flags *pflag.FlagSet) {
		flags.VisitAll(func(flag *pflag.Flag) {
			name := "BLABBRR__" + strings.ToUpper(strings.ReplaceAll(flag.Name, "-", "_"))
			flag.Usage += " (" + name + ")"
			_ = config.BindEnv(flag.Name, name)
			_ = config.BindPFlag(flag.Name, flag)
		})
	}

	root := &cobra.Command{Use: "blabbrr", Short: "An always-on IRC client for the browser and the phone", SilenceUsage: true}
	root.PersistentFlags().String("listen", "127.0.0.1:7478", "address the web client is served on")
	root.PersistentFlags().String("data-dir", "data", "folder for the history database")
	root.PersistentFlags().String("encryption-key-file", "", "file with the keys that encrypt saved credentials; defaults to blabbrr.key in the data folder, which blabbrr generates. A file you name is never generated")
	root.PersistentFlags().String("base-url", "/", "path the web client is served under behind a reverse proxy, such as /blabbrr/")
	root.PersistentFlags().Bool("secure-cookies", false, "mark the session cookie Secure (set this behind HTTPS)")
	root.PersistentFlags().String("push-contact", "", "an https or email address that a push service can reach you at")
	root.PersistentFlags().String("uploads-url", "", "HTTPS base for public files on a separate hostname. Requires --public-url, breaks old links and restricts chat to its configured host. Does not enable hosting")
	root.PersistentFlags().Bool("uploads-enabled", false, "accept uploads and serve public file links. Off by default even after upgrades. Enable before restart to keep old links working")
	root.PersistentFlags().Bool("external-uploads-enabled", false, "allow devices to upload directly to external services")
	root.PersistentFlags().String("external-upload-providers", "", "comma-separated services to allow ("+uploadServices+"). Omit to include all supported services, including future additions")
	root.PersistentFlags().Int("upload-limit", 25, "largest file in MB when hosting is enabled. Zero disables built-in uploads and local public links")
	root.PersistentFlags().Uint("storage-budget", 0, "combined budget in MiB for history and uploads, pauses new uploads and background compression, 0 for unlimited")
	root.PersistentFlags().Uint("upload-budget", 0, "pause uploads at this total upload size in MiB, 0 for no limit")
	root.PersistentFlags().Uint("storage-reserve", 64, "free space in MiB to leave for history during uploads, compression, backups and imports")
	root.PersistentFlags().String("history-compression", "all", "compress older history on the server and during import (all, announce or off)")
	root.PersistentFlags().String("public-url", "", "public chat address including its path. File links use this address unless --uploads-url is set")
	oidcFlags(root.PersistentFlags())
	bind(root.PersistentFlags())
	load := func() settings {
		var providers *string
		if _, set := os.LookupEnv("BLABBRR__EXTERNAL_UPLOAD_PROVIDERS"); set || root.PersistentFlags().Changed("external-upload-providers") {
			providers = new(config.GetString("external-upload-providers"))
		}
		return settings{
			ExternalUploadsEnabled:  config.GetBool("external-uploads-enabled"),
			ExternalUploadProviders: providers,
			OIDC:                    loadOIDC(config),
			HistoryCompression:      config.GetString("history-compression"),
			Listen:                  config.GetString("listen"),
			DataDir:                 config.GetString("data-dir"),
			KeyFile:                 config.GetString("encryption-key-file"),
			BaseURL:                 config.GetString("base-url"),
			SecureCookies:           config.GetBool("secure-cookies"),
			PushContact:             config.GetString("push-contact"),
			PublicURL:               config.GetString("public-url"),
			UploadsURL:              config.GetString("uploads-url"),
			UploadsEnabled:          config.GetBool("uploads-enabled"),
			UploadLimit:             config.GetString("upload-limit"),
			StorageBudget:           config.GetString("storage-budget"),
			UploadBudget:            config.GetString("upload-budget"),
			StorageReserve:          config.GetString("storage-reserve"),
		}
	}

	serve := &cobra.Command{
		Use:   "serve",
		Short: "Run the bouncer and the web client",
		RunE: func(command *cobra.Command, _ []string) error {
			return run(command.Context(), load(), hooks{
				historySync: config.GetString("history-sync"),
				icons:       icons.NewFetcher(iconAgent), previews: previews.New(publicweb.New(iconAgent)),
				autobrr: autobrr.Config{Listen: config.GetString("autobrr-listen"), Cert: config.GetString("autobrr-cert"), Key: config.GetString("autobrr-key")},
			})
		},
	}
	serve.Flags().String("history-sync", "normal", "sync the history journal at checkpoints (normal) or on each commit (full)")
	serve.Flags().String("autobrr-listen", "", "address for read-only autobrr connections over TLS (off by default)")
	serve.Flags().String("autobrr-cert", "", "PEM certificate for the autobrr listener")
	serve.Flags().String("autobrr-key", "", "PEM private key for the autobrr listener")
	bind(serve.Flags())
	root.AddCommand(serve, autobrrCommand(load), storageCommand(load), demoCommand(load), createUserCommand(load), changePasswordCommand(load), importLoungeCommand(load), archiveCommand(load, "soju", backlog.OpenSoju), quasselCommand(load), encryptionCommand(load))
	return root
}

type hooks struct {
	historySync string
	autobrr     autobrr.Config
	beforeStart func(ctx context.Context, store *history.Store, log zerolog.Logger) error
	alongside   func(ctx context.Context)
	icons       bouncer.IconSource
	previews    bouncer.PreviewSource
}

func uploadLimit(megabytes string) (int64, error) {
	limit, err := strconv.Atoi(strings.TrimSpace(megabytes))
	if err != nil || limit < 0 || limit > maxUploadLimit {
		return 0, fmt.Errorf("the upload limit %q must be a whole number of megabytes from 0 to %d, where 0 turns uploads off", megabytes, maxUploadLimit)
	}
	return int64(limit) * megabyte, nil
}

func (c settings) externalPolicy() (history.UploadPolicy, error) {
	supported := history.SupportedUploads()
	allowed := supported
	if c.ExternalUploadProviders != nil {
		allowed = make(history.UploadPolicy)
		for id := range strings.SplitSeq(*c.ExternalUploadProviders, ",") {
			id = strings.TrimSpace(id)
			rule, ok := supported[id]
			if !ok {
				return nil, errors.New("--external-upload-providers must list supported services separated by commas (" + uploadServices + ")")
			}
			allowed[id] = rule
		}
	}
	if !c.ExternalUploadsEnabled {
		return nil, nil
	}
	return allowed, nil
}

func run(ctx context.Context, config settings, extra hooks) error {
	policy, err := config.externalPolicy()
	if err != nil {
		return err
	}
	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.TimeOnly}).With().Timestamp().Logger()
	compression, err := compressionOptions(config.HistoryCompression)
	if err != nil {
		return err
	}
	base, err := api.ParseBase(config.BaseURL)
	if err != nil {
		return err
	}
	public, err := api.ParsePublic(config.PublicURL, config.UploadsURL)
	if err != nil {
		return err
	}
	provider, options, err := config.OIDC.configure(base, public, log)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data folder: %w", err)
	}
	limit, err := uploadLimit(config.UploadLimit)
	if err != nil {
		return err
	}
	if !config.UploadsEnabled {
		limit = 0
	}
	files, err := uploads.Open(filepath.Join(config.DataDir, "uploads"), limit)
	switch {
	case err != nil && limit == 0:
		log.Warn().Err(err).Msg("could not clean up unfinished uploads")
		files = &uploads.Store{}
	case err != nil:
		log.Warn().Err(err).Msg("file sharing unavailable, check the uploads folder and restart blabbrr")
	default:
		defer func() {
			if err := files.Close(); err != nil {
				log.Error().Err(err).Msg("closing the uploads folder failed")
			}
		}()
	}
	limits, err := config.spaceLimits()
	if err != nil {
		return err
	}
	path, err := startupDatabase(ctx, config.DataDir)
	if err != nil {
		return err
	}
	disk, err := capacity.ForDatabase(ctx, path, limits)
	if err != nil {
		return err
	}
	store, err := history.OpenWith(ctx, path, history.Options{Sync: extra.historySync, KeyFile: config.KeyFile})
	if err != nil {
		return err
	}
	logCredentials(log, store)
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
		defer cancel()
		if err := store.Close(closeCtx); err != nil {
			log.Error().Err(err).Msg("closing the history database failed")
		}
	}()
	var paused bool
	haveSpace := func() bool {
		report, err := disk.Report()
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
	dist, err := web.Dist()
	if err != nil {
		return err
	}
	if extra.beforeStart != nil {
		if err := extra.beforeStart(ctx, store, log); err != nil {
			return err
		}
	}
	chat := bouncer.New(store, hub.New(), log, bouncer.Options{Autobrr: extra.autobrr.Listen != "", Icons: extra.icons, Previews: extra.previews, Websites: presets.Website})
	accounts := auth.New(store, options)
	if err := accounts.ApplyPolicy(ctx); err != nil {
		return fmt.Errorf("apply sign-in policy: %w", err)
	}
	notifier, err := push.New(ctx, store, store.Reader(), log, push.Options{
		CheckSession: api.PushEligibility(accounts), Contact: config.PushContact,
		DoNotDisturb: chat.DoNotDisturb, Client: &http.Client{Transport: publicweb.Transport()},
	})
	if err != nil {
		return err
	}
	address := public.ChatAddress("http://" + config.Listen + base.Path())
	mode, err := accounts.SignInMode(ctx)
	if err != nil {
		return err
	}
	switch mode {
	case auth.PasswordOnly, auth.OIDCOnly, auth.Both:
	case auth.Setup:
		log.Warn().Str("address", address).Msg("no account yet: open the web client and create one, or run blabbrr create-user")
	case auth.NoLogin:
		log.Warn().Msg("No sign-in method is available because the account has no password and OpenID Connect is disabled. Run blabbrr change-password with the server's --data-dir and --encryption-key-file settings, or restore OpenID Connect.")
	}
	parts := api.Parts{Destinations: bouncer.NewUploadDestinations(store, accounts, policy), OIDC: provider, Chat: chat, History: store.Reader(), Accounts: accounts, Logins: store.Logins(), Notifier: notifier, Uploads: files, Web: dist, Log: log}
	server := &http.Server{
		DisableGeneralOptionsHandler: config.UploadsURL != "",
		Addr:                         config.Listen,
		Handler:                      api.New(parts, api.Config{Storage: disk, Base: base, Public: public, SecureCookies: config.SecureCookies}),
		ReadHeaderTimeout:            10 * time.Second,
		IdleTimeout:                  3 * time.Minute,
	}

	group, groupCtx := errgroup.WithContext(ctx)
	if provider != nil {
		group.Go(func() error { return provider.Run(groupCtx) })
	}
	group.Go(func() error { return chat.Run(groupCtx) })
	group.Go(func() error {
		return store.Checkpoint(groupCtx, func(err error) {
			log.Warn().Err(err).Msg("could not checkpoint history")
		})
	})
	group.Go(func() error { return chat.Maintain(groupCtx) })
	group.Go(func() error {
		return store.MaintainWhileIdle(groupCtx, compression, func() bool { return chat.Ingestion().Queued == 0 && haveSpace() }, func(err error) {
			log.Warn().Err(err).Msg("background history maintenance paused")
		})
	})
	group.Go(func() error { return watchSpace(groupCtx, disk, log) })
	group.Go(func() error { return extra.autobrr.Serve(groupCtx, chat, log) })
	group.Go(func() error {
		return notifier.Run(groupCtx, func(ctx context.Context) (push.Feed, error) {
			_, feed, err := chat.Watch(ctx)
			if err != nil {
				return nil, err
			}
			return feed, nil
		})
	})
	group.Go(func() error {
		if extra.alongside != nil {
			extra.alongside(groupCtx)
		}
		return nil
	})
	group.Go(func() error {
		log.Info().Str("address", address).Msg("web client ready")
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	group.Go(func() error {
		<-groupCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(groupCtx), shutdownGrace)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return server.Close()
		}
		return nil
	})
	return group.Wait()
}
