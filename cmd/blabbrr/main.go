package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // containers and Windows can lack the time zones that searches use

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
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/icons"
	"github.com/s0up4200/blabbrr/internal/ircserver"
	"github.com/s0up4200/blabbrr/internal/presets"
	"github.com/s0up4200/blabbrr/internal/previews"
	"github.com/s0up4200/blabbrr/internal/publicweb"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/tenant"
	"github.com/s0up4200/blabbrr/web"
)

const (
	shutdownGrace  = 5 * time.Second
	megabyte       = 1 << 20
	maxUploadLimit = 1 << 20
	iconAgent      = "Mozilla/5.0 (compatible; blabbrr)"
)

var version = "dev"

type settings struct {
	OIDC                                        oidcSettings
	User                                        string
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

	root := &cobra.Command{Use: "blabbrr", Short: "An always-on IRC client for the browser and the phone", Version: version, SilenceUsage: true}
	root.SetErrPrefix("blabbrr:")
	root.PersistentFlags().String("listen", "127.0.0.1:7478", "address the web client is served on")
	root.PersistentFlags().String("data-dir", "data", "folder for auth.db and each user's history under users/")
	root.PersistentFlags().String("user", "", "user whose data a command reads or changes; may be left out when the server has one user")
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
			User:                    config.GetString("user"),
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
				irc:     ircserver.Config{Listen: config.GetString("irc-listen"), Cert: config.GetString("irc-cert"), Key: config.GetString("irc-key")},
			})
		},
	}
	serve.Flags().String("history-sync", "normal", "sync the history journal at checkpoints (normal) or on each commit (full)")
	serve.Flags().String("autobrr-listen", "", "address for read-only autobrr connections over TLS (off by default)")
	serve.Flags().String("autobrr-cert", "", "PEM certificate for the autobrr listener")
	serve.Flags().String("autobrr-key", "", "PEM private key for the autobrr listener")
	serve.Flags().String("irc-listen", "", "address for IRC clients such as irssi or WeeChat over TLS (off by default)")
	serve.Flags().String("irc-cert", "", "PEM certificate for the IRC listener")
	serve.Flags().String("irc-key", "", "PEM private key for the IRC listener")
	bind(serve.Flags())
	userLoad, forUser := scoped(load)
	perUser := []*cobra.Command{autobrrCommand(userLoad), storageCommand(userLoad), importLoungeCommand(userLoad), archiveCommand(userLoad, "import-soju", "soju", backlog.OpenSoju), importQuasselCommand(userLoad)}
	for _, command := range perUser {
		command.PersistentPreRunE = forUser
		if command.Flags().Lookup("user") != nil {
			// The importer's own --user names the user in the source.
			command.PersistentFlags().String(intoUser, "", "blabbrr user who receives the import; may be left out when the server has one user")
		}
	}
	keys := encryptionCommand(userLoad)
	for _, command := range keys.Commands() {
		if command.Name() != "generate-key" {
			command.PreRunE = forUser
		}
	}
	root.AddCommand(serve, demoCommand(load), createUserCommand(load), listUsersCommand(load), deleteUserCommand(load), resetPasswordCommand(load), ircTokenCommand(load), keys)
	root.AddCommand(perUser...)
	return root
}

type hooks struct {
	refusedJoinWait time.Duration
	historySync     string
	autobrr         autobrr.Config
	irc             ircserver.Config
	beforeStart     func(ctx context.Context, store *history.Store, log zerolog.Logger) error
	alongside       func(ctx context.Context)
	icons           bouncer.IconSource
	previews        bouncer.PreviewSource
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
	limit, err := uploadLimit(config.UploadLimit)
	if err != nil {
		return err
	}
	if !config.UploadsEnabled {
		limit = 0
	}
	limits, err := config.spaceLimits()
	if err != nil {
		return err
	}
	dist, err := web.Dist()
	if err != nil {
		return err
	}
	controlStore, migration, err := openControl(ctx, config)
	if err != nil {
		return err
	}
	defer func() {
		if err := controlStore.Close(); err != nil {
			log.Error().Err(err).Msg("closing the control database failed")
		}
	}()
	if migration.User != "" {
		log.Info().Str("user", migration.User).Str("username", migration.Username).Int("sessions", migration.Sessions).
			Msg("moved the single-user history into its user folder")
	}

	if err := tenant.RemoveDeleted(ctx, config.DataDir, controlStore); err != nil {
		log.Warn().Err(err).Msg("could not remove the folders of deleted users yet, blabbrr retries at the next start")
	}

	var registry *tenant.Registry
	options.SessionEnded = func(ctx context.Context, ended control.EndedSession) { registry.SessionEnded(ctx, ended) }
	options.PasswordChanged = func(ctx context.Context, user string) error { return registry.PasswordChanged(ctx, user) }
	accounts := auth.New(controlStore, options)
	opener := tenant.Config{
		Log:     log,
		History: history.Options{Sync: extra.historySync, KeyFile: config.KeyFile},
		Bouncer: bouncer.Options{
			RefusedJoinWait: extra.refusedJoinWait,
			Autobrr:         extra.autobrr.Listen != "", Icons: extra.icons, Previews: extra.previews,
			Websites: presets.Website, InviteEditor: presets.InviteEditor,
		},
		Push:        push.Options{Contact: config.PushContact, Version: version, Confirming: make(chan struct{}, 4)},
		UploadLimit: limit,
		Uploads:     policy,
		Storage:     limits,
		Compression: compression,
		Session:     accounts.SessionOf,
		Opened: func(ctx context.Context, _ string, store *history.Store, log zerolog.Logger) error {
			logCredentials(log, store)
			if extra.beforeStart != nil {
				return extra.beforeStart(ctx, store, log)
			}
			return nil
		},
	}
	group, groupCtx := errgroup.WithContext(ctx)
	registry = tenant.NewRegistry(groupCtx, config.DataDir, opener.Open, log)
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
		defer cancel()
		if err := registry.Shutdown(closeCtx); err != nil {
			log.Error().Err(err).Msg("closing the users' history databases failed")
		}
	}()
	if err := accounts.ApplyPolicy(ctx); err != nil {
		return fmt.Errorf("apply sign-in policy: %w", err)
	}
	users, err := accounts.Users(ctx)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}
	if len(ids) == 0 {
		pending, err := pendingTenant(ctx, controlStore)
		if err != nil {
			return err
		}
		ids = append(ids, pending)
	}
	if err := registry.Load(ctx, ids); err != nil {
		return err
	}
	if err := accounts.FinishRevocations(ctx); err != nil {
		log.Warn().Err(err).Msg("autobrr stays refused for users whose old grants could not be revoked yet")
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
		log.Warn().Msg("No sign-in method is available because no user has a password and OpenID Connect is disabled. Run blabbrr reset-password with the server's --data-dir and --encryption-key-file settings, or restore OpenID Connect.")
	}
	parts := api.Parts{Tenants: registry, ExternalUploads: true, UploadLimit: limit, OIDC: provider, Accounts: accounts, Logins: controlStore.Logins(), Web: dist, Log: log, Stopping: groupCtx.Done()}
	server := &http.Server{
		DisableGeneralOptionsHandler: config.UploadsURL != "",
		Handler:                      api.New(parts, api.Config{Base: base, Public: public, SecureCookies: config.SecureCookies, Version: version}),
		ReadHeaderTimeout:            10 * time.Second,
		MaxHeaderBytes:               64 << 10,
		IdleTimeout:                  3 * time.Minute,
	}

	if provider != nil {
		group.Go(func() error { return provider.Run(groupCtx) })
	}
	group.Go(func() error { return registry.Wait(groupCtx) })
	group.Go(func() error { return expireSessions(groupCtx, accounts, log) })
	group.Go(func() error {
		return extra.autobrr.Serve(groupCtx, tenant.Feeds{Registry: registry, Blocked: accounts.FeedsBlocked}, log)
	})
	group.Go(func() error {
		return extra.irc.Serve(groupCtx, ircserver.Parts{Accounts: accounts, Chat: func(ctx context.Context, user string) (*bouncer.Bouncer, error) {
			runtime, err := registry.Create(ctx, user)
			if err != nil {
				return nil, err
			}
			return runtime.Chat, nil
		}, Log: log})
	})
	group.Go(func() error {
		if extra.alongside != nil {
			extra.alongside(groupCtx)
		}
		return nil
	})
	group.Go(func() error {
		listener, err := (&net.ListenConfig{}).Listen(groupCtx, "tcp", config.Listen)
		if err != nil {
			return err
		}
		log.Info().Str("address", address).Msg("web client ready")
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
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

// expireSessions ends sessions as they run out, so each user's tenant drops
// the notification devices bound to them. It also retries the autobrr
// revocations that earlier password changes left pending.
func expireSessions(ctx context.Context, accounts *auth.Accounts, log zerolog.Logger) error {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := accounts.EndIneligible(ctx); err != nil && ctx.Err() == nil {
				log.Warn().Err(err).Msg("could not end expired sign-ins")
			}
			if err := accounts.FinishRevocations(ctx); err != nil && ctx.Err() == nil {
				log.Warn().Err(err).Msg("autobrr stays refused for users whose old grants could not be revoked yet")
			}
		}
	}
}
