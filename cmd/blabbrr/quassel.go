package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/quassel"
)

const quasselDatabase = "quassel-storage.sqlite"

func importQuasselCommand(load func() settings) *cobra.Command {
	var from, user string
	var compress bool
	var workers int
	var pg backlog.Postgres
	command := &cobra.Command{
		Use:   "import-quassel",
		Args:  cobra.NoArgs,
		Short: "Copy the networks, channels and history of a Quassel user, while both servers are stopped",
		RunE: func(command *cobra.Command, _ []string) error {
			if workers < 0 || workers > quassel.MaxWorkers {
				return fmt.Errorf("--workers must be between 1 and %d", quassel.MaxWorkers)
			}
			config := load()
			policy, err := compressionOptions(config.HistoryCompression)
			if err != nil {
				return err
			}
			if !compress {
				policy = nil
			}
			source, err := openQuasselAccount(command.Context(), from, pg, user)
			if err != nil {
				return err
			}
			report, err := importQuassel(command.Context(), config, quassel.Request{Source: source, Compression: policy, Workers: workers, Progress: quasselProgress(command.ErrOrStderr())})
			if err := errors.Join(err, source.Close()); err != nil {
				return err
			}
			printQuasselReport(command.OutOrStdout(), report)
			return nil
		},
	}
	f := command.Flags()
	f.StringVar(&from, "from", "", "Quassel's "+quasselDatabase+", or the folder that holds it")
	f.StringVar(&user, "user", "", "Quassel user to copy (needed when it has more than one)")
	f.BoolVar(&compress, "compress", true, "use the history compression setting while copying (pass --compress=false to skip)")
	f.IntVar(&workers, "workers", 0, "how many readers and compressors run at once, from 1 to 6; fewer use less memory (default half of the processor cores)")
	postgresFlags(command, &pg)
	command.AddCommand(quasselHistoryCommand(load))
	return command
}

func quasselHistoryCommand(load func() settings) *cobra.Command {
	var pg backlog.Postgres
	command := archiveCommand(load, "history", "Quassel", func(ctx context.Context, path string, selected backlog.Selection) (*backlog.Snapshot, error) {
		if pg.Socket != "" {
			return backlog.OpenQuasselPostgres(ctx, pg, selected)
		}
		if path == "" {
			return nil, errQuasselSource
		}
		return backlog.OpenQuassel(ctx, path, selected)
	})
	postgresFlags(command, &pg)
	return command
}

var errQuasselSource = errors.New("choose --from or a local --pg-socket and --pg-database")

func postgresFlags(command *cobra.Command, pg *backlog.Postgres) {
	f := command.Flags()
	f.StringVar(&pg.Socket, "pg-socket", "", "absolute socket directory for a local, restored PostgreSQL copy")
	f.Uint16Var(&pg.Port, "pg-port", 5432, "port number of the local PostgreSQL socket")
	f.StringVar(&pg.Database, "pg-database", "", "name of the restored PostgreSQL database")
	f.StringVar(&pg.Role, "pg-role", "", "Local PostgreSQL role (defaults to your OS username)")
	command.MarkFlagsOneRequired("from", "pg-socket")
	command.MarkFlagsRequiredTogether("pg-socket", "pg-database")
	for _, flag := range []string{"pg-socket", "pg-port", "pg-database", "pg-role"} {
		command.MarkFlagsMutuallyExclusive("from", flag)
	}
}

func openQuasselAccount(ctx context.Context, from string, pg backlog.Postgres, user string) (*backlog.QuasselAccount, error) {
	var source *backlog.QuasselAccount
	var err error
	switch {
	case pg.Socket != "":
		source, err = backlog.OpenQuasselPostgresAccount(ctx, pg, user)
	case from == "":
		return nil, errQuasselSource
	default:
		if info, statErr := os.Stat(from); statErr == nil && info.IsDir() {
			from = filepath.Join(from, quasselDatabase)
		}
		source, err = backlog.OpenQuasselAccount(ctx, from, user)
	}
	if _, ok := errors.AsType[*backlog.QuasselUserError](err); ok {
		return nil, fmt.Errorf("%w; pick one with --user", err)
	}
	return source, err
}

func importQuassel(ctx context.Context, config settings, request quassel.Request) (_ quassel.Report, err error) {
	target, err := prepareMigration(ctx, config)
	if err != nil {
		return quassel.Report{}, err
	}
	defer func() { err = errors.Join(err, target.close()) }()
	request.Database, request.KeyFile, request.CheckSpace = target.database, config.KeyFile, target.checkSpace
	report, err := quassel.Import(ctx, request)
	if errors.Is(err, history.ErrInUse) {
		return quassel.Report{}, errServerRunning
	}
	return report, err
}

func quasselProgress(out io.Writer) func(quassel.Stage, int64, int64) {
	var last time.Time
	return func(stage quassel.Stage, done, total int64) {
		if now := time.Now(); now.Sub(last) >= 5*time.Second {
			if !last.IsZero() {
				switch stage {
				case quassel.StageMeasure:
					fmt.Fprintf(out, "Measuring the Quassel history: %d%%\n", done*100/max(total, 1))
				case quassel.StageCopy:
					fmt.Fprintf(out, "Copied %d of %d messages\n", done, total)
				case quassel.StageIndex:
					fmt.Fprintf(out, "Building the search and history indexes: %d of %d done\n", done, total)
				}
			}
			last = now
		}
	}
}

func printQuasselReport(out io.Writer, report quassel.Report) {
	fmt.Fprintf(out, "Copied %s and %s from the Quassel user %q.\n\n",
		counted(report.Imported(), "network"), counted(report.Lines, "message"), report.User)
	taken := false
	for _, network := range report.Networks {
		if network.Skipped != "" {
			fmt.Fprintf(out, "  %s: skipped, %s\n", network.Name, network.Skipped)
			taken = true
			continue
		}
		fmt.Fprintf(out, "  %s: %s, %s\n", network.Name, counted(network.Channels, "channel"), counted(network.Lines, "message"))
		for _, note := range network.Notes {
			fmt.Fprintf(out, "    %s\n", note)
		}
	}
	if report.Unsupported > 0 {
		fmt.Fprintf(out, "\n%s left out because blabbrr cannot show them.\n", counted(report.Unsupported, "history row"))
	}
	if taken {
		fmt.Fprintln(out, "\nUse import-quassel history to copy the messages of a skipped network.")
	}
	if report.Imported() > 0 {
		fmt.Fprintln(out, "\nKeep Quassel Core stopped when you start blabbrr, so the two do not sign in with the same nick.")
	}
}
