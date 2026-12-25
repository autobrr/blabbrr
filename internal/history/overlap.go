package history

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	clockDrift   = 60_000
	certainMatch = 10
	likelyMatch  = 1
	oddLine      = 2
)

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
	id    int64
	at    domain.UnixMilli
	msgid string
	said  int
}

type phrasebook map[wording]int

func (p phrasebook) number(words wording) int {
	if _, ok := p[words]; !ok {
		p[words] = len(p)
	}
	return p[words]
}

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
	rows, err := tx.QueryContext(ctx, `SELECT r.buffer_id,CASE r.saved WHEN 0 THEN 9223372036854775807 ELSE r.saved END FROM backfill_rooms r JOIN buffers b ON b.id=r.buffer_id WHERE r.network_id=? AND NOT b.deleting`, network)
	if err != nil {
		return Backfill{}, nil, fmt.Errorf("list the fetched conversations: %w", err)
	}
	type fetchedRoom struct {
		id           domain.BufferID
		savedThrough domain.MessageID
	}
	rooms, err := collect(rows, func(row *sql.Rows) (fetchedRoom, error) {
		var room fetchedRoom
		err := row.Scan(&room.id, &room.savedThrough)
		return room, err
	})
	if err != nil {
		return Backfill{}, nil, fmt.Errorf("list the fetched conversations: %w", err)
	}
	found := make(map[domain.BufferID]overlap, len(rooms))
	for _, room := range rooms {
		saved, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.id>? AND m.id<=? AND m.flags & ? != 0 ORDER BY m.id LIMIT ?`,
			room.id, state.reserved.last, room.savedThrough, flagConversational, overlapWindow)
		if err != nil {
			return Backfill{}, nil, err
		}
		if len(saved) == 0 {
			continue
		}
		if found[room.id], err = findOverlap(ctx, tx, room.id, saved); err != nil {
			return Backfill{}, nil, err
		}
	}
	return state, found, nil
}

func findOverlap(ctx context.Context, db queryer, room domain.BufferID, saved []domain.Message) (overlap, error) {
	var out overlap
	phrases := make(phrasebook)
	live := make([]sighting, 0, len(saved))
	for _, m := range saved {
		live = append(live, sighting{id: int64(m.ID), at: m.Time, msgid: m.MsgID, said: phrases.number(wordingOf(m))})
		if m.Reply == nil && m.Origin.ReplyTo != "" {
			out.replies = append(out.replies, waitingReply{msgid: m.Origin.ReplyTo, id: m.ID})
		}
	}
	fetched, err := stagedNear(ctx, db, room, live, phrases)
	if err != nil || len(fetched) == 0 {
		return out, err
	}
	var end domain.UnixMilli
	if err := db.QueryRowContext(ctx, `SELECT max(r.until,(SELECT ts FROM backfill_lines WHERE buffer_id=r.buffer_id ORDER BY id DESC LIMIT 1)) FROM backfill_rooms r WHERE r.buffer_id=?`, room).Scan(&end); err != nil {
		return overlap{}, fmt.Errorf("find where the fetch ended: %w", err)
	}
	first := firstShared(live, fetched, wholeSecond(end))
	if first < len(fetched) {
		out.cut = fetched[first].id
	}
	out.saved = strayCopies(live, fetched, first)
	return out, nil
}

func wordingOf(m domain.Message) wording {
	if m.Via != "" {
		return wording{kind: m.Kind, nick: domain.Fold(m.Via), text: m.Origin.Lead + m.Text}
	}
	return wording{kind: m.Kind, nick: domain.Fold(m.Nick), text: m.Text}
}

func stagedNear(ctx context.Context, db queryer, room domain.BufferID, live []sighting, phrases phrasebook) ([]sighting, error) {
	from, through := live[0].at, live[0].at
	numbered := make(map[string]bool)
	for _, line := range live {
		from, through = min(from, line.at), max(through, line.at)
		if line.msgid != "" {
			numbered[line.msgid] = true
		}
	}
	from = wholeSecond(from)
	rows, err := db.QueryContext(ctx, `SELECT id,ts,kind,nick,text,coalesce(msgid,'') FROM backfill_lines
 WHERE buffer_id=? AND ts BETWEEN ? AND ? AND flags & ? != 0 ORDER BY id`, room, from-clockDrift, through+clockDrift, flagConversational)
	if err != nil {
		return nil, fmt.Errorf("read old messages near the first saved one: %w", err)
	}
	near, err := collect(rows, func(row *sql.Rows) (sighting, error) {
		var line sighting
		var words wording
		err := row.Scan(&line.id, &line.at, &words.kind, &words.nick, &words.text, &line.msgid)
		words.nick = domain.Fold(words.nick)
		line.said = phrases.number(words)
		return line, err
	})
	if err != nil {
		return nil, fmt.Errorf("read old messages near the first saved one: %w", err)
	}
	return slices.DeleteFunc(near, func(line sighting) bool {
		return (line.at < from || line.at > through) && !numbered[line.msgid]
	}), nil
}

func firstShared(live, fetched []sighting, lastSecond domain.UnixMilli) int {
	type alignment struct{ score, first int }
	better := func(a, b alignment) alignment {
		if b.score > a.score || b.score == a.score && b.first > a.first {
			return b
		}
		return a
	}
	fetchedWords := make(map[int]bool)
	for _, line := range fetched {
		fetchedWords[line.said] = true
	}
	skipping := make([]int, len(live))
	begin := make([]int, len(live)+1)
	for j, heard := range live {
		switch {
		case fetchedWords[heard.said]:
			skipping[j] = oddLine
		case wholeSecond(heard.at) >= lastSecond:
			skipping[j] = likelyMatch
		}
		begin[j+1] = begin[j] - skipping[j]
	}
	const impossible = -1 << 30
	above := make([]alignment, len(live)+1)
	for j := range above {
		above[j].score = impossible
	}
	row := slices.Clone(above)
	for i, line := range fetched {
		for j, heard := range live {
			best := better(alignment{above[j+1].score - oddLine, above[j+1].first}, alignment{row[j].score - skipping[j], row[j].first})
			if weight := line.weight(heard, lastSecond); weight > 0 {
				before := better(above[j], alignment{begin[j], i})
				best = better(best, alignment{before.score + weight, before.first})
			}
			row[j+1] = best
		}
		above, row = row, above
	}
	best := alignment{0, len(fetched)}
	for _, whole := range above[1:] {
		best = better(best, whole)
	}
	return best.first
}

func strayCopies(live, fetched []sighting, first int) []int64 {
	unclaimed := make(map[int][]sighting)
	for _, line := range live {
		unclaimed[line.said] = append(unclaimed[line.said], line)
	}
	claim := func(line sighting) bool {
		heard := unclaimed[line.said]
		at := slices.IndexFunc(heard, line.isExactly)
		if at >= 0 {
			unclaimed[line.said] = slices.Delete(heard, at, at+1)
		}
		return at >= 0
	}
	for _, line := range fetched[first:] {
		claim(line)
	}
	var stray []int64
	for _, line := range slices.Backward(fetched[:first]) {
		if claim(line) {
			stray = append(stray, line.id)
		}
	}
	return stray
}

func (line sighting) weight(live sighting, lastSecond domain.UnixMilli) int {
	switch {
	case line.isExactly(live):
		return certainMatch
	case !line.isRoughly(live):
		return 0
	case line.at < lastSecond:
		return certainMatch
	default:
		return likelyMatch
	}
}

func (line sighting) isExactly(live sighting) bool {
	if line.said != live.said {
		return false
	}
	if line.msgid != "" && live.msgid != "" {
		return line.msgid == live.msgid
	}
	return line.at == live.at && line.at != wholeSecond(line.at)
}

func (line sighting) isRoughly(live sighting) bool {
	return line.said == live.said && (line.msgid == "" || live.msgid == "") &&
		line.at == wholeSecond(line.at) && line.at == wholeSecond(live.at)
}

func wholeSecond(at domain.UnixMilli) domain.UnixMilli { return at - at%1000 }
