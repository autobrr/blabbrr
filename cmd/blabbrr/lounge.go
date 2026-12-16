package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/lounge"
)

func importLoungeCommand(load func() settings) *cobra.Command {
	var from, user string
	var compress bool
	command := &cobra.Command{
		Use:   "import-thelounge",
		Args:  cobra.NoArgs,
		Short: "Copy the networks, channels and history of a The Lounge user, while the server is stopped",
		RunE: func(command *cobra.Command, _ []string) error {
			home, err := loungeHome(from)
			if err != nil {
				return err
			}
			config := load()
			policy, err := compressionOptions(config.HistoryCompression)
			if err != nil {
				return err
			}
			if !compress {
				policy = nil
			}
			report, err := importLounge(command.Context(), config, lounge.Request{Home: home, User: user, Compression: policy, Progress: func(lines int) {
				fmt.Fprintf(command.ErrOrStderr(), "%d messages copied so far\n", lines)
			}})
			if err != nil {
				return err
			}
			printLoungeReport(command.OutOrStdout(), report)
			return nil
		},
	}
	command.Flags().BoolVar(&compress, "compress", true, "use the history compression setting while copying (pass --compress=false to skip)")
	command.Flags().StringVar(&from, "from", "", "folder of The Lounge, the one that holds users and logs (THELOUNGE_HOME, or .thelounge in your home folder)")
	command.Flags().StringVar(&user, "user", "", "The Lounge user to copy (needed when it has more than one)")
	command.AddCommand(loungeHistoryCommand(load))
	return command
}

func loungeHistoryCommand(load func() settings) *cobra.Command {
	var o archiveOptions
	var uuid string
	command := &cobra.Command{
		Use:   "history",
		Short: "Preview or copy history from one network in a user's The Lounge SQLite backup",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			open := func(ctx context.Context, path string, _ backlog.Selection) (*backlog.Snapshot, error) {
				source, err := backlog.OpenLounge(ctx, path, uuid)
				if choices, ok := errors.AsType[*backlog.LoungeSelectionError](err); ok && !o.json {
					for _, id := range slices.Sorted(maps.Keys(choices.Networks)) {
						fmt.Fprintf(cmd.ErrOrStderr(), "--network %q  %s\n", id, counted(choices.Networks[id], "row"))
					}
					fmt.Fprintf(cmd.ErrOrStderr(), "%d unassigned rows\n", choices.Unassigned)
				}
				return source, err
			}
			return o.run(cmd.Context(), load(), open, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	o.flags(command)
	command.Flags().StringVar(&uuid, "network", "", "source network UUID in the log. Omit to see the choices")
	command.MarkFlagsOneRequired("from")
	return command
}

func loungeHome(given string) (string, error) {
	if home := cmp.Or(given, os.Getenv("THELOUNGE_HOME")); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find your home folder (pass --from): %w", err)
	}
	return filepath.Join(home, ".thelounge"), nil
}

func importLounge(ctx context.Context, config settings, request lounge.Request) (lounge.Report, error) {
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return lounge.Report{}, fmt.Errorf("create data folder: %w", err)
	}
	limits, err := config.spaceLimits()
	if err != nil {
		return lounge.Report{}, err
	}
	db, err := findDatabase(config.DataDir)
	if err != nil {
		return lounge.Report{}, err
	}
	defer db.close()
	request.Database = db.path
	disk, err := capacity.ForDatabase(ctx, db.path, limits)
	if err != nil {
		return lounge.Report{}, err
	}
	request.CheckSpace = func(space history.ImportSpace) error {
		report, err := disk.Report()
		if err != nil {
			return err
		}
		database := cmp.Or(space.Database, report.Database+space.Additional)
		if limits.Storage > 0 && database > limits.Storage-report.Files {
			return fmt.Errorf("import exceeds --storage-budget: %w", capacity.ErrSpace)
		}
		return capacity.Require(config.DataDir, limits.Reserve+space.Additional)
	}
	request.KeyFile = config.KeyFile
	report, err := lounge.Import(ctx, request)
	switch {
	case errors.Is(err, history.ErrInUse):
		return lounge.Report{}, errors.New("blabbrr is running on this data folder; stop it, run the import again, then start it")
	case errors.Is(err, lounge.ErrNoHome):
		return lounge.Report{}, fmt.Errorf("%s has no The Lounge users; pass its folder with --from", request.Home)
	case errors.Is(err, lounge.ErrAskUser), errors.Is(err, lounge.ErrNoUser):
		return lounge.Report{}, fmt.Errorf("%w; pick one with --user", err)
	}
	return report, err
}

func printLoungeReport(out io.Writer, report lounge.Report) {
	fmt.Fprintf(out, "Copied %s and %s from the The Lounge user %q.\n\n",
		counted(report.Imported(), "network"), counted(report.Lines, "message"), report.User)
	for _, network := range report.Networks {
		if network.Skipped != "" {
			fmt.Fprintf(out, "  %s: skipped, %s\n", network.Name, network.Skipped)
			if network.Rows > 0 {
				fmt.Fprintf(out, "    History UUID %q (%s).\n", network.UUID, counted(network.Rows, "row"))
			}
			continue
		}
		fmt.Fprintf(out, "  %s: %s, %s\n", network.Name, counted(network.Channels, "channel"), counted(network.Lines, "message"))
		for _, note := range network.Notes {
			fmt.Fprintf(out, "    %s\n", note)
		}
	}
	if !report.HasHistory {
		fmt.Fprintln(out, "\nThe Lounge has no SQLite history for this user, so the channels start empty.")
	} else {
		fmt.Fprintf(out, "\n%d history rows. %d copied, %d skipped, %d unsupported, %d unreadable, %d unassigned.\n", report.Rows, report.Lines, report.Skipped, report.Unsupported, report.Unreadable, report.Unassigned)
		for _, id := range slices.Sorted(maps.Keys(report.Unmapped)) {
			fmt.Fprintf(out, "  UUID %q has no network settings (%s).\n", id, counted(report.Unmapped[id], "row"))
		}
		if report.Skipped > 0 || len(report.Unmapped) > 0 {
			fmt.Fprintln(out, "Use import-thelounge history with a standalone log backup to preview these rows and choose their destination.")
		}
	}
	if report.Unreadable > 0 {
		fmt.Fprintf(out, "\n%s of history could not be read.\n", counted(report.Unreadable, "line"))
	}
	if report.Imported() > 0 {
		fmt.Fprintln(out, "\nStop The Lounge before you start blabbrr, so the two do not sign in with the same nick.")
	}
}

func counted(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", count, noun)
}
