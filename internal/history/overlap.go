package history

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"hash/maphash"
	"iter"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const clockDrift = 60_000

type overlap struct {
	cut     int64
	saved   []int64
	replies []waitingReply
}

type waitingReply struct {
	msgid string
	id    domain.MessageID
}

type wording struct {
	kind       domain.MessageKind
	nick, text string
}

type sighting struct {
	at          domain.UnixMilli
	said, msgid uint64
}

type liveLine struct {
	sighting
	id    domain.MessageID
	taken bool
}

type fetchedLine struct {
	sighting
	id       int64
	newest   domain.UnixMilli
	liveHead domain.MessageID
}

type liveChat struct {
	lines  []liveLine
	byTime []int
	msgids []uint64
}

type fingerprint struct{ seed maphash.Seed }

func (s *Store) findOverlaps(ctx context.Context, network domain.NetworkID) (Backfill, map[domain.BufferID]overlap, error) {
	tx, err := s.reader.BeginTx(ctx, nil)
	if err != nil {
		return Backfill{}, nil, fmt.Errorf("compare old and saved messages: %w", err)
	}
	defer rollback(tx)
	state, err := backfillState(ctx, tx, network)
	if err != nil {
		return Backfill{}, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.buffer_id,r.complete FROM backfill_rooms r JOIN buffers b ON b.id=r.buffer_id WHERE r.network_id=? AND NOT b.deleting`, network)
	if err != nil {
		return Backfill{}, nil, fmt.Errorf("list the fetched conversations: %w", err)
	}
	unfinished := false
	rooms, err := collect(rows, func(row *sql.Rows) (domain.BufferID, error) {
		var room domain.BufferID
		var complete bool
		err := row.Scan(&room, &complete)
		unfinished = unfinished || !complete
		return room, err
	})
	if err != nil {
		return Backfill{}, nil, fmt.Errorf("list the fetched conversations: %w", err)
	}
	if unfinished && !state.settled() {
		return Backfill{}, nil, ErrBackfillUnsettled
	}
	found := make(map[domain.BufferID]overlap, len(rooms))
	for _, room := range rooms {
		if found[room], err = findOverlap(ctx, tx, room, state.reserved.last); err != nil {
			return Backfill{}, nil, err
		}
	}
	return state, found, nil
}

func findOverlap(ctx context.Context, db queryer, room domain.BufferID, reserved domain.MessageID) (overlap, error) {
	words := fingerprint{maphash.MakeSeed()}
	var live []liveLine
	var replies []waitingReply
	for after := reserved; ; after = live[len(live)-1].id {
		saved, err := queryMessages(ctx, db, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.id>? AND m.flags & ? != 0 ORDER BY m.id LIMIT ?`,
			room, after, flagConversational, comparedAtOnce)
		if err != nil {
			return overlap{}, err
		}
		for _, m := range saved {
			if m.Reply == nil && m.Origin.ReplyTo != "" && len(live) < comparedAtOnce {
				replies = append(replies, waitingReply{msgid: m.Origin.ReplyTo, id: m.ID})
			}
			live = append(live, liveLine{sighting: sighting{at: m.Time, said: words.of(wordingOf(m)), msgid: words.ofID(m.MsgID)}, id: m.ID})
		}
		if len(saved) < comparedAtOnce {
			break
		}
	}
	if len(live) == 0 {
		return overlap{}, nil
	}
	var milliseconds bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM backfill_lines WHERE buffer_id=? AND ts%1000!=0)`, room).Scan(&milliseconds); err != nil {
		return overlap{}, fmt.Errorf("read how exact the fetched times are: %w", err)
	}
	chat := newLiveChat(live)
	out, err := chat.leaveOut(stagedBackwards(ctx, db, room, words), milliseconds)
	out.replies = replies
	return out, err
}

func wordingOf(m domain.Message) wording {
	if m.Via != "" {
		return wording{kind: m.Kind, nick: domain.Fold(m.Via), text: m.Origin.Lead + m.Text}
	}
	return wording{kind: m.Kind, nick: domain.Fold(m.Nick), text: m.Text}
}

func (f fingerprint) of(words wording) uint64 { return maphash.Comparable(f.seed, words) }

func (f fingerprint) ofID(msgid string) uint64 {
	if msgid == "" {
		return 0
	}
	return maphash.String(f.seed, msgid)
}

func stagedBackwards(ctx context.Context, db queryer, room domain.BufferID, words fingerprint) iter.Seq2[fetchedLine, error] {
	return func(yield func(fetchedLine, error) bool) {
		rows, err := db.QueryContext(ctx, `SELECT id,ts,sort_ts,live_head,kind,nick,text,coalesce(msgid,'') FROM backfill_lines
 WHERE buffer_id=? AND flags & ? != 0 ORDER BY id DESC`, room, flagConversational)
		if err != nil {
			yield(fetchedLine{}, fmt.Errorf("read the fetched messages: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var line fetchedLine
			var said wording
			var msgid string
			err := rows.Scan(&line.id, &line.at, &line.newest, &line.liveHead, &said.kind, &said.nick, &said.text, &msgid)
			said.nick = domain.Fold(said.nick)
			line.said, line.msgid = words.of(said), words.ofID(msgid)
			if !yield(line, err) || err != nil {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(fetchedLine{}, fmt.Errorf("read the fetched messages: %w", err))
		}
	}
}

func newLiveChat(lines []liveLine) *liveChat {
	chat := &liveChat{lines: lines, byTime: make([]int, len(lines))}
	for i, line := range lines {
		chat.byTime[i] = i
		if line.msgid != 0 {
			chat.msgids = append(chat.msgids, line.msgid)
		}
	}
	slices.Sort(chat.msgids)
	slices.SortFunc(chat.byTime, func(a, b int) int {
		return cmp.Or(cmp.Compare(lines[a].at, lines[b].at), cmp.Compare(a, b))
	})
	return chat
}

func (c *liveChat) leaveOut(fetched iter.Seq2[fetchedLine, error], milliseconds bool) (overlap, error) {
	var out overlap
	hasCopy := c.hasExactCopy
	if !milliseconds {
		hasCopy = c.copiesInOrder()
	}
	earliest := c.lines[c.byTime[0]].at
	kept := false
	for line, err := range fetched {
		if err != nil {
			return overlap{}, err
		}
		if line.newest < wholeSecond(earliest)-clockDrift {
			break
		}
		switch {
		case !hasCopy(line):
			kept = true
		case kept:
			out.saved = append(out.saved, line.id)
		default:
			out.cut = line.id
		}
	}
	return out, nil
}

func (c *liveChat) hasExactCopy(line fetchedLine) bool {
	if line.msgid != 0 {
		if _, found := slices.BinarySearch(c.msgids, line.msgid); found {
			return true
		}
	}
	first, _ := slices.BinarySearchFunc(c.byTime, line.at, func(i int, at domain.UnixMilli) int { return cmp.Compare(c.lines[i].at, at) })
	for _, i := range c.byTime[first:] {
		live := &c.lines[i]
		if live.at != line.at {
			break
		}
		if !live.taken && live.id <= line.liveHead && live.said == line.said && (live.msgid == 0 || line.msgid == 0) {
			live.taken = true
			return true
		}
	}
	return false
}

func (c *liveChat) copiesInOrder() func(fetchedLine) bool {
	next := len(c.lines)
	return func(line fetchedLine) bool {
		if line.at < wholeSecond(line.newest) {
			next = 0
		}
		for next--; next >= 0; next-- {
			live := c.lines[next]
			if live.id <= line.liveHead && live.said == line.said && wholeSecond(live.at) == line.at {
				return true
			}
		}
		return false
	}
}

func wholeSecond(at domain.UnixMilli) domain.UnixMilli { return at - at%1000 }
