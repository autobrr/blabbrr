package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/lounge"
)

func importLoungeCommand(load func() settings) *cobra.Command {
	var from, user string
	command := &cobra.Command{
		Use:   "import-thelounge",
		Short: "Copy the networks, channels and history of a The Lounge user, while the server is stopped",
		RunE: func(command *cobra.Command, _ []string) error {
			home, err := loungeHome(from)
			if err != nil {
				return err
			}
			report, err := importLounge(command.Context(), load(), lounge.Request{Home: home, User: user, Progress: func(lines int) {
				fmt.Fprintf(command.ErrOrStderr(), "%d messages copied so far\n", lines)
			}})
			if err != nil {
				return err
			}
			printLoungeReport(command.OutOrStdout(), report)
			return nil
		},
	}
	command.Flags().StringVar(&from, "from", "", "folder of The Lounge, the one that holds users and logs (THELOUNGE_HOME, or .thelounge in your home folder)")
	command.Flags().StringVar(&user, "user", "", "The Lounge user to copy (needed when it has more than one)")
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
	disk, err := capacity.Open(ctx, config.DataDir, limits)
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
	request.Database = filepath.Join(config.DataDir, "snug.db")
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
			continue
		}
		fmt.Fprintf(out, "  %s: %s, %s\n", network.Name, counted(network.Channels, "channel"), counted(network.Lines, "message"))
		for _, note := range network.Notes {
			fmt.Fprintf(out, "    %s\n", note)
		}
	}
	if !report.HasHistory {
		fmt.Fprintln(out, "\nThe Lounge has no SQLite history for this user, so the channels start empty.")
	}
	if report.Unreadable > 0 {
		fmt.Fprintf(out, "\n%s of history could not be read and were left out.\n", counted(report.Unreadable, "line"))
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
