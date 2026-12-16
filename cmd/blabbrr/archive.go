package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

type archiveOptions struct {
	from, output        string
	skip                []string
	into                int64
	selection           backlog.Selection
	importOptions       history.ImportOptions
	resume, empty, json bool
}

type snapshotReader func(context.Context, string, backlog.Selection) (*backlog.Snapshot, error)

func archiveCommand(load func() settings, format string, open snapshotReader) *cobra.Command {
	var o archiveOptions
	cmd := &cobra.Command{
		Use:   "import-" + format,
		Short: "Preview one " + format + " network or write its history to a separate, verified data directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return o.run(cmd.Context(), load(), open, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	o.flags(cmd)
	f := cmd.Flags()
	f.Int64Var(&o.selection.User, "user", 0, "source user ID (required for multiple users)")
	f.Int64Var(&o.selection.Network, "network", 0, "source network ID (required for multiple networks)")
	return cmd
}

func (o *archiveOptions) flags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&o.from, "from", "", "standalone SQLite snapshot")
	f.Int64Var(&o.into, "into", 0, "Blabbrr network ID to match conversations by IRC name in the copy")
	f.StringVar(&o.importOptions.IntoName, "into-name", "", "use an existing blabbrr network with this exact name in the copy")
	f.StringVar(&o.importOptions.Name, "name", "", "name for a new disconnected archive network")
	f.StringVar(&o.importOptions.Overlap, "overlap", "", "overlapping messages: match repeated occurrences one for one, or keep every occurrence")
	f.StringArrayVar(&o.skip, "skip-events", nil, "skip join, part, quit, nick, kick, mode or topic. Repeat or separate with commas. Use activity for all seven")
	f.BoolVar(&o.importOptions.Compress, "compress", true, "use the history compression setting while copying (pass --compress=false to skip)")
	f.BoolVar(&o.empty, "empty", false, "start with an empty database instead of copying --data-dir")
	f.StringVar(&o.output, "output", "", "write a verified copy to this new directory. Without this option, only preview")
	f.BoolVar(&o.resume, "resume", false, "continue an interrupted copy with the same snapshot and options")
	f.BoolVar(&o.json, "json", false, "print only aggregate counts and an estimated size as JSON")
}

func (o archiveOptions) run(ctx context.Context, config settings, open snapshotReader, out, diagnostics io.Writer) (err error) {
	if runtime.GOOS == "windows" && o.output != "" {
		return errors.New("use --output on Linux, macOS or BSD. Windows supports import previews only")
	}
	if o.resume && o.output == "" {
		return errors.New("pass --output with --resume")
	}
	if o.empty && (o.into != 0 || o.importOptions.IntoName != "") {
		return errors.New("an empty database has no networks to import into")
	}
	if o.selection.User < 0 || o.selection.Network < 0 {
		return errors.New("source IDs must be positive")
	}
	compression, err := compressionOptions(config.HistoryCompression)
	if err != nil {
		return err
	}
	o.importOptions.Compress = o.importOptions.Compress && compression != nil
	if o.importOptions.Compress && !compression.All {
		o.importOptions.AnnounceSource = compression.AnnounceSource
	}
	o.importOptions.Into = domain.NetworkID(o.into)
	o.importOptions.Skip, err = domain.ParseEvents(o.skip)
	if err != nil {
		return err
	}
	source, err := open(ctx, o.from, o.selection)
	if err != nil {
		if choices, ok := errors.AsType[*backlog.SelectionError](err); ok && !o.json {
			for _, choice := range choices.Options {
				fmt.Fprintf(diagnostics, "--%s %d  %q\n", choices.Field, choice.ID, choice.Name)
			}
		}
		return err
	}
	defer func() { err = errors.Join(err, source.Close()) }()
	var db databaseFile
	if !o.empty {
		db, err = findDatabase(config.DataDir)
		if err != nil {
			return err
		}
		defer db.close()
		if _, err := os.Lstat(db.path); errors.Is(err, os.ErrNotExist) {
			return errors.New("set --data-dir to an existing blabbrr directory or use --empty to start a new one")
		}
	}
	p, err := history.PreviewImport(ctx, db.path, source.Archive, source, o.importOptions)
	if err != nil {
		return err
	}
	printPlan := func() {
		if p.Network == 0 {
			fmt.Fprintf(out, "New disconnected network %q\n", p.Name)
		} else {
			fmt.Fprintf(out, "Destination network %d %q\n", p.Network, p.Name)
		}
		printArchiveReport(out, p.Report)
	}
	if !o.json && !o.resume {
		printPlan()
	}
	if o.output != "" {
		if err := p.Check(); err != nil {
			return err
		}
		id, err := o.copy(ctx, config, db.path, p)
		if err != nil {
			return err
		}
		if !o.json {
			if o.resume {
				printPlan()
			}
			fmt.Fprintf(out, "Verified the copy in %q. Destination network ID %d. Your original data is still in place.\n", o.output, id)
			if !o.empty {
				fmt.Fprint(out, keyNote(config, o.output))
			}
		}
	} else if !o.json {
		if p.Report.Overlap > 0 && o.importOptions.Overlap == "" {
			fmt.Fprintln(out, "These counts assume --overlap match. Choose match or keep before copying. Use --name without --into to create a separate archive.")
		}
		fmt.Fprintln(out, "Preview only. Pass --output with a new directory to write the copy.")
	}
	if o.json {
		if err := json.MarshalWrite(out, p.Report, json.Deterministic(true)); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out)
	}
	return err
}

func printArchiveReport(w io.Writer, r history.ImportReport) {
	fmt.Fprintf(w, "%d conversations (%d new), %d rows, %d unassigned\n", r.Buffers, r.NewBuffers, r.Scanned, r.Unassigned)
	if r.OtherNetworks > 0 {
		fmt.Fprintf(w, "%d rows belong to other networks in the snapshot.\n", r.OtherNetworks)
	}
	fmt.Fprintln(w, "Kind          Copy       Skip    Present  Processed    Unsupported")
	printCounts := func(label string, n history.ImportCounts) {
		fmt.Fprintf(w, "%-10s %7d %10d %10d %10d %14d\n", label, n.Added, n.Skipped, n.Existing, n.Processed, n.Unsupported)
	}
	for _, k := range []domain.MessageKind{domain.KindMessage, domain.KindAction, domain.KindNotice, domain.KindError, domain.KindJoin, domain.KindPart, domain.KindQuit, domain.KindNick, domain.KindMode, domain.KindTopic, domain.KindKick, "unsupported"} {
		if found, ok := r.ByKind[k]; ok {
			printCounts(string(k), found)
		}
	}
	printCounts("Total", r.Total)
	fmt.Fprintf(w, "%d overlapping rows, %d possible matches, %d saved message IDs would change in the copy.\n", r.Overlap, r.Matches, r.Renumbered)
	fmt.Fprintf(w, "Estimated additional history space %d bytes, plus a copy of the database, uploads and working space.\n", r.Estimate)
}

func (o archiveOptions) copy(ctx context.Context, config settings, path string, p *history.ImportPlan) (domain.NetworkID, error) {
	dest, err := filepath.Abs(o.output)
	if err != nil {
		return 0, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return 0, err
	}
	dest = filepath.Join(parent, filepath.Base(dest))
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return 0, errors.New("choose a new output directory")
	}
	limits, err := config.spaceLimits()
	if err != nil {
		return 0, err
	}
	var original, uploads int64
	if !o.empty {
		data, err := filepath.Abs(config.DataDir)
		if err != nil {
			return 0, err
		}
		data, err = filepath.EvalSymlinks(data)
		if err != nil {
			return 0, err
		}
		if relative, err := filepath.Rel(data, dest); err != nil || filepath.IsLocal(relative) {
			return 0, errors.New("choose an output directory outside --data-dir")
		}
		info, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		original = info.Size()
		uploads, err = walkUploads(ctx, data, "", config.KeyFile)
		if err != nil {
			return 0, err
		}
	}
	stage := dest + ".partial"
	file := filepath.Join(stage, "history.db")
	stamp := filepath.Join(stage, "snapshot")
	publish := filepath.Join(stage, "work-"+p.Signature())
	if !o.resume {
		if err := capacity.Require(parent, original+uploads+limits.Reserve+(32<<20)); err != nil {
			return 0, err
		}
		if err := os.Mkdir(stage, 0700); err != nil {
			return 0, fmt.Errorf("create staging directory (use --resume for an interrupted import): %w", err)
		}
	}
	info, err := os.Lstat(stage)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return 0, errors.New("expected a private staging directory at --output with the .partial suffix")
	}
	handle, err := os.Open(stage)
	if err != nil {
		return 0, err
	}
	defer handle.Close()
	if err := lockDirectory(handle, o.resume); err != nil {
		return 0, err
	}
	if o.resume {
		info, err = os.Lstat(stamp)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(p.Signature())) {
			return 0, errors.New("missing or damaged import signature")
		}
		digest, err := os.ReadFile(stamp)
		if err != nil || string(digest) != p.Signature() {
			return 0, errors.New("resume with the same database, snapshot and import options")
		}
		if info, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
			o.resume = false
		} else if err != nil || !info.Mode().IsRegular() {
			return 0, errors.New("expected a regular import checkpoint")
		}
		if err := os.RemoveAll(publish); err != nil {
			return 0, err
		}
	} else if err := os.WriteFile(stamp, []byte(p.Signature()), 0600); err != nil {
		return 0, err
	}
	if err := os.Mkdir(publish, 0700); err != nil {
		return 0, err
	}
	defer os.RemoveAll(publish)
	available := func(needed int64) error {
		size := int64(0)
		for _, suffix := range []string{"", "-wal"} {
			if info, err := os.Lstat(file + suffix); err == nil {
				if !info.Mode().IsRegular() {
					return errors.New("expected a regular staging file")
				}
				size += info.Size()
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if limits.Storage > 0 && max(original, size)+uploads+needed > limits.Storage {
			return fmt.Errorf("storage budget: %w", capacity.ErrSpace)
		}
		return capacity.Require(parent, uploads+needed+limits.Reserve+max(original-size, 0))
	}
	id, err := p.Write(ctx, history.CopyOptions{Target: file, Scratch: publish, Resume: o.resume, CheckSpace: available, CopyFiles: func() error {
		if err := available(0); err != nil {
			return err
		}
		if o.empty {
			return nil
		}
		_, err := walkUploads(ctx, config.DataDir, publish, config.KeyFile)
		return err
	}})
	if err != nil {
		if _, stat := os.Lstat(file); errors.Is(stat, os.ErrNotExist) {
			err = errors.Join(err, os.Remove(publish), os.Remove(stamp), os.Remove(stage))
		}
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	db, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	if err := errors.Join(db.Sync(), db.Close()); err != nil {
		return 0, err
	}
	if err := os.Link(file, filepath.Join(publish, databaseName)); err != nil {
		return 0, err
	}
	if err := os.Rename(publish, dest); err != nil {
		return 0, err
	}
	if err := os.Remove(file); err != nil {
		return 0, fmt.Errorf("copy published, remove the extra link in %q: %w", stage, err)
	}
	if err := errors.Join(os.Remove(stamp), os.Remove(stage)); err != nil {
		return 0, fmt.Errorf("copy published, check the staging directory %q: %w", stage, err)
	}
	return id, nil
}

func quasselCommand(load func() settings) *cobra.Command {
	var pg backlog.Postgres
	cmd := archiveCommand(load, "quassel", func(ctx context.Context, path string, selected backlog.Selection) (*backlog.Snapshot, error) {
		if pg.Socket != "" {
			return backlog.OpenQuasselPostgres(ctx, pg, selected)
		}
		if path == "" {
			return nil, errors.New("choose --from or a local --pg-socket and --pg-database")
		}
		return backlog.OpenQuassel(ctx, path, selected)
	})
	f := cmd.Flags()
	f.StringVar(&pg.Socket, "pg-socket", "", "absolute socket directory for a local, restored PostgreSQL copy")
	f.Uint16Var(&pg.Port, "pg-port", 5432, "port number of the local PostgreSQL socket")
	f.StringVar(&pg.Database, "pg-database", "", "name of the restored PostgreSQL database")
	f.StringVar(&pg.Role, "pg-role", "", "Local PostgreSQL role (defaults to your OS username)")
	cmd.MarkFlagsOneRequired("from", "pg-socket")
	cmd.MarkFlagsRequiredTogether("pg-socket", "pg-database")
	for _, flag := range []string{"pg-socket", "pg-port", "pg-database", "pg-role"} {
		cmd.MarkFlagsMutuallyExclusive("from", flag)
	}
	return cmd
}
