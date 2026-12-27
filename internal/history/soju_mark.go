package history

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/maphash"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// SojuMark says how far a network is certainly caught up with soju. Every
// message that soju stored up to At is saved, except for those before Floor,
// from before blabbrr knew the network.
type SojuMark struct {
	Source string
	At     domain.UnixMilli
	Floor  domain.UnixMilli
	// Saved is when the mark was written, on the clock of this computer.
	Saved domain.UnixMilli
	Chats MarkedChats
}

// MessageSpan has the messages after one up to another. Without Through, it is
// still open.
type MessageSpan struct {
	After   domain.MessageID `json:"after,omitzero"`
	Through domain.MessageID `json:"through,omitzero"`
}

type TimeSpan struct {
	From  domain.UnixMilli `json:"from"`
	Until domain.UnixMilli `json:"until"`
}

type MarkedChats struct {
	// Began is when blabbrr first looked, on the clock of this computer.
	Began domain.UnixMilli `json:"began,omitzero"`
	// First names the chats that live chat had heard from when Floor was only
	// the time of the first live message. What soju has before is old.
	First []string `json:"first,omitempty"`
	// Elsewhere has the messages from while the network was on another soju.
	// Their times say nothing about this one.
	Elsewhere []MessageSpan `json:"elsewhere,omitempty"`
	// Seen counts the messages of each chat from the very time of Floor that soju
	// had when blabbrr first looked.
	Seen map[string]int `json:"seen,omitempty"`
	// Gone has the time up to which messages of a chat were deleted here.
	Gone map[string]domain.UnixMilli `json:"gone,omitempty"`
	// Deleted has when a person deleted a chat. It stays for the old messages,
	// which soju keeps.
	Deleted map[string]domain.UnixMilli `json:"deleted,omitempty"`
	// Hidden has the own messages that live chat hides.
	Hidden map[string][]HiddenMessage `json:"hidden,omitempty"`
	// Heard has the times after At in which live chat got everything that soju
	// stored. Outside of them, messages can be missing.
	Heard []TimeSpan `json:"heard,omitempty"`
	// Expired has the time up to which messages of a chat expired here, where
	// that is after At.
	Expired map[string]domain.UnixMilli `json:"expired,omitempty"`
	// Doubt is set by an upgrade when messages were removed here before
	// blabbrr noted from which chat. A message up to then can be one of them,
	// unless its chat still has an older one.
	Doubt domain.UnixMilli `json:"doubt,omitzero"`
	// Short has the chats that soju could not hand out completely, with the time
	// from which it was asked. The empty name stands for chats it did not list.
	Short map[string]domain.UnixMilli `json:"short,omitempty"`
}

// From is the time from which something can still be missing.
func (m SojuMark) From() domain.UnixMilli {
	from := m.At
	for _, since := range m.Chats.Short {
		from = min(from, since)
	}
	return from
}

// HiddenMessage tells a hidden message apart without keeping its text, which
// can hold a key.
type HiddenMessage struct {
	At       domain.UnixMilli `json:"at"`
	Length   int              `json:"length"`
	Unechoed bool             `json:"unechoed,omitzero"`
	// Check tells unechoed messages of one length apart. It does not hide the
	// text from someone who can guess it.
	Check uint16 `json:"check,omitzero"`
}

func UnechoedMessage(at domain.UnixMilli, text string) HiddenMessage {
	sum := sha256.Sum256([]byte(text))
	return HiddenMessage{At: at, Length: len(text), Unechoed: true, Check: binary.BigEndian.Uint16(sum[:])}
}

type SojuDeletion struct {
	// Source is the soju whose mark was looked at for an expiry.
	Source string
	// At is when a person deleted the chat, on the clock of this computer.
	At       domain.UnixMilli
	Until    domain.UnixMilli
	Unechoed map[string][]HiddenMessage
}

func (c *MarkedChats) Delete(chat string, deleted SojuDeletion) {
	if chat = domain.Fold(chat); deleted.Until > c.Gone[chat] {
		if c.Gone == nil {
			c.Gone = make(map[string]domain.UnixMilli)
		}
		c.Gone[chat] = deleted.Until
	}
	if deleted.At > 0 {
		if c.Deleted == nil {
			c.Deleted = make(map[string]domain.UnixMilli)
		}
		c.Deleted[chat] = max(c.Deleted[chat], deleted.At, deleted.Until)
	}
	for target, messages := range deleted.Unechoed {
		if c.Hidden == nil {
			c.Hidden = make(map[string][]HiddenMessage)
		}
		c.Hidden[target] = append(c.Hidden[target], messages...)
	}
}

// Expire notes what expired from a chat, up to its newest message that did. It
// reports whether that is new. A message that was never here does not count as
// expired, even if it is older.
func (m *SojuMark) Expire(chat string, newest domain.UnixMilli) (changed bool) {
	now := time.Now()
	if newest > domain.UnixMilli(now.Add(clockAhead).UnixMilli()) {
		newest = domain.UnixMilli(now.UnixMilli())
	}
	chat = domain.Fold(chat)
	if until := min(newest, m.At); until >= m.From()-2*clockDrift && until > m.Chats.Gone[chat] {
		m.Chats.Delete(chat, SojuDeletion{Until: until})
		changed = true
	}
	if newest <= max(m.At, m.Chats.Expired[chat]) || len(m.Chats.Heard) == 0 {
		return changed
	}
	if m.Chats.Expired == nil {
		m.Chats.Expired = make(map[string]domain.UnixMilli)
	}
	m.Chats.Expired[chat] = newest
	return true
}

func (c *MarkedChats) heard(at domain.UnixMilli) bool {
	return slices.ContainsFunc(c.Heard, func(span TimeSpan) bool { return span.From <= at && at <= span.Until })
}

// Removed reports whether a message that is not here was deleted or expired.
func (c *MarkedChats) Removed(at domain.UnixMilli, isIn func(chat string) bool) bool {
	removed := func(until map[string]domain.UnixMilli) bool {
		for chat, last := range until {
			if at <= last && isIn(chat) {
				return true
			}
		}
		return false
	}
	return removed(c.Gone) || c.heard(at) && removed(c.Expired)
}

// CaughtUp moves the mark to where nothing is missing any more.
func (m *SojuMark) CaughtUp(at domain.UnixMilli) {
	m.At = max(m.At, at)
	for chat, until := range m.Chats.Expired {
		m.Chats.Delete(chat, SojuDeletion{Until: min(until, m.At)})
	}
	m.Chats.Expired, m.Chats.Heard = nil, nil
}

// EnterSoju returns how far a network is caught up with the soju it connects
// to, and whether that is known. While it is on another soju, the mark of the
// first one stays, with the messages that came in the meantime.
func (s *Store) EnterSoju(ctx context.Context, network domain.NetworkID, source string) (mark SojuMark, marked bool, err error) {
	mark, err = sojuMark(ctx, s.writer, network)
	if errors.Is(err, ErrNotFound) {
		return SojuMark{Source: source}, false, nil
	}
	if err != nil {
		return SojuMark{}, false, err
	}
	head, err := appendHead(ctx, s.writer)
	if err != nil {
		return SojuMark{}, false, err
	}
	// An upgrade does not know the soju of its mark. The first one keeps it.
	unnamed := mark.Source == ""
	if marked = unnamed || mark.Source == source; marked {
		mark.Source = source
	}
	last := len(mark.Chats.Elsewhere) - 1
	away := last >= 0 && mark.Chats.Elsewhere[last].Through == 0
	switch {
	case !marked && !away:
		mark.Chats.Elsewhere = append(mark.Chats.Elsewhere, MessageSpan{After: head})
	case marked && away && mark.Chats.Elsewhere[last].After == head:
		mark.Chats.Elsewhere = mark.Chats.Elsewhere[:last]
	case marked && away:
		mark.Chats.Elsewhere[last].Through = head
	}
	if unnamed || marked == away {
		if err := saveSojuMark(ctx, s.writer, network, mark); err != nil {
			return SojuMark{}, false, err
		}
	}
	if marked {
		return mark, true, nil
	}
	mark = SojuMark{Source: source}
	if head > 0 {
		mark.Chats.Elsewhere = []MessageSpan{{Through: head}}
	}
	return mark, false, nil
}

func (r *Reader) SojuMark(ctx context.Context, network domain.NetworkID) (SojuMark, error) {
	return sojuMark(ctx, r.db, network)
}

func sojuMark(ctx context.Context, db queryer, network domain.NetworkID) (SojuMark, error) {
	var mark SojuMark
	var chats string
	err := db.QueryRowContext(ctx, `SELECT source,at,floor,saved_at,chats FROM soju_marks WHERE network_id=?`, network).
		Scan(&mark.Source, &mark.At, &mark.Floor, &mark.Saved, &chats)
	if errors.Is(err, sql.ErrNoRows) {
		return SojuMark{}, ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal([]byte(chats), &mark.Chats)
	}
	if err != nil {
		return SojuMark{}, fmt.Errorf("read how far network %d is caught up: %w", network, err)
	}
	return mark, nil
}

// KeptSince reports whether a conversation certainly still has every message
// it got from a time on. Only the history limit removes any from the server
// conversation.
func (r *Reader) KeptSince(ctx context.Context, room domain.BufferID, at domain.UnixMilli) (bool, error) {
	var kept bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM buffers b WHERE b.id=?1 AND (b.kind=?3 AND b.expired_through=0
 OR EXISTS (SELECT 1 FROM message_log WHERE buffer_id=?1 AND ts<?2 AND id>b.expired_through ORDER BY ts DESC LIMIT 1)))`, room, at, string(domain.BufferServer)).Scan(&kept)
	if err != nil {
		return false, fmt.Errorf("look for older messages in conversation %d: %w", room, err)
	}
	return kept, nil
}

func (s *Store) SaveSojuMark(ctx context.Context, network domain.NetworkID, mark SojuMark) error {
	return saveSojuMark(ctx, s.writer, network, mark)
}

func saveSojuMark(ctx context.Context, db executor, network domain.NetworkID, mark SojuMark) error {
	chats, err := json.Marshal(mark.Chats)
	if err != nil {
		return fmt.Errorf("encode how far network %d is caught up: %w", network, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO soju_marks(network_id,source,at,floor,saved_at,chats) SELECT ?1,?2,?3,?4,?5,?6 WHERE EXISTS (SELECT 1 FROM networks WHERE id=?1)
 ON CONFLICT(network_id) DO UPDATE SET source=excluded.source,at=excluded.at,floor=excluded.floor,saved_at=excluded.saved_at,chats=excluded.chats`,
		network, mark.Source, mark.At, mark.Floor, mark.Saved, string(chats)); err != nil {
		return fmt.Errorf("save how far network %d is caught up: %w", network, err)
	}
	return nil
}

func (s *Store) ForgetSojuMark(ctx context.Context, network domain.NetworkID) error {
	if _, err := s.writer.ExecContext(ctx, `DELETE FROM soju_marks WHERE network_id=?`, network); err != nil {
		return fmt.Errorf("forget how far network %d is caught up: %w", network, err)
	}
	return nil
}

const notElsewhere = ` AND NOT EXISTS (SELECT 1 FROM json_each(?) WHERE m.id>coalesce(value->>'after',0) AND (value->>'through' IS NULL OR m.id<=value->>'through'))`

// deleteFromSoju records what leaves with a conversation, for the soju that the
// network looks at now and for the one whose mark is saved. Each of them only
// leaves out what came from it. until is the newest message from the first.
func deleteFromSoju(ctx context.Context, tx *sql.Tx, buffer domain.Buffer, now SojuMark, until domain.UnixMilli) (SojuDeletion, error) {
	deleted, err := now.deletionOf(ctx, tx, buffer, until)
	if err != nil {
		return SojuDeletion{}, err
	}
	saved, err := sojuMark(ctx, tx, buffer.Network)
	if errors.Is(err, ErrNotFound) {
		return deleted, nil
	}
	if err != nil {
		return SojuDeletion{}, err
	}
	left := deleted
	if saved.Source != now.Source {
		if left, err = saved.deletionOf(ctx, tx, buffer, 0); err != nil {
			return SojuDeletion{}, err
		}
	}
	saved.Chats.Delete(buffer.Name, left)
	// Nothing of it is missing any more.
	delete(saved.Chats.Short, domain.Fold(buffer.Name))
	return deleted, saveSojuMark(ctx, tx, buffer.Network, saved)
}

func (m SojuMark) deletionOf(ctx context.Context, tx *sql.Tx, buffer domain.Buffer, until domain.UnixMilli) (SojuDeletion, error) {
	elsewhere, err := json.Marshal(m.Chats.Elsewhere)
	if err != nil {
		return SojuDeletion{}, fmt.Errorf("encode when network %d was elsewhere: %w", buffer.Network, err)
	}
	// soju has neither what the server refused nor what came over a direct
	// connection, so their times say nothing about its messages.
	seen := ` AND flags&` + strconv.Itoa(flagRefused|flagDirect) + `=0`
	// Neither does your own message, which has your time until its answer comes.
	private := ` AND echoed_ts IS NULL AND flags&` + strconv.Itoa(flagConversational|flagUnconfirmed) + `=` + strconv.Itoa(flagConversational)
	if buffer.Kind != domain.BufferChannel {
		seen += private
	}
	var newest domain.UnixMilli
	at := time.Now()
	ahead := at.Add(clockAhead).UnixMilli()
	if err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT m.ts FROM message_log m WHERE m.buffer_id=? AND m.ts<=?`+seen+notElsewhere+` ORDER BY ts DESC LIMIT 1),0)`, buffer.ID, ahead, string(elsewhere)).Scan(&newest); err != nil {
		return SojuDeletion{}, fmt.Errorf("find the newest message of conversation %d: %w", buffer.ID, err)
	}
	deleted := SojuDeletion{At: domain.UnixMilli(at.UnixMilli()), Until: max(until, newest, m.At)}
	unechoed, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.ts>? AND m.flags&?=?`+notElsewhere,
		buffer.ID, m.From()-2*clockDrift, flagConversational|flagUnconfirmed, flagConversational|flagUnconfirmed, string(elsewhere))
	if err != nil {
		return SojuDeletion{}, err
	}
	folded := domain.Fold(buffer.Name)
	deleted.Unechoed = make(map[string][]HiddenMessage)
	sentTo := func(message domain.Message, at domain.UnixMilli) {
		deleted.Unechoed[folded] = append(deleted.Unechoed[folded], UnechoedMessage(at, message.Text))
		if part, said, labeled := cutLabel(message.Text, folded); labeled {
			target := domain.Fold(part)
			deleted.Unechoed[target] = append(deleted.Unechoed[target], UnechoedMessage(at, said))
		}
	}
	for _, message := range unechoed {
		sentTo(message, message.Time)
	}
	// soju has it at the time of the answer.
	answered, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.ts>? AND m.echoed_ts>?`+notElsewhere, buffer.ID, deleted.Until-confirmWithin, deleted.Until, string(elsewhere))
	if err != nil {
		return SojuDeletion{}, err
	}
	for _, message := range answered {
		sentTo(message, message.Echoed.At)
	}
	return deleted, nil
}

// expireFromSoju records what expires from a conversation for the soju whose mark
// is saved, and returns that soju with the newest message that came from it.
func expireFromSoju(ctx context.Context, tx *sql.Tx, room domain.BufferID, where string, args []any) (SojuDeletion, error) {
	var network domain.NetworkID
	var name string
	err := tx.QueryRowContext(ctx, `SELECT b.network_id,b.name FROM buffers b JOIN soju_marks s ON s.network_id=b.network_id WHERE b.id=?`, room).Scan(&network, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return SojuDeletion{}, nil
	}
	if err != nil {
		return SojuDeletion{}, fmt.Errorf("find the soju mark of conversation %d: %w", room, err)
	}
	mark, err := sojuMark(ctx, tx, network)
	if err != nil {
		return SojuDeletion{}, err
	}
	elsewhere, err := json.Marshal(mark.Chats.Elsewhere)
	if err != nil {
		return SojuDeletion{}, fmt.Errorf("encode when network %d was elsewhere: %w", network, err)
	}
	var newest domain.UnixMilli
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(+ts),0) FROM message_log m`+where+` AND flags&`+strconv.Itoa(flagConversational)+`!=0`+notElsewhere, append(args, string(elsewhere))...).Scan(&newest); err != nil {
		return SojuDeletion{}, fmt.Errorf("find the newest expired message of conversation %d: %w", room, err)
	}
	expired := SojuDeletion{Source: mark.Source, Until: newest}
	if !mark.Expire(name, newest) {
		return expired, nil
	}
	return expired, saveSojuMark(ctx, tx, network, mark)
}

type SavedChat struct {
	ID     domain.BufferID
	Name   string
	Closed bool
}

func (r *Reader) SavedChats(ctx context.Context, network domain.NetworkID) ([]SavedChat, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,closed FROM buffers WHERE network_id=? AND NOT deleting ORDER BY id`, network)
	if err != nil {
		return nil, fmt.Errorf("list the conversations of network %d: %w", network, err)
	}
	chats, err := collect(rows, func(row *sql.Rows) (chat SavedChat, err error) {
		return chat, row.Scan(&chat.ID, &chat.Name, &chat.Closed)
	})
	if err != nil {
		return nil, fmt.Errorf("list the conversations of network %d: %w", network, err)
	}
	return chats, nil
}

// Copies tells which messages from soju are already here. Each message here
// stands for one from soju.
type Copies struct {
	words fingerprint
	lines []liveLine
	chat  *liveChat
	saved int
	whole bool
}

type CopySearch struct {
	Rooms []domain.BufferID
	// Server and Person add the private notices that live chat keeps in the
	// server conversation.
	Server domain.BufferID
	Person string
	From   domain.UnixMilli
	To     domain.UnixMilli
	// Whole is set when soju has only whole seconds.
	Whole bool
}

// Copy is a message that is already here. Held counts the ones that were
// added with Hold, and is -1 for one that is saved as ID.
type Copy struct {
	ID   domain.MessageID
	Held int
	// Unconfirmed is set when the message was saved without an answer.
	Unconfirmed bool
}

func NewCopies(whole bool) *Copies {
	return &Copies{words: fingerprint{maphash.MakeSeed()}, whole: whole}
}

func (r *Reader) SojuCopies(ctx context.Context, search CopySearch) (*Copies, error) {
	copies := NewCopies(search.Whole)
	from, to := wholeSecond(search.From)-clockDrift, search.To+clockDrift
	for _, room := range search.Rooms {
		channel, err := foldedName(ctx, r.db, room)
		if err != nil {
			return nil, err
		}
		saved, err := queryMessages(ctx, r.db, messageSelect+messageFrom+` WHERE `+heardBetween+` AND m.flags&?=?`, room, from, to, flagConversational|flagRefused|flagDirect, flagConversational)
		if err != nil {
			return nil, err
		}
		for _, m := range saved {
			copies.lines = append(copies.lines, asLive(copies.words, m, channel))
		}
	}
	if search.Person != "" {
		notices, err := queryMessages(ctx, r.db, messageSelect+messageFrom+` WHERE `+heardBetween+` AND `+messageKind+`=? AND m.flags&?=0`, search.Server, from, to, string(domain.KindNotice), flagRefused|flagDirect)
		if err != nil {
			return nil, err
		}
		for _, m := range notices {
			if domain.Fold(noticeWith(&m)) == domain.Fold(search.Person) {
				copies.lines = append(copies.lines, asLive(copies.words, m, ""))
			}
		}
	}
	slices.SortFunc(copies.lines, func(a, b liveLine) int { return cmp.Compare(a.id, b.id) })
	copies.saved = len(copies.lines)
	return copies, nil
}

// Milliseconds reports whether a message here shows that soju keeps more than
// whole seconds.
func (c *Copies) Milliseconds() bool {
	return slices.ContainsFunc(c.lines[:c.saved], func(line liveLine) bool { return !line.unconfirmed && line.at%1000 != 0 })
}

// Hold adds a message that is here and not saved yet.
func (c *Copies) Hold(draft Draft) {
	c.lines = append(c.lines, liveLine{sighting: c.sighting(draft), id: math.MaxInt64, unconfirmed: draft.Unconfirmed})
}

func (c *Copies) sighting(draft Draft) sighting {
	words := wording{kind: draft.Kind, nick: domain.Fold(draft.Nick), text: draft.Text}
	seen := sighting{at: draft.Time, said: c.words.of(words), msgid: c.words.ofID(draft.MsgID), unaddressed: draft.Unaddressed()}
	if at := strings.IndexByte(draft.Origin.Aside, '#'); at > 0 {
		seen.unlabeled = c.words.withoutLabel(words, domain.Fold(draft.Origin.Aside[at:]))
	}
	return seen
}

// Older counts the messages from a time that soju has before the ones that are
// saved from then on. Without one of those, all of them are older. When soju
// had the first seen of them before live chat went on, every later one up to
// there has to be saved.
func (c *Copies) Older(drafts []Draft, at domain.UnixMilli, seen int) int {
	var here, there []sighting
	for _, line := range c.lines[:c.saved] {
		if line.at == at || c.whole && wholeSecond(line.at) == at {
			here = append(here, line.sighting)
		}
	}
	for _, draft := range drafts {
		if draft.Time != at {
			break
		}
		there = append(there, c.sighting(draft))
	}
	older, longest, starts := len(there), 0, there
	if seen = min(seen, len(there)); seen > 0 {
		older, starts = seen, there[:min(seen+1, len(there))]
	}
	for start := range starts {
		same := 0
		for same < min(len(here), len(there)-start) && here[same].sameWords(there[start+same]) {
			same++
		}
		if same > longest && same >= seen-start {
			older, longest = start, same
		}
	}
	return older
}

// Take finds the copy of a message from soju and uses it up.
func (c *Copies) Take(draft Draft) (Copy, bool) {
	if c.chat == nil {
		c.chat = newLiveChat(c.lines, !c.whole)
		c.chat.milliseconds = !c.whole
	}
	at, found := c.chat.takeAnywhere(fetchedLine{sighting: c.sighting(draft), liveHead: math.MaxInt64}, c.whole)
	if !found {
		return Copy{}, false
	}
	if at < c.saved {
		return Copy{ID: c.lines[at].id, Held: -1, Unconfirmed: c.lines[at].unconfirmed}, true
	}
	return Copy{Held: at - c.saved}, true
}
