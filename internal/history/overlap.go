package history

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"hash/maphash"
	"iter"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	clockDrift = 60_000
	clockAhead = 10 * time.Minute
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
	at          domain.UnixMilli
	said, msgid uint64
	unlabeled   uint64
	unaddressed bool
}

func (live sighting) sameWords(fetched sighting) bool {
	return live.said == fetched.said || fetched.unaddressed && live.unlabeled == fetched.said
}

type liveLine struct {
	sighting
	id          domain.MessageID
	newest      domain.UnixMilli
	late        bool
	unconfirmed bool
	taken       bool
}

type fetchedLine struct {
	sighting
	id       int64
	newest   domain.UnixMilli
	liveHead domain.MessageID
}

type liveChat struct {
	lines        []liveLine
	byTime       []int
	msgids       map[uint64][]int
	unconfirmed  map[uint64][]int
	milliseconds bool
	next         int
	parted       bool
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
	if state.settled() {
		return state, nil, nil
	}
	rooms, err := fetchedRooms(ctx, tx, network)
	if err != nil {
		return Backfill{}, nil, err
	}
	found := make(map[domain.BufferID]overlap, len(rooms))
	notices, err := privateNotices(ctx, tx, network, state.reserved.last)
	if err != nil {
		return Backfill{}, nil, err
	}
	for _, room := range rooms {
		if found[room], err = findOverlap(ctx, tx, room, state.reserved.last, notices[room]); err != nil {
			return Backfill{}, nil, err
		}
	}
	return state, found, nil
}

func fetchedRooms(ctx context.Context, tx *sql.Tx, network domain.NetworkID) ([]domain.BufferID, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.buffer_id,r.complete FROM backfill_rooms r JOIN buffers b ON b.id=r.buffer_id WHERE r.network_id=? AND NOT b.deleting`, network)
	if err != nil {
		return nil, fmt.Errorf("list the fetched conversations: %w", err)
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
		return nil, fmt.Errorf("list the fetched conversations: %w", err)
	}
	if unfinished {
		return nil, ErrBackfillUnsettled
	}
	return rooms, nil
}

func privateNotices(ctx context.Context, tx *sql.Tx, network domain.NetworkID, reserved domain.MessageID) (map[domain.BufferID][]domain.Message, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.buffer_id,b.folded FROM backfill_rooms r JOIN buffers b ON b.id=r.buffer_id WHERE r.network_id=? AND b.kind=?`, network, string(domain.BufferQuery))
	if err != nil {
		return nil, fmt.Errorf("list the fetched private chats: %w", err)
	}
	people := make(map[string]domain.BufferID)
	_, err = collect(rows, func(row *sql.Rows) (struct{}, error) {
		var room domain.BufferID
		var name string
		err := row.Scan(&room, &name)
		people[name] = room
		return struct{}{}, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the fetched private chats: %w", err)
	}
	notices := make(map[domain.BufferID][]domain.Message)
	for after := reserved; len(people) > 0; {
		page, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.buffer_id=(SELECT id FROM buffers WHERE network_id=? AND kind=?) AND m.id>? AND `+messageKind+`=? AND m.flags&?=0 ORDER BY m.id LIMIT ?`,
			network, string(domain.BufferServer), after, string(domain.KindNotice), flagRefused|flagDirect, comparedAtOnce)
		if err != nil {
			return nil, err
		}
		for _, m := range page {
			after = m.ID
			person := noticeWith(&m)
			if room, fetched := people[domain.Fold(person)]; fetched {
				notices[room] = append(notices[room], m)
			}
		}
		if len(page) < comparedAtOnce {
			break
		}
	}
	return notices, nil
}

// noticeWith names the other side of a private notice, which live chat keeps
// in the server conversation, and brings its text back to what was said.
func noticeWith(m *domain.Message) string {
	if to, text, sent := strings.Cut(m.Text, ": "); m.Self && sent {
		m.Text = text
		return to
	}
	return m.Nick
}

func findOverlap(ctx context.Context, db queryer, room domain.BufferID, reserved domain.MessageID, notices []domain.Message) (overlap, error) {
	words := fingerprint{maphash.MakeSeed()}
	channel, err := foldedName(ctx, db, room)
	if err != nil {
		return overlap{}, err
	}
	var live []liveLine
	var replies []waitingReply
	for after := reserved; ; {
		saved, err := queryMessages(ctx, db, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.id>? AND m.flags & ? = ? ORDER BY m.id LIMIT ?`,
			room, after, flagConversational|flagRefused|flagDirect, flagConversational, comparedAtOnce)
		if err != nil {
			return overlap{}, err
		}
		for _, m := range saved {
			if m.Reply == nil && m.Origin.ReplyTo != "" {
				replies = append(replies, waitingReply{msgid: m.Origin.ReplyTo, id: m.ID})
			}
			live, after = append(live, asLive(words, m, channel)), m.ID
		}
		if len(saved) < comparedAtOnce {
			break
		}
	}
	for _, m := range notices {
		live = append(live, asLive(words, m, ""))
	}
	slices.SortStableFunc(live, inOrderOfArrival)
	if len(live) == 0 {
		return overlap{}, nil
	}
	var milliseconds bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM backfill_lines WHERE buffer_id=? AND ts%1000!=0)`, room).Scan(&milliseconds); err != nil {
		return overlap{}, fmt.Errorf("read how exact the fetched times are: %w", err)
	}
	out, err := newLiveChat(live, milliseconds).leaveOut(stagedBackwards(ctx, db, room, words))
	out.replies = replies
	return out, err
}

// asLive puts a message that the server answered late where the answer arrived.
func asLive(words fingerprint, m domain.Message, channel string) liveLine {
	said := wordingOf(m)
	return liveLine{
		sighting: sighting{at: heardAt(m), said: words.of(said), msgid: words.ofID(m.MsgID), unlabeled: words.withoutLabel(said, channel)},
		id:       max(m.ID, m.Echoed.After), late: m.Echoed.After != 0, unconfirmed: m.Unconfirmed,
	}
}

func inOrderOfArrival(a, b liveLine) int {
	switch {
	case a.id != b.id || a.late == b.late:
		return cmp.Compare(a.id, b.id)
	case a.late:
		return 1
	}
	return -1
}

func foldedName(ctx context.Context, db queryer, room domain.BufferID) (string, error) {
	var name string
	if err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT folded FROM buffers WHERE id=?),'')`, room).Scan(&name); err != nil {
		return "", fmt.Errorf("read the name of conversation %d: %w", room, err)
	}
	return name, nil
}

func wordingOf(m domain.Message) wording {
	if m.Via != "" {
		return wording{kind: m.Kind, nick: domain.Fold(m.Via), text: m.Origin.Lead + m.Text}
	}
	return wording{kind: m.Kind, nick: domain.Fold(m.Nick), text: m.Text}
}

func (f fingerprint) of(words wording) uint64 { return maphash.Comparable(f.seed, words) }

func (f fingerprint) withoutLabel(words wording, channel string) uint64 {
	_, text, labeled := cutLabel(words.text, channel)
	if !labeled {
		return 0
	}
	words.text = text
	return f.of(words)
}

func cutLabel(text, channel string) (target, said string, labeled bool) {
	target, said, labeled = strings.Cut(text, ": ")
	at := strings.IndexByte(target, '#')
	labeled = labeled && at > 0 && domain.Fold(target[at:]) == channel && !strings.ContainsFunc(target[:at], notARank)
	return target, said, labeled
}

func notARank(symbol rune) bool {
	return unicode.IsLetter(symbol) || unicode.IsDigit(symbol) || unicode.IsSpace(symbol)
}

func (d Draft) Unaddressed() bool { return unaddressed(d.Time, d.Origin.User) && d.Origin.Aside == "" }

func unaddressed(at domain.UnixMilli, user string) bool { return user == "" && at%1000 == 0 }

func (f fingerprint) ofID(msgid string) uint64 {
	if msgid == "" {
		return 0
	}
	return maphash.String(f.seed, msgid)
}

func stagedBackwards(ctx context.Context, db queryer, room domain.BufferID, words fingerprint) iter.Seq2[fetchedLine, error] {
	return func(yield func(fetchedLine, error) bool) {
		rows, err := db.QueryContext(ctx, `SELECT id,ts,sort_ts,live_head,kind,nick,text,coalesce(msgid,''),coalesce(userhost,'') FROM backfill_lines
 WHERE buffer_id=? ORDER BY id DESC`, room)
		if err != nil {
			yield(fetchedLine{}, fmt.Errorf("read the fetched messages: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var line fetchedLine
			var said wording
			var msgid, user string
			err := rows.Scan(&line.id, &line.at, &line.newest, &line.liveHead, &said.kind, &said.nick, &said.text, &msgid, &user)
			said.nick = domain.Fold(said.nick)
			line.said, line.msgid, line.unaddressed = words.of(said), words.ofID(msgid), unaddressed(line.at, user)
			if !yield(line, err) || err != nil {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(fetchedLine{}, fmt.Errorf("read the fetched messages: %w", err))
		}
	}
}

func newLiveChat(lines []liveLine, fetchedMilliseconds bool) *liveChat {
	chat := &liveChat{
		lines: lines, byTime: make([]int, len(lines)), msgids: make(map[uint64][]int), unconfirmed: make(map[uint64][]int),
		milliseconds: fetchedMilliseconds, next: len(lines),
	}
	var newest domain.UnixMilli
	for i := range lines {
		chat.byTime[i] = i
		if lines[i].unconfirmed {
			chat.unconfirmed[lines[i].said] = append(chat.unconfirmed[lines[i].said], i)
			if words := lines[i].unlabeled; words != 0 {
				chat.unconfirmed[words] = append(chat.unconfirmed[words], i)
			}
			continue
		}
		newest = max(newest, lines[i].at)
		lines[i].newest = newest
		chat.milliseconds = chat.milliseconds || lines[i].at%1000 != 0
		if id := lines[i].msgid; id != 0 {
			chat.msgids[id] = append(chat.msgids[id], i)
		}
	}
	slices.SortFunc(chat.byTime, func(a, b int) int {
		return cmp.Or(cmp.Compare(lines[a].at, lines[b].at), cmp.Compare(a, b))
	})
	return chat
}

func (c *liveChat) leaveOut(fetched iter.Seq2[fetchedLine, error]) (overlap, error) {
	var out overlap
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
		case !c.takeCopy(line):
			kept = true
		case kept:
			out.saved = append(out.saved, line.id)
		default:
			out.cut = line.id
		}
	}
	return out, nil
}

func (c *liveChat) takeCopy(line fetchedLine) bool {
	if i := c.sameID(line); i >= 0 {
		c.lines[i].taken = true
		c.next = min(c.next, i)
		return true
	}
	if c.parted || c.wentBack(line.at, line.newest) {
		c.parted = true
		return false
	}
	if c.milliseconds && c.takeInMillisecond(line) || !c.milliseconds && c.takeInOrder(line) {
		return true
	}
	c.parted = !c.excuse(line)
	return false
}

func (c *liveChat) sameID(line fetchedLine) int {
	if line.msgid != 0 {
		for _, i := range c.msgids[line.msgid] {
			if live := &c.lines[i]; !live.taken && live.said == line.said {
				return i
			}
		}
	}
	return -1
}

func (c *liveChat) excuse(line fetchedLine) bool {
	i := c.unanswered(line)
	if i >= 0 {
		c.lines[i].taken = true
	}
	return i >= 0
}

func (c *liveChat) unanswered(line fetchedLine) int {
	for _, i := range slices.Backward(c.unconfirmed[line.said]) {
		live := &c.lines[i]
		if !live.taken && live.sameWords(line.sighting) && live.id <= line.liveHead && max(live.at-line.at, line.at-live.at) <= clockDrift {
			return i
		}
	}
	return -1
}

// takeAnywhere takes the first copy of a line, whatever surrounds it.
func (c *liveChat) takeAnywhere(line fetchedLine, whole bool) (int, bool) {
	at := c.sameID(line)
	end := line.at + 1
	if whole {
		end = line.at + 1000
	}
	first, _ := slices.BinarySearchFunc(c.byTime, line.at, c.compareTime)
	for _, i := range c.byTime[first:] {
		if at >= 0 || c.lines[i].at >= end {
			break
		}
		if c.equals(i, line) {
			at = i
		}
	}
	if at < 0 {
		at = c.unanswered(line)
	}
	if at >= 0 {
		c.lines[at].taken = true
	}
	return at, at >= 0
}

func (c *liveChat) compareTime(i int, at domain.UnixMilli) int { return cmp.Compare(c.lines[i].at, at) }

func (c *liveChat) takeInMillisecond(line fetchedLine) bool {
	end, _ := slices.BinarySearchFunc(c.byTime, line.at+1, c.compareTime)
	for _, i := range slices.Backward(c.byTime[:end]) {
		if c.lines[i].at != line.at {
			break
		}
		if c.provesCopy(i, line) {
			c.lines[i].taken = true
			return true
		}
	}
	return false
}

func (c *liveChat) takeInOrder(line fetchedLine) bool {
	for i, live := range slices.Backward(c.lines[:c.next]) {
		if live.at == line.at && c.provesCopy(i, line) {
			c.lines[i].taken = true
			c.next = i
			return true
		}
	}
	return false
}

func (c *liveChat) provesCopy(i int, line fetchedLine) bool {
	return c.equals(i, line) && !c.wentBack(c.lines[i].at, c.lines[i].newest)
}

func (c *liveChat) equals(i int, line fetchedLine) bool {
	live := c.lines[i]
	return !live.taken && !live.unconfirmed && live.id <= line.liveHead && live.sameWords(line.sighting) && line.msgid == 0 && (live.msgid == 0 || !c.milliseconds)
}

func (c *liveChat) wentBack(at, newest domain.UnixMilli) bool {
	if c.milliseconds {
		return at < newest
	}
	return wholeSecond(at) < wholeSecond(newest)
}

func wholeSecond(at domain.UnixMilli) domain.UnixMilli { return at - at%1000 }
