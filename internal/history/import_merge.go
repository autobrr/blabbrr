package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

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

type savedLines struct {
	db    *sql.DB
	room  domain.BufferID
	after domain.MessageID
	page  []savedLine
	at    domain.UnixMilli
	tie   map[[32]byte]int
	tieAt domain.UnixMilli
}

func (s *savedLines) next(ctx context.Context) (*savedLine, error) {
	if len(s.page) == 0 {
		if s.db == nil {
			return nil, nil
		}
		rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.ts,`+messageKind+`,`+messageNick+`,coalesce(m.msgid,''),coalesce(m.text,''),m.style,coalesce(m.block_id,0),coalesce(m.received,m.ts/1000),m.received IS NOT NULL,m.flags & ?1=0 AND m.client_tag IS NULL,m.flags & ?2!=0
 FROM message_log m WHERE buffer_id=?3 AND m.id>?4 ORDER BY m.id LIMIT 256`, protectedFlags, flagLink, s.room, s.after)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var bytes int
		for rows.Next() {
			var line savedLine
			if err := rows.Scan(&line.id, &line.at, &line.kind, &line.nick, &line.msgid, &line.text, &line.style, &line.block, &line.received, &line.live, &line.eligible, &line.link); err != nil {
				return nil, err
			}
			if s.after != 0 && line.at < s.at {
				return nil, errors.New("saved messages are out of time order. Choose a separate archive with --name to keep their order intact")
			}
			s.after, s.at = line.id, line.at
			s.page = append(s.page, line)
			bytes += len(line.text) + len(line.nick) + len(line.msgid)
			if bytes >= 2<<20 {
				break
			}
		}
		if err := errors.Join(rows.Close(), rows.Err()); err != nil {
			return nil, err
		}
		if len(s.page) == 0 {
			s.db = nil
			return nil, nil
		}
		var current int64
		var b *decodedBlock
		for i := range s.page {
			line := &s.page[i]
			if line.block == 0 {
				continue
			}
			if current != line.block {
				var data []byte
				if err := s.db.QueryRowContext(ctx, "SELECT data FROM history_blocks WHERE id=?", line.block).Scan(&data); err != nil {
					return nil, err
				}
				b, err = loadBlock(data)
				if err != nil {
					return nil, err
				}
				current = line.block
			}
			original, err := b.find(line.id)
			if err != nil {
				return nil, err
			}
			line.text = original.text
			if original.style != "" {
				line.style = original.style
			}
		}
	}
	return &s.page[0], nil
}

type importStep struct {
	slot  domain.MessageID
	old   savedLine
	fresh Draft
}

func (s importStep) bytes() int {
	return s.payload() + 512
}

func (s importStep) payload() int {
	return len(s.old.text) + len(s.fresh.Text) + len(s.fresh.Style)*40 + len(s.old.nick) + len(s.fresh.Nick) + len(s.old.msgid) + len(s.fresh.MsgID)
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

func (s *savedLines) match(ctx context.Context, src *ArchiveLine, move func(savedLine) error) (bool, error) {
	if src != nil && src.Time != s.tieAt {
		clear(s.tie)
		s.tieAt = src.Time
	}
	for {
		old, err := s.next(ctx)
		if err != nil {
			return false, err
		}
		if old == nil || src != nil && old.at > src.Time {
			break
		}
		if src != nil && old.at == src.Time {
			if s.tie == nil {
				s.tie = make(map[[32]byte]int)
			}
			if len(s.tie) >= 65536 {
				return false, errors.New("too many distinct saved lines in one millisecond. Use a separate archive")
			}
			s.tie[sameLine(old.kind, old.nick, old.text, old.msgid)]++
		}
		if err := move(*old); err != nil {
			return false, err
		}
		s.page = s.page[1:]
	}
	if src != nil && len(s.tie) != 0 {
		var key [32]byte
		if src.original != nil {
			key = *src.original
		} else {
			key = sameLine(src.Kind, src.Nick, src.Text, src.MsgID)
		}
		if s.tie[key] != 0 {
			s.tie[key]--
			return true, nil
		}
	}
	return false, nil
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
	old := savedLines{db: db, room: r.target}
	assign := func(step importStep) error {
		result.slots++
		step.slot = result.slots
		stats.Estimate += step.estimate(p.options.Compress)
		if emit == nil {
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
			}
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
