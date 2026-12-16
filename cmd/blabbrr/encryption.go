package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/encryption"
	"github.com/s0up4200/blabbrr/internal/history"
)

func encryptionCommand(load func() settings) *cobra.Command {
	root := &cobra.Command{Use: "encryption", Short: "Encryption key subcommands"}
	paths := func() (databaseFile, string, error) {
		config := load()
		db, err := findDatabase(config.DataDir)
		if err != nil {
			return databaseFile{}, "", err
		}
		return db, history.KeyFile(db.path, config.KeyFile), nil
	}
	rotate := &cobra.Command{
		Use:   "rotate-key",
		Short: "Seal every stored credential with a new key",
		Long: `Adds a new key at the top of the key file and seals every stored credential with it.
The old keys stay in the file and keep opening older values. Database backups
taken before the rotation need them, so keep a copy of the current key file for
as long as you keep those backups, stored apart from them. Delete an old key's
line once blabbrr has started and logged it as unused.

Stop blabbrr first. The command refuses to run while the server holds the
database. Only one rotation runs at a time.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, keyFile, err := paths()
			if err != nil {
				return err
			}
			defer db.close()
			report, err := history.RotateKeys(cmd.Context(), db.path, keyFile)
			if errors.Is(err, encryption.ErrKeyFileLocked) {
				return fmt.Errorf("another rotate-key is running: %w", err)
			}
			if err != nil {
				return err
			}
			printRotation(cmd.OutOrStdout(), keyFile, report)
			return nil
		},
	}
	var output string
	generate := &cobra.Command{
		Use:   "generate-key",
		Short: "Print a new key, or write a new key file, for key files blabbrr can't write itself",
		Example: `  blabbrr encryption generate-key --output blabbrr.key
  kubectl create secret generic blabbrr-encryption --from-file=blabbrr.key

  blabbrr encryption generate-key`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output == "" {
				_, err := cmd.OutOrStdout().Write(encryption.EncodeKey(encryption.GenerateKey()))
				return err
			}
			ring, err := encryption.CreateKeyFile(output)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Wrote key %s to %s.\n", ring.CurrentKeyID(), output)
			return err
		},
	}
	generate.Flags().StringVar(&output, "output", "", "write a new key file with mode 0600 to this path instead of printing the key. Fails when the file exists")
	check := &cobra.Command{
		Use:   "check",
		Short: "Open every stored credential of the stopped server with the key file",
		Long: `Opens every stored credential of the stopped server with the key file and
lists the keys the database uses. Point --data-dir at a restored backup to
learn whether a key file still reads it before you delete an old key.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, keyFile, err := paths()
			if err != nil {
				return err
			}
			defer db.close()
			report, err := history.CheckKeys(cmd.Context(), db.path, keyFile)
			if err != nil {
				return err
			}
			return printKeyReport(cmd.OutOrStdout(), report, keyFile)
		},
	}
	root.AddCommand(rotate, generate, check)
	return root
}

func printRotation(out io.Writer, path string, report history.KeyReport) {
	fmt.Fprintf(out, "Added key %s to %s and re-encrypted %d credentials with it.\n", report.Current, path, report.Resealed)
	if len(report.Unreadable) > 0 {
		fmt.Fprintf(out, "%d credentials could not be decrypted and were left as they are. The server logs them at startup.\n", len(report.Unreadable))
	}
	fmt.Fprintln(out, "Database backups taken before this rotation need the old keys, which stay in the key file. Keep a copy of the key file for as long as you keep those backups, stored apart from them.")
	if len(report.Unused) > 0 {
		fmt.Fprintf(out, "No stored credential uses these keys any more: %s. Delete their lines from the key file once blabbrr has started and logged them as unused.\n", strings.Join(report.Unused, ", "))
	}
}

func printKeyReport(out io.Writer, report history.KeyReport, keyFile string) error {
	fmt.Fprintf(out, "Key file %s seals new values with key %s.\n", keyFile, report.Current)
	if len(report.Keys) == 0 {
		fmt.Fprintln(out, "The database holds no encrypted credentials.")
	}
	for _, use := range report.Keys {
		state := "in the key file"
		if !use.Held {
			state = "MISSING from the key file"
		}
		fmt.Fprintf(out, "Key %s seals %d credentials and is %s.\n", use.Key, use.Values, state)
	}
	if len(report.Unreadable) == 0 {
		_, err := fmt.Fprintln(out, "Every credential opens.")
		return err
	}
	for _, owner := range report.Unreadable {
		fmt.Fprintf(out, "Could not decrypt %s.\n", owner)
	}
	return errors.New("some credentials do not open with this key file. Add the old key below the current one, or enter them again in blabbrr")
}

// logCredentials reports the startup pass over the stored credentials.
func logCredentials(log zerolog.Logger, store *history.Store) {
	report, keyFile := store.Credentials(), store.KeyFilePath()
	if err := encryption.CheckKeyFilePermissions(keyFile); err != nil {
		log.Warn().Err(err).Str("key_file", keyFile).Msg("encryption key file is readable or writable by others")
	}
	if report.Generated {
		log.Info().Str("key_file", keyFile).Str("key_id", report.Current).Msg("generated encryption key file. Back it up apart from the database, stored credentials can't be read without it")
	}
	log.Info().Str("key_id", report.Current).Str("key_file", keyFile).Int("resealed", report.Resealed).Int("unreadable", len(report.Unreadable)).Msg("checked encrypted credentials")
	for _, owner := range report.Unreadable {
		log.Warn().Str("name", owner).Msg("stored credential could not be decrypted, enter it again in the settings")
	}
	if missing := report.Missing(); len(missing) > 0 {
		log.Error().Strs("missing_key_ids", missing).Str("key_file", keyFile).Int("unreadable", len(report.Unreadable)).
			Msg("credentials are sealed with keys missing from the key file. Restore the old key file, or add the old key below the current one, to read them again")
	}
	for _, id := range report.Unused {
		log.Info().Str("key_id", id).Str("key_file", keyFile).
			Msg("encryption key is no longer used by the database. Database backups taken before the rotation still need it, so keep a copy of the key file apart from them, then delete this key from the key file")
	}
}

// keyNote tells the owner that a copy of the data folder came without the
// encryption key, and how to run blabbrr from the copy.
func keyNote(config settings, copied string) string {
	keyFile := history.KeyFile(filepath.Join(config.DataDir, databaseName), config.KeyFile)
	return fmt.Sprintf("The encryption key %s is not part of the copy. If the original database contains encrypted credentials, keep the matching key separately. To use it with %q, pass --encryption-key-file or put it there as blabbrr.key. Copies made before the first encryption upgrade can still contain readable credentials.\n", keyFile, copied)
}
