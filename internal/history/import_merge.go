package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type savedLine struct {
	received             int64
	live, eligible, link bool
	id                   domain.MessageID
	at                   domain.UnixMilli
	kind                 domain.MessageKind
	nick, text, msgid    string
	style                any
	block                int64
}

const maxDelayedTimes = 4096

const savedFields = `SELECT m.id,m.ts,` + messageKind + `,` + messageNick + `,coalesce(m.msgid,''),coalesce(m.text,''),m.style,coalesce(m.block_id,0),coalesce(m.received,m.ts/1000),m.received IS NOT NULL,m.flags & ?1=0 AND m.client_tag IS NULL,m.flags & ?2!=0`

type savedLines struct {
	db         *sql.DB
	byTime     *sql.Stmt
	room       domain.BufferID
	after      domain.MessageID
	page       []savedLine
	done       bool
	blockID    int64
	block      *decodedBlock
	delayed    map[domain.UnixMilli]bool
	tie        map[[32]byte]int
	tieAt      domain.UnixMilli
	checkLater bool
}

func (s *savedLines) load(ctx context.Context, after domain.MessageID, at *domain.UnixMilli) ([]savedLine, bool, error) {
	var rows *sql.Rows
	var err error
	if at == nil {
		rows, err = s.db.QueryContext(ctx, savedFields+" FROM message_log m WHERE buffer_id=?3 AND m.id>?4 ORDER BY m.id LIMIT 256", protectedFlags, flagLink, s.room, after)
	} else {
		rows, err = s.byTime.QueryContext(ctx, protectedFlags, flagLink, s.room, after, *at)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var page []savedLine
	var bytes int
	for rows.Next() {
		var line savedLine
		if err := rows.Scan(&line.id, &line.at, &line.kind, &line.nick, &line.msgid, &line.text, &line.style, &line.block, &line.received, &line.live, &line.eligible, &line.link); err != nil {
			return nil, false, err
		}
		page = append(page, line)
		bytes += len(line.text) + len(line.nick) + len(line.msgid)
		if bytes >= 2<<20 {
			break
		}
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		return nil, false, err
	}

	for i := range page {
		line := &page[i]
		if line.block == 0 {
			continue
		}
		if s.blockID != line.block {
			var data []byte
			if err := s.db.QueryRowContext(ctx, "SELECT data FROM history_blocks WHERE id=?", line.block).Scan(&data); err != nil {
				return nil, false, err
			}
			s.block, err = loadBlock(data)
			if err != nil {
				return nil, false, err
			}
			s.blockID = line.block
		}
		original, err := s.block.find(line.id)
		if err != nil {
			return nil, false, err
		}
		line.text = original.text
		if original.style != "" {
			line.style = original.style
		}
	}

	return page, len(page) < 256 && bytes < 2<<20, nil
}

type importStep struct {
	position int64
	slot     domain.MessageID
	old      savedLine
	fresh    Draft
}

func (s importStep) bytes() int {
	return s.payload() + 512
}

func (s importStep) payload() int {
	return len(s.old.text) + len(s.fresh.Text) + len(s.fresh.Style)*40 + len(s.old.nick) + len(s.fresh.Nick) + len(s.old.msgid) + len(s.fresh.MsgID)
}

func (s *importStep) oldEnough(cutoff time.Time) bool {
	if s.old.id != 0 {
		return oldEnough(s.old.at, s.old.received, s.old.live, cutoff)
	}
	return oldEnough(s.fresh.Time, 0, false, cutoff)
}

func (s importStep) estimate(compress bool) int64 {
	payload := int64(s.payload())
	if compress {
		return 212 + payload*3/4
	}
	if s.fresh.Kind.Conversational() || s.old.kind.Conversational() {
		return 160 + payload*3
	}
	return 128 + payload
}

func sameLine(kind domain.MessageKind, nick, text, msgid string) [32]byte {
	who := domain.Fold(nick)
	return sha256.Sum256([]byte(string(kind) + ":" + strconv.Itoa(len(who)) + ":" + who + strconv.Itoa(len(msgid)) + ":" + msgid + text))
}

func (s *savedLines) count(old savedLine) error {
	key := sameLine(old.kind, old.nick, old.text, old.msgid)
	if _, seen := s.tie[key]; !seen && len(s.tie) >= 65536 {
		return errors.New("too many distinct saved lines in one millisecond. Use a separate archive")
	}
	s.tie[key]++
	return nil
}

func (s *savedLines) countDelayed(ctx context.Context, at domain.UnixMilli, after domain.MessageID) error {
	for {
		rows, done, err := s.load(ctx, after, &at)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := s.count(row); err != nil {
				return err
			}
		}
		if done {
			return nil
		}
		after = rows[len(rows)-1].id
	}
}

func (s *savedLines) match(ctx context.Context, src *ArchiveLine, move func(savedLine) error) (bool, error) {
	if src != nil && (s.tie == nil || s.tieAt != src.Time) {
		if s.tie == nil {
			s.tie = make(map[[32]byte]int)
		}
		clear(s.tie)
		s.tieAt = src.Time
		s.checkLater = s.delayed[src.Time] || len(s.delayed) == maxDelayedTimes
	}
	for {
		if len(s.page) == 0 && !s.done {
			var err error
			s.page, s.done, err = s.load(ctx, s.after, nil)
			if err != nil {
				return false, err
			}
		}
		if len(s.page) == 0 || src != nil && s.page[0].at > src.Time {
			break
		}
		old := s.page[0]
		if src != nil && old.at == src.Time {
			if err := s.count(old); err != nil {
				return false, err
			}
		}
		if err := move(old); err != nil {
			return false, err
		}
		s.after = old.id
		s.page = s.page[1:]
	}
	if src == nil {
		return false, nil
	}
	var key [32]byte
	if src.original != nil {
		key = *src.original
	} else {
		key = sameLine(src.Kind, src.Nick, src.Text, src.MsgID)
	}
	if s.checkLater && s.tie[key] == 0 && len(s.page) > 0 {
		if err := s.countDelayed(ctx, src.Time, s.page[0].id); err != nil {
			return false, err
		}
		s.checkLater = false
	}
	if s.tie[key] == 0 {
		return false, nil
	}
	s.tie[key]--
	return true, nil
}

func (p *ImportPlan) scan(ctx context.Context, db *sql.DB, src ArchiveSource, r roomPlan, emit func(importStep) error) (roomResult, error) {
	var result roomResult
	stats := &result.stats
	stats.Buffers = 1
	stats.ByKind = make(map[domain.MessageKind]ImportCounts)
	if r.target == 0 {
		stats.NewBuffers = 1
	}
	hash, err := p.fingerprint(r.room)
	if err != nil {
		return result, err
	}
	old := savedLines{db: db, room: r.target, delayed: r.delayed}
	if len(r.delayed) > 0 {
		old.byTime, err = db.PrepareContext(ctx, savedFields+" FROM message_log m INDEXED BY messages_time WHERE buffer_id=?3 AND m.id>?4 AND m.ts=?5 ORDER BY m.id LIMIT 256")
		if err != nil {
			return result, err
		}
		defer old.byTime.Close()
	}
	var position int64
	var adjustments [DefaultRecentMessages]int64
	assign := func(step importStep) error {
		result.slots++
		step.slot = result.slots
		position++
		step.position = position
		stats.Estimate += step.estimate(false)
		if emit == nil {
			if r.compress && !r.filling() {
				tail := &adjustments[(position-1)%DefaultRecentMessages]
				p.Report.Estimate += *tail
				*tail = 0
				if step.oldEnough(p.cutoff) {
					*tail = step.estimate(true) - step.estimate(false)
				}
			}
			if p.labels != nil {
				p.labels.count(step.fresh)
			}
			return nil
		}
		return emit(step)
	}
	unreadReached := false
	shift := func(line savedLine) error {
		if line.id > r.read {
			unreadReached = true
		}
		if result.slots == 0 {
			return nil
		}
		if err := assign(importStep{old: line}); err != nil {
			return err
		}
		stats.Renumbered++
		if line.id <= r.read {
			result.read = result.slots
		}
		return nil
	}
	var time domain.UnixMilli
	var last int64
	shiftRemaining := false
	reserve := r.original == 0 && r.prior == nil || r.prior != nil && r.prior.first > 0
	useSourceRead := reserve && (r.prior == nil || !r.unread || r.read == 0 && r.original == 0)
	err = src.ReadRoom(ctx, r.room, func(line ArchiveLine) error {
		if err := hash.add(line); err != nil {
			return err
		}
		if r.room.Kind == "" || line.Kind == "" {
			stats.count("", ImportCounts{Unsupported: 1})
			return nil
		}
		if line.ID <= 0 || last != 0 && (line.Time < time || line.Time == time && line.ID <= last) {
			return fmt.Errorf("message %d is out of source order", line.ID)
		}
		time, last = line.Time, line.ID
		if r.prior != nil && !r.prior.skipped.Includes(line.Kind) {
			stats.count(line.Kind, ImportCounts{Processed: 1})
			if reserve {
				result.slots++
			}
			return nil
		}
		if useSourceRead && (r.room.ReadThrough != nil && line.ID > *r.room.ReadThrough ||
			r.room.ReadBefore != nil && line.Time > *r.room.ReadBefore) {
			unreadReached = true
		}
		if p.options.Skip.Includes(line.Kind) {
			stats.count(line.Kind, ImportCounts{Skipped: 1})
			if reserve {
				result.slots++
			}
			return nil
		}
		if !reserve && r.original > 0 && line.Time <= r.latest {
			if line.Time >= r.earliest {
				stats.Overlap++
				matched, err := old.match(ctx, &line, shift)
				if err != nil {
					return err
				}
				if matched {
					stats.Matches++
					if p.options.Overlap != "keep" {
						stats.count(line.Kind, ImportCounts{Existing: 1})
						return nil
					}
				}
			}
			shiftRemaining = true
		} else if shiftRemaining {
			if _, err := old.match(ctx, nil, shift); err != nil {
				return err
			}
			shiftRemaining = false
		}
		stats.count(line.Kind, ImportCounts{Added: 1})
		if err := assign(importStep{fresh: line.Draft}); err != nil {
			return err
		}
		if reserve {
			if useSourceRead && !unreadReached {
				result.read = result.slots
			}
		} else {
			if !r.unread || !unreadReached && line.Time <= r.latest {
				result.read = result.slots
			}
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if shiftRemaining {
		if _, err := old.match(ctx, nil, shift); err != nil {
			return result, err
		}
	}
	result.digest = hash.value()
	return result, nil
}
