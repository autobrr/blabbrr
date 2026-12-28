package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type CopyOptions struct {
	Target     string
	Scratch    string
	Resume     bool
	CheckSpace func(int64) error
	CopyFiles  func() error
}

type copyJob struct {
	cutoff    time.Time
	plan      *ImportPlan
	options   CopyOptions
	base, db  *sql.DB
	network   domain.NetworkID
	room      int
	committed domain.MessageID
}

func (p *ImportPlan) Write(ctx context.Context, options CopyOptions) (domain.NetworkID, error) {
	if err := p.Check(); err != nil {
		return 0, err
	}
	j := copyJob{plan: p, options: options}
	run := func(base *sql.DB) error {
		j.base = base
		key, err := p.jobKey(ctx)
		if err != nil {
			return err
		}
		if key != p.key {
			return errors.New("the data directory or selection changed after preview")
		}
		if err := j.start(ctx); err != nil {
			return err
		}
		if err := withExclusiveStore(ctx, options.Target, func(db *sql.DB) error {
			j.db = db
			return j.importAll(ctx, p.source)
		}); err != nil {
			return err
		}
		if err := Verify(ctx, options.Target); err != nil {
			return fmt.Errorf("verify imported history: %w", err)
		}
		if options.CopyFiles != nil {
			return options.CopyFiles()
		}
		return nil
	}
	var err error
	if p.basePath != "" {
		err = withLockedStore(ctx, p.basePath, false, run)
	} else {
		err = run(nil)
	}
	if err != nil {
		return 0, err
	}
	return j.network, nil
}

func (j *copyJob) start(ctx context.Context) error {
	p, target := j.plan, j.options.Target
	if j.options.Resume {
		if err := existingStore(target); err != nil {
			return err
		}
		if j.base == nil {
			return nil
		}
		original, err := os.Stat(p.basePath)
		if err != nil {
			return err
		}
		copyInfo, err := os.Stat(target)
		if err != nil {
			return err
		}
		if os.SameFile(original, copyInfo) {
			return errors.New("the original database cannot be an import target")
		}
		return nil
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return errors.New("choose a new destination file")
	}
	if err := j.space(p.Report.Estimate); err != nil {
		return err
	}
	parent := j.options.Scratch
	if parent == "" {
		parent = filepath.Dir(target)
	}
	dir, err := os.MkdirTemp(parent, ".prepare-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	seed := filepath.Join(dir, "seed.db")
	if j.base != nil {
		if err := copyDatabase(ctx, j.base, seed); err != nil {
			return err
		}
	} else if err := createArchive(ctx, seed); err != nil {
		return err
	}
	if err := withExclusiveStore(ctx, seed, func(db *sql.DB) error {
		j.db = db
		return j.prepare(ctx)
	}); err != nil {
		return err
	}
	return os.Link(seed, target)
}

func createArchive(ctx context.Context, path string) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if err := registerFunctions(); err != nil {
		return err
	}
	db, err := openOffline(path)
	if err != nil {
		return err
	}
	return errors.Join(migrate(ctx, db), db.Close())
}

func (j *copyJob) space(bytes int64) error {
	if j.options.CheckSpace == nil {
		return nil
	}
	return j.options.CheckSpace(bytes + 32<<20)
}

func (j *copyJob) importAll(ctx context.Context, src ArchiveSource) error {
	var key string
	var cutoff, estimate int64
	err := j.db.QueryRowContext(ctx, "SELECT signature,network,room,committed,cutoff,estimate FROM import_state WHERE id=1").Scan(&key, &j.network, &j.room, &j.committed, &cutoff, &estimate)
	if err != nil {
		return fmt.Errorf("read the import checkpoint: %w", err)
	}
	if key != j.plan.key {
		return errors.New("the snapshot, original data or options changed. Resume with the same input or use a new output directory")
	}
	j.cutoff = time.UnixMilli(cutoff).UTC()
	j.plan.Report.Estimate = estimate
	if j.room == -1 {
		return j.reconcile(ctx)
	}
	if j.room < 0 || j.room > len(j.plan.rooms) || j.committed < 0 {
		return errors.New("invalid import checkpoint")
	}
	if j.plan.Report.Total.Added >= 250000 {
		if _, err := j.db.ExecContext(ctx, "PRAGMA wal_autocheckpoint=8192;PRAGMA cache_size=-49152"); err != nil {
			return err
		}
	}
	if j.plan.options.Compress {
		if err := indexBlocks(ctx, j.db); err != nil {
			return err
		}
	}
	// SQLite saves a page before a message changes it. In memory that takes a
	// third less time than in a temporary file.
	if _, err := j.db.ExecContext(ctx, "PRAGMA temp_store=MEMORY"); err != nil {
		return err
	}
	if j.plan.options.Compress {
		if err := j.collectCompressed(ctx); err != nil {
			return err
		}
	}
	for i, r := range j.plan.rooms {
		if r.room.Kind == "" {
			continue
		}
		var w roomWriter
		w.job = j
		w.room = r
		w.number = i
		err := j.db.QueryRowContext(ctx, "SELECT buffer_id,first_id FROM import_rooms WHERE position=?", i).Scan(&w.id, &w.first)
		if err != nil {
			return err
		}
		if i >= j.room {
			if err := w.write(ctx, src); err != nil {
				return fmt.Errorf("import conversation %d: %w", r.room.ID, err)
			}
		}
	}
	if err := j.reconcile(ctx); err != nil {
		return err
	}
	if err := j.references(ctx); err != nil {
		return err
	}
	if j.plan.options.Compress || j.plan.Report.Renumbered > 0 {
		if err := j.space(0); err != nil {
			return err
		}
		if err := indexGroups(ctx, j.db); err != nil {
			return err
		}
		if _, err := j.db.ExecContext(ctx, "DELETE FROM history_group_queue"); err != nil {
			return err
		}
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if len(j.plan.labels) > 0 {
		if _, err := tx.ExecContext(ctx, trackNames); err != nil {
			return err
		}
	}
	if j.plan.Report.Total.Added > 0 {
		if err := releaseUnusedIDs(ctx, tx, j.network); err != nil {
			return err
		}
	}
	if j.plan.Report.Renumbered > 0 {
		if err := j.moveElsewhere(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DROP TABLE import_rooms; DROP TABLE import_moves; DROP TABLE import_replies; UPDATE import_state SET room=-1,committed=0,remapped=0"); err != nil {
		return err
	}
	return tx.Commit()
}

func (j *copyJob) reconcile(ctx context.Context) error {
	for _, r := range j.plan.rooms {
		if r.room.Kind == "" {
			continue
		}
		var count int64
		err := j.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM message_log WHERE buffer_id=b.id)
 FROM buffers b JOIN history_imports h ON h.buffer_id=b.id WHERE b.network_id=? AND b.folded=? AND h.digest=?`, j.network, domain.Fold(r.room.Name), r.result.digest).Scan(&count)
		if err != nil {
			return fmt.Errorf("verify conversation %d: %w", r.room.ID, err)
		}
		if count != r.original+r.result.stats.Total.Added {
			return fmt.Errorf("conversation %d count differs from the preview", r.room.ID)
		}
	}
	return nil
}

func (j *copyJob) prepare(ctx context.Context) error {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS history_imports(
  buffer_id INTEGER NOT NULL REFERENCES buffers(id) ON DELETE CASCADE,
  digest TEXT NOT NULL, skipped INTEGER NOT NULL, first_id INTEGER NOT NULL,
  PRIMARY KEY(buffer_id,digest)) WITHOUT ROWID;
 DROP TABLE IF EXISTS import_state;
 DROP TABLE IF EXISTS import_rooms;
 DROP TABLE IF EXISTS import_moves;
 DROP TABLE IF EXISTS import_replies;
 CREATE TABLE import_state(id INTEGER PRIMARY KEY CHECK(id=1), signature TEXT NOT NULL, network INTEGER NOT NULL,room INTEGER NOT NULL, committed INTEGER NOT NULL, remapped INTEGER NOT NULL,cutoff INTEGER NOT NULL, estimate INTEGER NOT NULL);
 CREATE TABLE import_rooms(position INTEGER PRIMARY KEY,buffer_id INTEGER NOT NULL,first_id INTEGER NOT NULL);
 CREATE TABLE import_replies(id INTEGER PRIMARY KEY,buffer_id INTEGER NOT NULL,msgid TEXT NOT NULL,lead INTEGER NOT NULL);
 CREATE TABLE import_moves(old_id INTEGER PRIMARY KEY,new_id INTEGER NOT NULL)`); err != nil {
		return err
	}
	if err := j.plan.labels.save(ctx, tx); err != nil {
		return err
	}
	b := Batch{tx: tx}
	j.network = j.plan.Network
	if j.network == 0 {
		j.network, err = b.AddNetwork(ctx, domain.NetworkConfig{Name: j.plan.Name, Nick: j.plan.archive.Nick, Disabled: true})
		if err != nil {
			return err
		}
	}
	var head domain.MessageID
	if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name='message_log'),0)").Scan(&head); err != nil {
		return err
	}
	server := false
	for i, r := range j.plan.rooms {
		if r.room.Kind == "" {
			continue
		}
		if r.room.Kind == domain.BufferServer {
			server = true
		}
		id := r.target
		if id == 0 {
			id, err = b.AddBuffer(ctx, BufferDraft{Network: j.network, Name: r.room.Name, Kind: r.room.Kind, Muted: r.room.Muted})
			if err != nil {
				return err
			}
		}
		first := head + 1
		if r.prior != nil && r.prior.first > 0 {
			first = r.prior.first
		} else {
			if r.result.slots >= newestPossibleID-head {
				return errors.New("not enough message IDs for this import")
			}
			head += r.result.slots
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO import_rooms VALUES(?,?,?)", i, id, first); err != nil {
			return err
		}
	}
	if !server && j.plan.Network == 0 {
		if _, err := b.AddBuffer(ctx, BufferDraft{Network: j.network, Name: domain.ServerBufferName, Kind: domain.BufferServer}); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO import_state VALUES(1,?,?,0,0,0,?,?)", j.plan.key, j.network, j.plan.cutoff.UnixMilli(), j.plan.Report.Estimate); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name='message_log'"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO sqlite_sequence VALUES('message_log',?)", head); err != nil {
		return err
	}
	return tx.Commit()
}

type roomWriter struct {
	job     *copyJob
	room    roomPlan
	number  int
	id      domain.BufferID
	first   domain.MessageID
	pending []importStep
	size    int
}

func (w *roomWriter) write(ctx context.Context, src ArchiveSource) error {
	j := w.job
	limit, bytes := 2048, 2<<20
	if j.base == nil && j.plan.Report.Total.Added >= 250000 {
		limit, bytes = 16384, 10<<20
	}
	w.pending = make([]importStep, 0, min(limit, int(w.room.result.slots)))
	result, err := j.plan.scan(ctx, j.base, src, w.room, func(s importStep) error {
		if w.number == j.room && s.slot <= j.committed {
			return nil
		}
		w.pending = append(w.pending, s)
		w.size += s.bytes()
		if len(w.pending) >= limit || w.size >= bytes {
			return w.flush(ctx)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(result, w.room.result) {
		return errors.New("source or destination changed after preview")
	}
	if err := w.flush(ctx); err != nil {
		return err
	}
	if w.room.compress && w.room.original > 0 && result.stats.Total.Added > 0 {
		if err := w.packSaved(ctx); err != nil {
			return err
		}
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if result.stats.Renumbered > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO receipt_windows(first_id,started)
 SELECT ?1,min(received)/300*300 FROM message_log WHERE buffer_id=?2 AND id>=?1 HAVING min(received) IS NOT NULL`, w.first, w.id); err != nil {
			return err
		}
	}
	if result.stats.Renumbered > 0 || w.room.original == 0 && w.room.prior == nil && result.stats.Total.Added != 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE history_imports SET first_id=0 WHERE buffer_id=?", w.id); err != nil {
			return err
		}
	}
	skipped := j.plan.options.Skip
	var first domain.MessageID
	if w.room.prior != nil {
		skipped &= w.room.prior.skipped
		first = w.room.prior.first
	} else if w.room.original == 0 {
		first = w.first
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_imports VALUES(?,?,?,?)
 ON CONFLICT(buffer_id,digest) DO UPDATE SET skipped=excluded.skipped,first_id=excluded.first_id`, w.id, result.digest, skipped, first); err != nil {
		return err
	}
	if result.stats.Total.Added != 0 {
		read := w.room.read
		if result.read > 0 {
			read = max(read, w.first+result.read-1)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE buffers SET read_upto=?,history_version=history_version+1,read_version=read_version+1 WHERE id=?", read, w.id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE import_state SET room=?,committed=0", w.number+1); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	j.room = w.number + 1
	j.committed = 0
	return nil
}
