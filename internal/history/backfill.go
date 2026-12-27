package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	placedPerStep  = 128
	comparedAtOnce = 1000
)

var (
	ErrBackfillMoved     = errors.New("history: the old messages of this network have moved on")
	ErrBackfillRunning   = errors.New("history: old messages are still arriving in this network. Start blabbrr and let them finish, then import again")
	ErrBackfillUnsettled = errors.New("history: old messages are still being fetched")
	ErrNotConversational = errors.New("history: only messages can be added to older history")
	ErrTooManyMessages   = errors.New("history: more old messages than this network has message IDs for")
)

type BackfillStage string

const (
	BackfillUnused   BackfillStage = ""
	BackfillFetching BackfillStage = "fetching"
	BackfillPlacing  BackfillStage = "placing"
	BackfillDone     BackfillStage = "done"
)

type BackfillPage struct {
	Buffer  domain.BufferID
	After   BackfillPlace
	Through string
	Lines   []Draft
}

type BackfillPlace struct {
	Through  string
	Complete bool
	page     int64
}

func (p BackfillPage) Place() BackfillPlace {
	return BackfillPlace{Through: p.Through, Complete: len(p.Lines) == 0 && p.Through == p.After.Through, page: p.After.page + 1}
}

type Backfill struct {
	Stage                   BackfillStage
	Staged, Placed, Skipped int64
	Fetched                 map[domain.BufferID]BackfillPlace
	reserved                idRange
	lowest                  domain.MessageID
}

type BackfillStep struct {
	Placed   int
	Finished []domain.Buffer
	Done     bool
}

func (r *Reader) Backfill(ctx context.Context, network domain.NetworkID) (Backfill, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Backfill{}, fmt.Errorf("read the backfill: %w", err)
	}
	defer rollback(tx)
	state, err := backfillState(ctx, tx, network)
	if err != nil {
		return Backfill{}, err
	}
	state.Fetched = make(map[domain.BufferID]BackfillPlace)
	rows, err := tx.QueryContext(ctx, `SELECT buffer_id,place,pages,complete FROM backfill_rooms WHERE network_id=?`, network)
	if err != nil {
		return Backfill{}, fmt.Errorf("read the fetched conversations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var room domain.BufferID
		var place BackfillPlace
		if err := rows.Scan(&room, &place.Through, &place.page, &place.Complete); err != nil {
			return Backfill{}, fmt.Errorf("read a fetched conversation: %w", err)
		}
		state.Fetched[room] = place
	}
	return state, rows.Err()
}

func backfillState(ctx context.Context, db queryer, network domain.NetworkID) (Backfill, error) {
	var state Backfill
	err := db.QueryRowContext(ctx, `SELECT stage,staged,placed,skipped,first_id,last_id,lowest_id FROM reserved_ids WHERE network_id=?`, network).
		Scan(&state.Stage, &state.Staged, &state.Placed, &state.Skipped, &state.reserved.first, &state.reserved.last, &state.lowest)
	if errors.Is(err, sql.ErrNoRows) {
		return Backfill{}, ErrNothingReserved
	}
	if err != nil {
		return Backfill{}, fmt.Errorf("read the backfill of network %d: %w", network, err)
	}
	return state, nil
}

func checkBackfillFinished(ctx context.Context, db queryer, network domain.NetworkID) error {
	if upgraded, err := knowsReservedIDs(ctx, db); err != nil || !upgraded {
		return err
	}
	state, err := backfillState(ctx, db, network)
	if errors.Is(err, ErrNothingReserved) {
		return nil
	}
	if err != nil {
		return err
	}
	if state.Stage == BackfillFetching || state.Stage == BackfillPlacing {
		return ErrBackfillRunning
	}
	return nil
}

func (b Backfill) settled() bool { return b.Stage == BackfillPlacing || b.Stage == BackfillDone }

func (s *Store) StageBackfill(ctx context.Context, network domain.NetworkID, page BackfillPage) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin staging old messages: %w", err)
	}
	defer rollback(tx)
	state, err := backfillState(ctx, tx, network)
	if err != nil {
		return err
	}
	if state.settled() {
		return ErrBackfillMoved
	}
	if state.Staged+int64(len(page.Lines)) > int64(state.reserved.last-state.reserved.first+1) {
		return ErrTooManyMessages
	}
	var place BackfillPlace
	var newest domain.UnixMilli
	err = tx.QueryRowContext(ctx, `SELECT coalesce(r.place,''),coalesce(r.pages,0),coalesce(r.newest,0) FROM buffers b
 LEFT JOIN backfill_rooms r ON r.buffer_id=b.id WHERE b.id=? AND b.network_id=? AND NOT b.deleting`, page.Buffer, network).Scan(&place.Through, &place.page, &newest)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find the conversation of old messages: %w", err)
	}
	if place.Through != page.After.Through || place.page != page.After.page {
		return ErrBackfillMoved
	}
	head, err := appendHead(ctx, tx)
	if err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO backfill_lines
 (network_id,buffer_id,sort_ts,ts,kind,nick,nick_folded,text,flags,msgid,style,role,speaker,cut,userhost,account,command,reply_msgid,live_head)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("prepare staging old messages: %w", err)
	}
	defer insert.Close()
	for _, draft := range page.Lines {
		if !draft.Kind.Conversational() {
			return ErrNotConversational
		}
		newest = max(newest, draft.Time)
		style, err := messageStyle(draft.Text, draft.Style)
		if err != nil {
			return err
		}
		speaker, cut := relayedBy(draft)
		origin := draft.Origin
		if origin.Command == draft.Kind.Command() {
			origin.Command = ""
		}
		if _, err := insert.ExecContext(ctx, network, page.Buffer, newest, draft.Time, string(draft.Kind), draft.Nick,
			domain.Fold(draft.author()), draft.Text, draftFlags(draft), nullable(draft.MsgID), style, nullable(string(draft.Role)),
			nullable(speaker), cut, nullable(origin.User), nullable(origin.Account), nullable(origin.Command), nullable(origin.ReplyTo), head); err != nil {
			return fmt.Errorf("stage an old message: %w", err)
		}
	}
	stored := page.Place()
	if _, err := tx.ExecContext(ctx, `INSERT INTO backfill_rooms(buffer_id,network_id,place,newest,pages,complete) VALUES(?,?,?,?,?,?)
 ON CONFLICT(buffer_id) DO UPDATE SET place=excluded.place,newest=excluded.newest,pages=excluded.pages,complete=excluded.complete`, page.Buffer, network, stored.Through, newest, stored.page, stored.Complete); err != nil {
		return fmt.Errorf("record the fetched conversation: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reserved_ids SET stage=?,staged=staged+? WHERE network_id=?`, BackfillFetching, len(page.Lines), network); err != nil {
		return fmt.Errorf("count the staged messages: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit staged messages: %w", err)
	}
	s.wrote(len(page.Lines))
	return nil
}

func (s *Store) SettleBackfill(ctx context.Context, network domain.NetworkID) error {
	seen, overlaps, err := s.findOverlaps(ctx, network)
	if err != nil || seen.settled() {
		return err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin settling old messages: %w", err)
	}
	defer rollback(tx)
	state, err := backfillState(ctx, tx, network)
	if err != nil {
		return err
	}
	if state.settled() {
		return nil
	}
	if state.Stage != seen.Stage || state.Staged != seen.Staged {
		return ErrBackfillMoved
	}
	if _, err := fetchedRooms(ctx, tx, network); err != nil {
		return err
	}
	skipped := 0
	for room, found := range overlaps {
		if found.cut != 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE backfill_rooms SET cut=? WHERE buffer_id=?`, found.cut, room); err != nil {
				return fmt.Errorf("record where saved history starts: %w", err)
			}
		}
		if len(found.saved) > 0 {
			ids, err := json.Marshal(found.saved)
			if err != nil {
				return fmt.Errorf("encode saved messages: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM backfill_lines WHERE id IN (SELECT value FROM json_each(?))`, string(ids)); err != nil {
				return fmt.Errorf("leave out saved messages: %w", err)
			}
			skipped += len(found.saved)
		}
		for _, waiting := range found.replies {
			if err := (question{room, waiting.msgid}).await(ctx, tx, waiting.id); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reserved_ids SET stage=?,skipped=skipped+? WHERE network_id=?`, BackfillPlacing, skipped, network); err != nil {
		return fmt.Errorf("record the settled messages: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit settled messages: %w", err)
	}
	s.wrote(skipped)
	return nil
}

type stagedLine struct {
	id             int64
	room           domain.BufferID
	msgid, replyTo string
	wanted, open   bool
}

type filledRoom struct {
	count           int
	lowest, highest domain.MessageID
}

func (s *Store) PlaceBackfill(ctx context.Context, network domain.NetworkID) (BackfillStep, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return BackfillStep{}, fmt.Errorf("begin placing old messages: %w", err)
	}
	defer rollback(tx)
	state, err := backfillState(ctx, tx, network)
	if err != nil {
		return BackfillStep{}, err
	}
	if !state.settled() {
		return BackfillStep{}, ErrBackfillUnsettled
	}
	if state.Stage == BackfillDone {
		return BackfillStep{Done: true}, nil
	}
	lines, err := newestStaged(ctx, tx, network)
	if err != nil {
		return BackfillStep{}, err
	}
	step := BackfillStep{Done: len(lines) < placedPerStep}
	placer := backfillPlacer{tx: tx, reserved: state.reserved.last, next: state.lowest - 1, rooms: make(map[domain.BufferID]filledRoom)}
	if step.Placed, err = placer.place(ctx, lines); err != nil {
		return BackfillStep{}, err
	}
	if err := placer.removeStaged(ctx, lines); err != nil {
		return BackfillStep{}, err
	}
	if step.Finished, err = placer.finishRooms(ctx, lines); err != nil {
		return BackfillStep{}, err
	}
	stage := BackfillPlacing
	if step.Done {
		stage = BackfillDone
		if _, err := tx.ExecContext(ctx, `DELETE FROM backfill_replies WHERE buffer_id IN (SELECT buffer_id FROM backfill_rooms WHERE network_id=?1);
 DELETE FROM backfill_rooms WHERE network_id=?1`, network); err != nil {
			return BackfillStep{}, fmt.Errorf("finish the backfill: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reserved_ids SET stage=?,lowest_id=?,placed=placed+?,skipped=skipped+? WHERE network_id=?`,
		stage, placer.next+1, step.Placed, len(lines)-step.Placed, network); err != nil {
		return BackfillStep{}, fmt.Errorf("record the placed messages: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return BackfillStep{}, fmt.Errorf("commit old messages: %w", err)
	}
	s.wrote(len(lines))
	return step, nil
}

func newestStaged(ctx context.Context, tx *sql.Tx, network domain.NetworkID) ([]stagedLine, error) {
	rows, err := tx.QueryContext(ctx, `SELECT l.id,l.buffer_id,coalesce(l.msgid,''),coalesce(l.reply_msgid,''),
 r.cut IS NULL OR l.id<r.cut, EXISTS(SELECT 1 FROM buffers b WHERE b.id=l.buffer_id AND NOT b.deleting)
 FROM backfill_lines l JOIN backfill_rooms r ON r.buffer_id=l.buffer_id
 WHERE l.network_id=? ORDER BY l.sort_ts DESC,l.buffer_id DESC,l.id DESC LIMIT ?`, network, placedPerStep)
	if err != nil {
		return nil, fmt.Errorf("read staged messages: %w", err)
	}
	lines, err := collect(rows, func(row *sql.Rows) (stagedLine, error) {
		var l stagedLine
		return l, row.Scan(&l.id, &l.room, &l.msgid, &l.replyTo, &l.wanted, &l.open)
	})
	if err != nil {
		return nil, fmt.Errorf("read staged messages: %w", err)
	}
	return lines, nil
}

type backfillPlacer struct {
	tx       *sql.Tx
	reserved domain.MessageID
	next     domain.MessageID
	rooms    map[domain.BufferID]filledRoom
}

const placeStaged = `INSERT INTO message_log(` + messageColumns + `,id)
 SELECT l.buffer_id,l.ts,l.kind,l.nick,coalesce((SELECT cast(id AS blob) FROM history_names WHERE name=l.nick_folded),l.nick_folded),
 l.text,l.flags,l.msgid,NULL,live.id,iif(live.id IS NULL,NULL,?4),0,l.style,l.role,l.speaker,l.cut,NULL,l.userhost,l.account,l.command,l.reply_msgid,?1-j.key
 FROM json_each(?2) j CROSS JOIN backfill_lines l ON l.id=j.value
 LEFT JOIN message_log live ON live.id=(SELECT min(id) FROM message_log WHERE buffer_id=l.buffer_id AND msgid=l.reply_msgid AND id>?3) ORDER BY j.key DESC`

func (p *backfillPlacer) place(ctx context.Context, lines []stagedLine) (int, error) {
	lines = slices.DeleteFunc(slices.Clone(lines), func(l stagedLine) bool { return !l.wanted || !l.open })
	if len(lines) == 0 {
		return 0, nil
	}
	ids, err := encodeStaged(lines)
	if err != nil {
		return 0, err
	}
	top := p.next
	if _, err := p.tx.ExecContext(ctx, placeStaged, top, ids, p.reserved, domain.ReplyTagged); err != nil {
		return 0, fmt.Errorf("place old messages: %w", err)
	}
	awaited, err := awaitedReplies(ctx, p.tx, ids)
	if err != nil {
		return 0, err
	}
	for _, l := range lines {
		if own := (question{l.room, l.msgid}); awaited[own] {
			if err := own.answer(ctx, p.tx, p.next); err != nil {
				return 0, err
			}
			delete(awaited, own)
		}
		if l.replyTo != "" {
			asked := question{l.room, l.replyTo}
			if err := asked.await(ctx, p.tx, p.next); err != nil {
				return 0, err
			}
			awaited[asked] = true
		}
		room := p.rooms[l.room]
		room.count++
		room.lowest = p.next
		room.highest = max(room.highest, p.next)
		p.rooms[l.room] = room
		p.next--
	}
	for id, room := range p.rooms {
		if _, err := p.tx.ExecContext(ctx, `UPDATE buffers SET read_upto=max(read_upto,?),sealed_through=min(sealed_through,?) WHERE id=?`,
			room.highest, room.lowest-1, id); err != nil {
			return 0, fmt.Errorf("mark old messages read: %w", err)
		}
		if _, err := p.tx.ExecContext(ctx, `UPDATE backfill_rooms SET placed=placed+? WHERE buffer_id=?`, room.count, id); err != nil {
			return 0, fmt.Errorf("count the old messages of a conversation: %w", err)
		}
	}
	return len(lines), indexBelow(ctx, p.tx, p.next+1, top)
}

func encodeStaged(lines []stagedLine) (string, error) {
	staged := make([]int64, len(lines))
	for i, l := range lines {
		staged[i] = l.id
	}
	ids, err := json.Marshal(staged)
	if err != nil {
		return "", fmt.Errorf("encode staged messages: %w", err)
	}
	return string(ids), nil
}

func (p *backfillPlacer) removeStaged(ctx context.Context, lines []stagedLine) error {
	ids, err := encodeStaged(lines)
	if err != nil {
		return err
	}
	if _, err := p.tx.ExecContext(ctx, `DELETE FROM backfill_lines WHERE id IN (SELECT value FROM json_each(?))`, ids); err != nil {
		return fmt.Errorf("remove placed messages from staging: %w", err)
	}
	return nil
}

func (p *backfillPlacer) finishRooms(ctx context.Context, lines []stagedLine) ([]domain.Buffer, error) {
	touched := make([]domain.BufferID, 0, len(lines))
	for _, l := range lines {
		if l.open {
			touched = append(touched, l.room)
		}
	}
	slices.Sort(touched)
	var finished []domain.Buffer
	for _, room := range slices.Compact(touched) {
		var complete bool
		if err := p.tx.QueryRowContext(ctx, `SELECT placed>0 AND NOT EXISTS(SELECT 1 FROM backfill_lines WHERE buffer_id=?1)
 FROM backfill_rooms WHERE buffer_id=?1`, room).Scan(&complete); err != nil {
			return nil, fmt.Errorf("check the old messages of conversation %d: %w", room, err)
		}
		if !complete {
			continue
		}
		if _, err := p.tx.ExecContext(ctx, `UPDATE buffers SET history_version=history_version+1,added_version=history_version+1,
 closed=closed AND NOT(imported AND EXISTS(SELECT 1 FROM soju_job_chats c WHERE c.buffer_id=buffers.id AND c.reveal)),
 imported=imported AND NOT EXISTS(SELECT 1 FROM soju_job_chats c WHERE c.buffer_id=buffers.id AND c.reveal) WHERE id=?`, room); err != nil {
			return nil, fmt.Errorf("advance history version: %w", err)
		}
		buffer, err := loadBuffer(ctx, p.tx, room)
		if err != nil {
			return nil, err
		}
		finished = append(finished, buffer)
	}
	return finished, nil
}

type question struct {
	room  domain.BufferID
	msgid string
}

func awaitedReplies(ctx context.Context, tx *sql.Tx, staged string) (map[question]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT r.buffer_id,r.msgid FROM json_each(?) j CROSS JOIN backfill_lines l ON l.id=j.value
 CROSS JOIN backfill_replies r ON r.buffer_id=l.buffer_id AND r.msgid=l.msgid`, staged)
	if err != nil {
		return nil, fmt.Errorf("read unanswered replies: %w", err)
	}
	found, err := collect(rows, func(row *sql.Rows) (question, error) {
		var q question
		return q, row.Scan(&q.room, &q.msgid)
	})
	if err != nil {
		return nil, fmt.Errorf("read unanswered replies: %w", err)
	}
	awaited := make(map[question]bool, len(found))
	for _, q := range found {
		awaited[q] = true
	}
	return awaited, nil
}

func (q question) await(ctx context.Context, tx *sql.Tx, reply domain.MessageID) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO backfill_replies
 SELECT b.id,?2,?3 FROM backfill_rooms r JOIN buffers b ON b.id=r.buffer_id WHERE r.buffer_id=?1`, q.room, q.msgid, reply); err != nil {
		return fmt.Errorf("remember an unanswered reply: %w", err)
	}
	return nil
}

func (q question) answer(ctx context.Context, tx *sql.Tx, target domain.MessageID) error {
	if _, err := tx.ExecContext(ctx, `UPDATE message_log SET reply_to=?,reply_kind=?
 WHERE id IN (SELECT message_id FROM backfill_replies WHERE buffer_id=? AND msgid=?)`, target, domain.ReplyTagged, q.room, q.msgid); err != nil {
		return fmt.Errorf("link replies to an old message: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM backfill_replies WHERE buffer_id=? AND msgid=?`, q.room, q.msgid); err != nil {
		return fmt.Errorf("forget linked replies: %w", err)
	}
	return nil
}
