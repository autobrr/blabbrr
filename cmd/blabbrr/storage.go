package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/presets"
)

func storageCommand(load func() settings) *cobra.Command {
	root := &cobra.Command{Use: "storage", Short: "Inspect, back up and verify message history"}
	options := history.CompactOptions{AnnounceSource: presets.AnnounceSource}
	const window = "--days and --recent leave existing blocks compressed. To keep more messages uncompressed, start from an uncompressed source."
	compact := &cobra.Command{
		Use:   "compact DIRECTORY",
		Short: "Create a verified copy with older announcements compressed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var totals history.CompactTotals
			err := copyData(cmd.Context(), load(), args[0], 3, func(ctx context.Context, source, target string, copyFiles func() error) error {
				var err error
				totals, err = history.CompactCopy(ctx, source, target, copyFiles, options)
				return err
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Verified the new copy. Compressed %d messages in %d blocks. Your original history is still in place.\n%s\n%s", totals.Messages, totals.Blocks, window, keyNote(load(), args[0]))
			return err
		},
	}
	compact.Long = compact.Short + ".\n\n" + window
	compact.Flags().BoolVar(&options.All, "all", false, "include chats and direct messages")
	compact.Flags().IntVar(&options.Days, "days", history.DefaultCompressionDays, "skip messages from the last N days")
	compact.Flags().IntVar(&options.Recent, "recent", history.DefaultRecentMessages, "skip the newest N messages per conversation")
	root.AddCommand(compact,
		&cobra.Command{Use: "progress", Short: "Check background compression without scanning message text or uploads", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := findDatabase(load().DataDir)
			if err != nil {
				return err
			}
			defer db.close()
			indexes, blocks, err := history.CompressionProgress(cmd.Context(), db.path)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Compression indexes: %s\nCompressed blocks: %d\n", indexes, blocks)
			return err
		}},
		&cobra.Command{Use: "inspect", Short: "Count database, search index and upload bytes", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			dir := load().DataDir
			db, err := findDatabase(dir)
			if err != nil {
				return err
			}
			defer db.close()
			usage, err := history.Inspect(cmd.Context(), db.path)
			if err != nil {
				return err
			}
			uploads, err := walkUploads(cmd.Context(), dir, "", load().KeyFile)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), `Database file    %12d bytes
Write-ahead log  %12d bytes
Message rows     %12d bytes
History blocks   %12d bytes
Search indexes   %12d bytes
Other indexes    %12d bytes
Other tables     %12d bytes
Reusable pages   %12d bytes
Uploads          %12d bytes
Compressed       %12d messages
Compression indexes  %s
`, usage.Database, usage.WAL, usage.Messages, usage.Blocks, usage.Search, usage.Indexes, usage.Other, usage.Reusable, uploads, usage.Packed, usage.Compression)
			return err
		}},
		&cobra.Command{Use: "backup DIRECTORY", Short: "Copy the stopped server's database and uploads into a new directory", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			if err := copyData(cmd.Context(), load(), args[0], 1, history.Backup); err != nil {
				return err
			}
			_, err := fmt.Fprint(cmd.OutOrStdout(), "Copied uploads and verified the backup database.\n", keyNote(load(), args[0]))
			return err
		}},
		&cobra.Command{Use: "verify", Short: "Check the stopped server's database and search indexes", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := findDatabase(load().DataDir)
			if err != nil {
				return err
			}
			defer db.close()
			if err := history.Verify(cmd.Context(), db.path); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Database and search checks passed.")
			return err
		}},
	)
	return root
}

func copyData(ctx context.Context, config settings, target string, copies int64, write func(context.Context, string, string, func() error) error) (err error) {
	src, err := filepath.Abs(config.DataDir)
	if err != nil {
		return err
	}
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	dst, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dst))
	if err != nil {
		return err
	}
	dst = filepath.Join(parent, filepath.Base(dst))
	relative, err := filepath.Rel(src, dst)
	if err != nil || filepath.IsLocal(relative) {
		return errors.New("choose a new backup directory outside the data directory")
	}
	limits, err := config.spaceLimits()
	if err != nil {
		return err
	}
	source, err := findDatabase(src)
	if err != nil {
		return err
	}
	defer source.close()
	disk, err := capacity.ForDatabase(ctx, source.path, limits)
	if err != nil {
		return err
	}
	usage, err := disk.Report()
	if err != nil {
		return err
	}
	if err = capacity.Require(parent, usage.Database*copies+usage.Files+limits.Reserve); err != nil {
		return fmt.Errorf("allow room for the database, working space, uploads and free disk reserve: %w", err)
	}
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("choose a new backup directory: %w", fs.ErrExist)
	}
	staging, err := os.MkdirTemp(parent, ".blabbrr-copy-*")
	if err != nil {
		return fmt.Errorf("create the backup directory: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(staging))
		}
	}()
	temp := filepath.Join(staging, databaseName)
	if err := write(ctx, source.path, temp, func() error {
		if err := capacity.Require(staging, usage.Files+limits.Reserve); err != nil {
			return err
		}
		_, err := walkUploads(ctx, src, staging, config.KeyFile)
		return err
	}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := capacity.Require(staging, limits.Reserve); err != nil {
		return err
	}
	db, err := os.OpenFile(temp, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(db.Sync(), db.Close()); err != nil {
		return fmt.Errorf("flush database copy: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(staging, dst)
}

func walkUploads(ctx context.Context, source, target, keyFile string) (int64, error) {
	path := filepath.Join(source, "uploads")
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, errors.New("expected an uploads directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var keys []fs.FileInfo
	for _, file := range []string{filepath.Join(source, history.KeyFileName), keyFile} {
		if file == "" {
			continue
		}
		stat, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("check whether the encryption key is in uploads: %w", err)
		}
		keys = append(keys, stat)
	}
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		dst := filepath.Join(target, "uploads", filepath.FromSlash(name))
		if d.IsDir() {
			if target != "" {
				return os.Mkdir(dst, 0700)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("found a link or special file in uploads")
		}
		for _, key := range keys {
			if os.SameFile(info, key) {
				return errors.New("the encryption key is in uploads. Move it outside uploads and update --encryption-key-file before copying")
			}
		}
		total += info.Size()
		if target == "" {
			return nil
		}
		return copyUpload(root, filepath.FromSlash(name), dst, info.Size())
	})
	return total, err
}

func copyUpload(root *os.Root, name, target string, size int64) (err error) {
	source, err := root.Open(name)
	if err != nil {
		return err
	}
	defer source.Close()
	dest, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dest.Close()) }()
	n, err := io.Copy(dest, source)
	if err != nil {
		return err
	}
	if n != size {
		return errors.New("an upload changed while copying")
	}
	return dest.Sync()
}
