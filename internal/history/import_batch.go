package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (r *roomPlan) filling() bool { return r.prior != nil && r.prior.first > 0 }

func (w *roomWriter) flush(ctx context.Context) error {
	if len(w.pending) == 0 {
		return nil
	}
	if err := w.job.space(int64(w.size) * 3); err != nil {
		return err
	}
	tx, err := w.job.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	insert := importMessage
	if len(w.job.plan.labels) > 0 {
		insert = insertWithNames
	}
	stmt, err := tx.PrepareContext(ctx, insert)
	if err != nil {
		return err
	}
	defer stmt.Close()
	a := appender{tx: tx, message: stmt, labels: w.job.plan.labels}
	var first, last domain.MessageID
	for _, s := range w.pending {
		if s.old.id != 0 {
			if first == 0 {
				first = s.old.id
			}
			last = s.old.id
		}
	}
	var update, record *sql.Stmt
	if first > 0 {
		update, err = tx.PrepareContext(ctx, "UPDATE message_log SET id=?,block_id=NULL,original_bytes=NULL,text=?,style=? WHERE id=? AND buffer_id=?")
		if err != nil {
			return err
		}
		defer update.Close()
		record, err = tx.PrepareContext(ctx, "INSERT INTO import_moves VALUES(?,?)")
		if err != nil {
			return err
		}
		defer record.Close()

		if err := removePostings(ctx, tx, first, last, " WHERE buffer_id=? AND id BETWEEN ? AND ?", w.id, first, last); err != nil {
			return err
		}
	}
	filling := w.room.filling()
	packed := w.room.compress && !filling
	if packed {
		if err := w.pack(ctx, tx); err != nil {
			return err
		}
	}
	blocks := map[int64][]domain.MessageID{}
	for _, s := range w.pending {
		id := w.first + s.slot - 1
		if s.old.id == 0 {
			a.assigned = id
			m := s.fresh
			m.Buffer = w.id
			if m.Reply.ID == 0 && m.Reply.MsgID != "" {
				if _, err := tx.ExecContext(ctx, "INSERT INTO import_replies VALUES(?,?,?,?)", id, w.id, m.Reply.MsgID, m.Reply.Lead); err != nil {
					return err
				}
				m.Reply = ReplyTarget{}
			}
			if _, err := a.add(ctx, m); err != nil {
				return err
			}
			continue
		}
		if err := w.move(ctx, update, record, id, s.old); err != nil {
			return err
		}
		if s.old.block != 0 {
			blocks[s.old.block] = append(blocks[s.old.block], s.old.id)
		}
		if s.old.kind.Conversational() {
			if a.firstText == 0 {
				a.firstText = id
			}
			a.lastText = id
		}
	}
	for id, removed := range blocks {
		if err := forgetBlockLines(ctx, tx, id, removed); err != nil {
			return err
		}
	}
	through := w.pending[len(w.pending)-1].slot
	if packed {
		if _, err := tx.ExecContext(ctx, "DELETE FROM compact_rows"); err != nil {
			return err
		}
	}
	if a.firstText != 0 {
		if filling {
			return errors.New("only activity can fill previously skipped positions")
		}
		if err := a.index(ctx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE import_state SET room=?,committed=?", w.number, through); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit import checkpoint: %w", err)
	}
	clear(w.pending)
	w.pending = w.pending[:0]
	w.size = 0
	return nil
}

func (w *roomWriter) move(ctx context.Context, update, record *sql.Stmt, id domain.MessageID, old savedLine) error {
	result, err := update.ExecContext(ctx,
		id, old.text, old.style, old.id, w.id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("saved history changed during the import")
	}
	_, err = record.ExecContext(ctx, old.id, id)
	return err
}

func (w *roomWriter) pack(ctx context.Context, tx *sql.Tx) error {
	through := w.room.result.stats.Total.Added + w.room.result.stats.Renumbered - DefaultRecentMessages
	for i := 0; i < len(w.pending) && w.pending[i].position <= through; {
		var source blockSource
		for i < len(w.pending) {
			s := &w.pending[i]
			if s.position > through || !s.oldEnough(w.job.cutoff) {
				i++
				break
			}
			at, received, live, eligible, link := s.old.at, s.old.received, s.old.live, s.old.eligible, s.old.link
			line := blockLine{id: w.first + s.slot - 1, text: s.old.text}
			style := s.old.style
			if s.old.id == 0 {
				m := s.fresh
				line.text = m.Text
				flags := draftFlags(m)
				at, received, eligible, link = m.Time, int64(m.Time)/1000, flags&protectedFlags == 0 && m.ClientTag == "", flags&flagLink != 0
				var err error
				style, err = messageStyle(m.Text, m.Style)
				if err != nil {
					return err
				}
			}
			switch v := style.(type) {
			case nil:
			case string:
				line.style = v
			case []byte:
				line.style = string(v)
			default:
				return errors.New("unknown history formatting")
			}
			if !source.appendLine(w.id, line, at, received, live, eligible, link) {
				if len(source.lines) == 0 {
					i++
				}
				break
			}
			i++
		}
		if len(source.lines) == 0 {
			continue
		}
		compressed, err := encodeBlock(source.lines)
		if err != nil {
			return err
		}
		if compressed.storageSize() < compressed.raw {
			if err := installBlock(ctx, tx, w.id, source, compressed, collectedRows); err != nil {
				return err
			}
		}
	}
	return nil
}

func (j *copyJob) prepareCompression(ctx context.Context) error {
	if err := indexBlocks(ctx, j.db); err != nil {
		return err
	}
	if _, err := j.db.ExecContext(ctx, "CREATE TEMP TABLE compact_rows (id INTEGER PRIMARY KEY, block INTEGER NOT NULL)"); err != nil {
		return err
	}
	for _, operation := range []string{"INSERT", "UPDATE OF id"} {
		if _, err := j.db.ExecContext(ctx, `CREATE TEMP TRIGGER import_`+operation[:3]+` AFTER `+operation+` ON main.message_log
 WHEN EXISTS (SELECT 1 FROM compact_rows WHERE id=NEW.id) BEGIN
 UPDATE message_log SET block_id=(SELECT block FROM compact_rows WHERE id=NEW.id),text=NULL,style=NULL,
 original_bytes=length(CAST(NEW.text AS BLOB))+coalesce(length(CAST(NEW.style AS BLOB)),0) WHERE id=NEW.id;
 END`); err != nil {
			return err
		}
	}
	return nil
}

func (j *copyJob) references(ctx context.Context) error {
	next := "SELECT coalesce(max(id),0) FROM (SELECT id FROM import_replies WHERE id>? ORDER BY id LIMIT 16384)"
	if j.plan.Report.Renumbered > 0 {
		next = "SELECT coalesce(max(id),0) FROM (SELECT id FROM message_log WHERE id>? ORDER BY id LIMIT 16384)"
	}
	var after domain.MessageID
	if err := j.db.QueryRowContext(ctx, "SELECT remapped FROM import_state").Scan(&after); err != nil {
		return err
	}
	for {
		var end domain.MessageID
		if err := j.db.QueryRowContext(ctx, next, after).Scan(&end); err != nil {
			return err
		}
		if end == 0 {
			break
		}
		if err := j.space(0); err != nil {
			return err
		}
		if err := j.remap(ctx, after, end); err != nil {
			return err
		}
		after = end
	}
	return nil
}

func (j *copyJob) remap(ctx context.Context, after, end domain.MessageID) error {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, `UPDATE message_log SET reply_to=(SELECT new_id FROM import_moves WHERE old_id=reply_to)
 WHERE id>? AND id<=? AND reply_to IS NOT NULL AND reply_to IN (SELECT old_id FROM import_moves)`, after, end); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE message_log SET reply_to=resolved.target,reply_kind=?,reply_lead=resolved.lead
 FROM (SELECT p.id,p.lead,min(m.id) AS target FROM import_replies p
 JOIN message_log m ON m.buffer_id=p.buffer_id AND m.msgid=p.msgid AND m.id<>p.id
 WHERE p.id>? AND p.id<=? GROUP BY p.id HAVING count(*)=1) AS resolved
 WHERE message_log.id=resolved.id`, domain.ReplyTagged, after, end); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE import_state SET remapped=?", end); err != nil {
		return err
	}
	return tx.Commit()
}
