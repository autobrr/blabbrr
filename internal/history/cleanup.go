package history

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	ErrCleanup      = errors.New("choose which past events to remove")
	ErrStaleCleanup = errors.New("history or event settings changed. Preview the cleanup again")
)

type CleanupRequest struct {
	Revision       int64                `json:"revision"`
	Network        domain.NetworkID     `json:"network"`
	Buffer         domain.BufferID      `json:"buffer"`
	Kinds          []domain.MessageKind `json:"kinds"`
	IncludeEarlier bool                 `json:"includeEarlier"`
}

type CleanupCount struct {
	Removing  int64 `json:"removing"`
	Protected int64 `json:"protected"`
}

type CleanupImpact struct {
	ByKind map[domain.MessageKind]CleanupCount `json:"byKind"`
	Total  int64                               `json:"total"`
}

type CleanupPlan struct {
	Impact   CleanupImpact
	reader   *Reader
	kinds    string
	earlier  bool
	revision int64
	pages    []eventPage
	pending  []eventRow
}

type eventPage struct {
	buffer         domain.BufferID
	protected      domain.Events
	after, through domain.MessageID
	digest         [32]byte
}

type eventRow struct {
	id    domain.MessageID
	block int64
}

type CleanupBatch struct {
	revision int64
	buffer   domain.BufferID
	ids      []domain.MessageID
	kinds    string
	earlier  bool
}

func (request CleanupRequest) selection() (string, error) {
	if request.Network < 0 || request.Buffer < 0 || request.Network != 0 && request.Buffer != 0 || request.Revision < 0 || len(request.Kinds) == 0 {
		return "", ErrCleanup
	}
	var selected domain.Events
	for _, kind := range request.Kinds {
		bit := domain.EventBit(kind)
		if bit == 0 || selected&bit != 0 {
			return "", ErrCleanup
		}
		selected |= bit
	}
	raw, err := json.Marshal(request.Kinds)
	return string(raw), err
}

func (request CleanupRequest) protected(settings Logging, room RoomRetention) domain.Events {
	if request.Buffer != 0 {
		return 0
	}
	var keep domain.Events
	for _, k := range request.Kinds {
		rule := settings.Rooms[room.ID][string(k)]
		if rule == "" && request.Network == 0 {
			rule = settings.Networks[room.Network][string(k)]
		}
		if rule == "save" {
			keep |= domain.EventBit(k)
		}
	}
	return keep
}

func (r *Reader) PreviewCleanup(ctx context.Context, request CleanupRequest) (*CleanupPlan, error) {
	kinds, err := request.selection()
	if err != nil {
		return nil, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollback(tx)
	current, err := storage(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	current.Logging, err = readLogging(ctx, tx)
	if err != nil {
		return nil, err
	}
	if request.Revision != current.Logging.Revision {
		return nil, ErrStaleCleanup
	}
	head, err := appendHead(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	p := &CleanupPlan{reader: r, kinds: kinds, earlier: request.IncludeEarlier, revision: request.Revision}
	p.Impact.ByKind = make(map[domain.MessageKind]CleanupCount, len(request.Kinds))
	for _, k := range request.Kinds {
		p.Impact.ByKind[k] = CleanupCount{}
	}
	found := request.Buffer == 0 && request.Network == 0
	for _, room := range current.Rooms {
		if request.Network != 0 && room.Network != request.Network || request.Buffer != 0 && room.ID != request.Buffer {
			continue
		}
		found = true
		page := eventPage{buffer: room.ID, through: head, protected: request.protected(current.Logging, room)}
		for page.after < head {
			rows, through, sum, err := p.read(ctx, page, true)
			if err != nil {
				return nil, err
			}
			if len(rows) > 0 {
				ready := page
				ready.through, ready.digest = through, sum
				p.pages = append(p.pages, ready)
			}
			page.after = through
		}
	}
	if !found {
		return nil, ErrNotFound
	}
	if err := checkCleanupRevision(ctx, r.db, p.revision); err != nil {
		return nil, err
	}
	return p, nil
}

func checkCleanupRevision(ctx context.Context, db queryer, want int64) error {
	var got int64
	if err := db.QueryRowContext(ctx, "SELECT event_revision FROM history_settings").Scan(&got); err != nil {
		return err
	}
	if got != want {
		return ErrStaleCleanup
	}
	return nil
}

const cleanupKinds = `kind IN (SELECT value FROM json_each(?6)
 UNION ALL SELECT cast(id AS blob) FROM history_names WHERE name IN (SELECT value FROM json_each(?6)))`
const cleanupPageSize = 4096
const cleanupBatchSize = 64

func (p *CleanupPlan) read(ctx context.Context, page eventPage, preview bool) ([]eventRow, domain.MessageID, [32]byte, error) {
	var sum [32]byte
	end := page.through
	if preview {
		if err := p.reader.db.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM message_log
 WHERE buffer_id=? AND id>? AND id<=? ORDER BY id LIMIT 1 OFFSET 32767),?)`, page.buffer, page.after, end, end).Scan(&end); err != nil {
			return nil, 0, sum, err
		}
	}
	rows, err := p.reader.db.QueryContext(ctx, `SELECT id,`+messageKind+`,`+canExpire+`,coalesce(block_id,0)
 FROM message_log m WHERE buffer_id=?1 AND id>?2 AND id<=?3 AND `+cleanupKinds+` ORDER BY id LIMIT ?7`, page.buffer, page.after, end, protectedFlags|flagConversational, p.earlier, p.kinds, cleanupPageSize)
	if err != nil {
		return nil, 0, sum, fmt.Errorf("read past events: %w", err)
	}
	defer rows.Close()
	var matches []eventRow
	var seen int
	hash := sha256.New()
	var field [9]byte
	for rows.Next() {
		var row eventRow
		var kind domain.MessageKind
		var eligible bool
		if err := rows.Scan(&row.id, &kind, &eligible, &row.block); err != nil {
			return nil, 0, sum, err
		}
		seen++
		if seen == cleanupPageSize {
			end = row.id
		}
		bit := domain.EventBit(kind)
		if bit == 0 {
			return nil, 0, sum, ErrCleanup
		}
		count := p.Impact.ByKind[kind]
		if eligible && page.protected&bit == 0 {
			matches = append(matches, row)
			binary.LittleEndian.PutUint64(field[:8], uint64(row.id))
			field[8] = byte(bit)
			hash.Write(field[:])
			count.Removing++
			if preview {
				p.Impact.Total++
			}
		} else {
			count.Protected++
		}
		if preview {
			p.Impact.ByKind[kind] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, sum, err
	}
	hash.Sum(sum[:0])
	return matches, end, sum, nil
}

func (p *CleanupPlan) Next(ctx context.Context) (CleanupBatch, bool, error) {
	if len(p.pages) == 0 {
		return CleanupBatch{}, false, nil
	}
	for p.reader.waitingPages.Load() > maxPendingPages/2 {
		select {
		case <-ctx.Done():
			return CleanupBatch{}, false, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	page := p.pages[0]
	if len(p.pending) == 0 {
		matches, _, digest, err := p.read(ctx, page, false)
		if err != nil {
			return CleanupBatch{}, false, err
		}
		if digest != page.digest || len(matches) == 0 {
			return CleanupBatch{}, false, ErrStaleCleanup
		}
		p.pending = matches
	}
	batch := CleanupBatch{revision: p.revision, buffer: page.buffer, kinds: p.kinds, earlier: p.earlier}
	var lastBlock int64
	blocks := 0
	for _, row := range p.pending[:min(cleanupBatchSize, len(p.pending))] {
		if row.block != 0 && row.block != lastBlock {
			blocks++
			if blocks > 2 {
				break
			}
			lastBlock = row.block
		}
		batch.ids = append(batch.ids, row.id)
	}
	p.pending = p.pending[len(batch.ids):]
	if len(p.pending) == 0 {
		p.pages = p.pages[1:]
	}
	return batch, true, nil
}

func (s *Store) CleanEvents(ctx context.Context, batch CleanupBatch) (domain.Buffer, int, error) {
	if len(batch.ids) == 0 || len(batch.ids) > cleanupBatchSize {
		return domain.Buffer{}, 0, ErrCleanup
	}
	ids, err := json.Marshal(batch.ids)
	if err != nil {
		return domain.Buffer{}, 0, err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Buffer{}, 0, err
	}
	defer rollback(tx)
	if err := checkCleanupRevision(ctx, tx, batch.revision); err != nil {
		return domain.Buffer{}, 0, err
	}
	if gone, err := deleting(ctx, tx, batch.buffer); gone || err != nil {
		return domain.Buffer{}, 0, err
	}
	const where = ` WHERE buffer_id=?1 AND id BETWEEN ?2 AND ?3 AND ` + canExpire + ` AND ` + cleanupKinds + `
 AND id IN (SELECT value FROM json_each(?7))`
	rows, err := tx.QueryContext(ctx, `DELETE FROM message_log NOT INDEXED`+where+removedHistory, batch.buffer, batch.ids[0], batch.ids[len(batch.ids)-1], protectedFlags|flagConversational, batch.earlier, batch.kinds, string(ids))
	if err != nil {
		return domain.Buffer{}, 0, fmt.Errorf("remove reviewed events: %w", err)
	}
	return s.finishRemoval(ctx, tx, batch.buffer, rows, len(batch.ids))
}
