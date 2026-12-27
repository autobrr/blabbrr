package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type SojuChat struct {
	Name   string
	Latest domain.UnixMilli
	Buffer domain.BufferID
}

const sojuJobs = `SELECT j.network_id,j.state,j.reason,j.listed,j.partial,j.chats,
 (SELECT count(*) FROM soju_job_chats c WHERE c.network_id=j.network_id AND NOT c.fetched),
 coalesce(r.staged,0),coalesce(r.placed,0),coalesce(r.skipped,0),r.network_id IS NULL
 FROM soju_jobs j LEFT JOIN reserved_ids r ON r.network_id=j.network_id`

func (r *Reader) SojuJobs(ctx context.Context) ([]domain.SojuJob, error) {
	rows, err := r.db.QueryContext(ctx, sojuJobs+` ORDER BY j.position`)
	if err != nil {
		return nil, fmt.Errorf("list the soju jobs: %w", err)
	}
	jobs, err := collect(rows, func(row *sql.Rows) (domain.SojuJob, error) { return scanSojuJob(row) })
	if err != nil {
		return nil, fmt.Errorf("list the soju jobs: %w", err)
	}
	return append([]domain.SojuJob{}, jobs...), nil
}

func (r *Reader) SojuJob(ctx context.Context, network domain.NetworkID) (domain.SojuJob, error) {
	return loadSojuJob(ctx, r.db, network)
}

func loadSojuJob(ctx context.Context, db queryer, network domain.NetworkID) (domain.SojuJob, error) {
	job, err := scanSojuJob(db.QueryRowContext(ctx, sojuJobs+` WHERE j.network_id=?`, network))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SojuJob{}, ErrNotFound
	}
	if err != nil {
		return domain.SojuJob{}, fmt.Errorf("read the soju job of network %d: %w", network, err)
	}
	return job, nil
}

const onlyOffline = "Old messages cannot be added to this network while blabbrr is running. Stop blabbrr and run blabbrr import-soju on the server."

// An offline import can take the reserved message IDs of a job that waits or
// failed. That job can never go on, so it reads as unavailable.
func scanSojuJob(row interface{ Scan(dest ...any) error }) (domain.SojuJob, error) {
	var job domain.SojuJob
	var waiting int
	err := row.Scan(&job.Network, &job.State, &job.Reason, &job.Listed, &job.Partial, &job.Chats, &waiting, &job.Fetched, &job.Added, &job.Present, &job.OnlyOffline)
	job.ChatsFetched = job.Chats - waiting
	if job.OnlyOffline = job.OnlyOffline && (job.Active() || job.State == domain.SojuFailed); job.OnlyOffline {
		job.State, job.Reason = domain.SojuUnavailable, onlyOffline
	}
	return job, err
}

func (r *Reader) SojuChats(ctx context.Context, network domain.NetworkID) ([]SojuChat, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT name,latest,buffer_id FROM soju_job_chats WHERE network_id=? AND NOT fetched ORDER BY latest DESC,name`, network)
	if err != nil {
		return nil, fmt.Errorf("list the chats of soju: %w", err)
	}
	chats, err := collect(rows, func(row *sql.Rows) (SojuChat, error) {
		var chat SojuChat
		return chat, row.Scan(&chat.Name, &chat.Latest, &chat.Buffer)
	})
	if err != nil {
		return nil, fmt.Errorf("list the chats of soju: %w", err)
	}
	return chats, nil
}

func (s *Store) QueueSojuJob(ctx context.Context, network domain.NetworkID) (domain.SojuJob, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.SojuJob{}, fmt.Errorf("begin queueing a soju job: %w", err)
	}
	defer rollback(tx)
	if err := queueSojuJob(ctx, tx, network); err != nil {
		return domain.SojuJob{}, err
	}
	job, err := loadSojuJob(ctx, tx, network)
	if err != nil {
		return domain.SojuJob{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.SojuJob{}, fmt.Errorf("commit a soju job: %w", err)
	}
	return job, nil
}

func queueSojuJob(ctx context.Context, tx *sql.Tx, network domain.NetworkID) error {
	if _, err := backfillState(ctx, tx, network); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO soju_jobs(network_id,position,state) VALUES(?1,(SELECT coalesce(max(position),0)+1 FROM soju_jobs),?2)
 ON CONFLICT(network_id) DO UPDATE SET position=excluded.position,state=excluded.state,reason='' WHERE state IN (?3,?4)`,
		network, domain.SojuWaiting, domain.SojuFailed, domain.SojuUnavailable); err != nil {
		return fmt.Errorf("queue the soju job of network %d: %w", network, err)
	}
	return nil
}

func (s *Store) SetSojuJob(ctx context.Context, network domain.NetworkID, state domain.SojuState, reason string) (domain.SojuJob, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.SojuJob{}, fmt.Errorf("begin updating a soju job: %w", err)
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, `UPDATE soju_jobs SET state=?,reason=? WHERE network_id=?`, state, reason, network); err != nil {
		return domain.SojuJob{}, fmt.Errorf("update the soju job of network %d: %w", network, err)
	}
	if state == domain.SojuDone {
		if _, err := tx.ExecContext(ctx, `DELETE FROM soju_job_chats WHERE network_id=?`, network); err != nil {
			return domain.SojuJob{}, fmt.Errorf("forget the chats of a soju job: %w", err)
		}
	}
	job, err := loadSojuJob(ctx, tx, network)
	if err != nil {
		return domain.SojuJob{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.SojuJob{}, fmt.Errorf("commit a soju job: %w", err)
	}
	return job, nil
}

// FetchSojuFrom names the soju network that the job reads. Everything that was
// fetched from another one is dropped, because the two hold different messages.
// It returns the hidden conversations that lost their only reason to exist. One
// that someone chose a setting for stays.
func (s *Store) FetchSojuFrom(ctx context.Context, network domain.NetworkID, source string) ([]domain.BufferID, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin choosing the source of a soju job: %w", err)
	}
	defer rollback(tx)
	state, err := backfillState(ctx, tx, network)
	if err != nil {
		return nil, err
	}
	if state.settled() {
		return nil, ErrBackfillMoved
	}
	changed, err := tx.ExecContext(ctx, `UPDATE soju_jobs SET source=?1,listed=0,partial=0,chats=0 WHERE network_id=?2 AND source!=?1`, source, network)
	if err != nil {
		return nil, fmt.Errorf("choose the source of a soju job: %w", err)
	}
	if moved, err := changed.RowsAffected(); err != nil || moved == 0 {
		return nil, err
	}
	empty, err := dropFetched(ctx, tx, network)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit the source of a soju job: %w", err)
	}
	return empty, nil
}

func dropFetched(ctx context.Context, tx *sql.Tx, network domain.NetworkID) ([]domain.BufferID, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT b.id FROM soju_job_chats c JOIN buffers b ON b.id=c.buffer_id
 WHERE c.network_id=? AND b.closed AND b.imported AND NOT b.deleting AND NOT EXISTS(SELECT 1 FROM message_log m WHERE m.buffer_id=b.id)
 AND NOT b.muted AND b.muted_until=0 AND NOT b.pinned AND b.previews='' AND b.mentions_excluded IS NULL AND b.channel_type='auto' AND b.retention IS NULL AND b.event_logging IS NULL
 AND NOT EXISTS(SELECT 1 FROM relays r WHERE r.buffer_id=b.id AND r.chosen)`, network)
	if err != nil {
		return nil, fmt.Errorf("find the empty chats of a soju job: %w", err)
	}
	empty, err := collect(rows, func(row *sql.Rows) (domain.BufferID, error) {
		var id domain.BufferID
		return id, row.Scan(&id)
	})
	if err != nil {
		return nil, fmt.Errorf("find the empty chats of a soju job: %w", err)
	}
	for _, forget := range []string{
		`DELETE FROM soju_job_chats WHERE network_id=?`,
		`DELETE FROM backfill_lines WHERE network_id=?`,
		`DELETE FROM backfill_rooms WHERE network_id=?`,
		`UPDATE reserved_ids SET stage='',staged=0 WHERE network_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, forget, network); err != nil {
			return nil, fmt.Errorf("forget the messages of a soju job: %w", err)
		}
	}
	for _, id := range empty {
		if _, err := tx.ExecContext(ctx, `DELETE FROM buffers WHERE id=?`, id); err != nil {
			return nil, fmt.Errorf("forget an empty chat of a soju job: %w", err)
		}
	}
	return empty, nil
}

// MissSojuMessages records that soju holds messages it cannot hand out.
func (s *Store) MissSojuMessages(ctx context.Context, network domain.NetworkID) error {
	if _, err := s.writer.ExecContext(ctx, `UPDATE soju_jobs SET partial=1 WHERE network_id=?`, network); err != nil {
		return fmt.Errorf("record missing messages of soju: %w", err)
	}
	return nil
}

func (s *Store) ListSojuChats(ctx context.Context, network domain.NetworkID, chats []SojuChat, partial bool) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin listing the chats of soju: %w", err)
	}
	defer rollback(tx)
	insert, err := tx.PrepareContext(ctx, `INSERT INTO soju_job_chats(network_id,name,latest) VALUES(?,?,?) ON CONFLICT DO NOTHING`)
	if err != nil {
		return fmt.Errorf("prepare listing the chats of soju: %w", err)
	}
	defer insert.Close()
	for _, chat := range chats {
		if _, err := insert.ExecContext(ctx, network, chat.Name, chat.Latest); err != nil {
			return fmt.Errorf("list a chat of soju: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE soju_jobs SET listed=1,partial=?,chats=(SELECT count(*) FROM soju_job_chats WHERE network_id=?2) WHERE network_id=?2`, partial, network); err != nil {
		return fmt.Errorf("record the chats of soju: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit the chats of soju: %w", err)
	}
	return nil
}

// ShowImported opens a conversation that a job added and nobody here has
// closed.
func (s *Store) ShowImported(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	if _, err := s.writer.ExecContext(ctx, `UPDATE buffers SET closed=0,imported=0 WHERE id=? AND closed AND imported`, id); err != nil {
		return domain.Buffer{}, fmt.Errorf("show imported conversation %d: %w", id, err)
	}
	return loadBuffer(ctx, s.writer, id)
}

func (s *Store) BindSojuChat(ctx context.Context, network domain.NetworkID, chat string, buffer BufferDraft, reveal bool) (domain.BufferID, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin opening a chat of soju: %w", err)
	}
	defer rollback(tx)
	folded := domain.Fold(buffer.Name)
	if _, err := tx.ExecContext(ctx, `INSERT INTO buffers(network_id,name,folded,kind,muted,closed,imported) VALUES(?,?,?,?,?,1,1) ON CONFLICT DO NOTHING`,
		network, buffer.Name, folded, string(buffer.Kind), buffer.Muted); err != nil {
		return 0, fmt.Errorf("open a chat of soju: %w", err)
	}
	var id domain.BufferID
	err = tx.QueryRowContext(ctx, `SELECT id FROM buffers WHERE network_id=? AND folded=? AND NOT deleting`, network, folded).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("find a chat of soju: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE soju_job_chats SET buffer_id=?,reveal=? WHERE network_id=? AND name=?`, id, reveal, network, chat); err != nil {
		return 0, fmt.Errorf("bind a chat of soju: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit a chat of soju: %w", err)
	}
	return id, nil
}

func (s *Store) FinishSojuChat(ctx context.Context, network domain.NetworkID, name string) error {
	if _, err := s.writer.ExecContext(ctx, `UPDATE soju_job_chats SET fetched=1 WHERE network_id=? AND name=?`, network, name); err != nil {
		return fmt.Errorf("finish a chat of soju: %w", err)
	}
	return nil
}
