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

type MarkedChats struct {
	// Began is when blabbrr first looked, on the clock of this computer.
	Began domain.UnixMilli `json:"began,omitzero"`
	// First names the chats that live chat had heard from when Floor was only
	// the time of the first live message. What soju has before is old.
	First []string `json:"first,omitempty"`
	// Seen counts the messages of each chat from the very time of Floor that soju
	// had when blabbrr first looked.
	Seen map[string]int `json:"seen,omitempty"`
	// Gone has the time up to which messages of a chat were deleted here.
	Gone map[string]domain.UnixMilli `json:"gone,omitempty"`
	// Hidden has the own messages that live chat hides.
	Hidden map[string][]HiddenMessage `json:"hidden,omitempty"`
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
	Until    domain.UnixMilli
	Unechoed []HiddenMessage
}

func (c *MarkedChats) Delete(chat string, deleted SojuDeletion) {
	if chat = domain.Fold(chat); deleted.Until > c.Gone[chat] {
		if c.Gone == nil {
			c.Gone = make(map[string]domain.UnixMilli)
		}
		c.Gone[chat] = deleted.Until
	}
	if len(deleted.Unechoed) > 0 {
		if c.Hidden == nil {
			c.Hidden = make(map[string][]HiddenMessage)
		}
		c.Hidden[chat] = append(c.Hidden[chat], deleted.Unechoed...)
	}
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

func deleteFromSoju(ctx context.Context, tx *sql.Tx, buffer domain.Buffer, until domain.UnixMilli) (SojuDeletion, error) {
	// Your own message has your time until its answer comes, so it says
	// nothing about the ones that soju stored around it.
	seen := ` AND echoed_ts IS NULL AND flags&` + strconv.Itoa(flagConversational|flagUnconfirmed) + `=` + strconv.Itoa(flagConversational)
	if buffer.Kind == domain.BufferChannel {
		seen = ""
	}
	var newest domain.UnixMilli
	ahead := time.Now().Add(clockAhead).UnixMilli()
	if err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT ts FROM message_log WHERE buffer_id=? AND ts<=?`+seen+` ORDER BY ts DESC LIMIT 1),0)`, buffer.ID, ahead).Scan(&newest); err != nil {
		return SojuDeletion{}, fmt.Errorf("find the newest message of conversation %d: %w", buffer.ID, err)
	}
	deleted := SojuDeletion{Until: max(until, newest)}
	mark, err := sojuMark(ctx, tx, buffer.Network)
	if errors.Is(err, ErrNotFound) {
		return deleted, nil
	}
	if err != nil {
		return SojuDeletion{}, err
	}
	deleted.Until = max(deleted.Until, mark.At)
	unechoed, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.ts>? AND m.flags&?=?`,
		buffer.ID, mark.At-2*clockDrift, flagConversational|flagUnconfirmed, flagConversational|flagUnconfirmed)
	if err != nil {
		return SojuDeletion{}, err
	}
	for _, message := range unechoed {
		deleted.Unechoed = append(deleted.Unechoed, UnechoedMessage(message.Time, message.Text))
	}
	// soju has it at the time of the answer.
	answered, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.buffer_id=? AND m.ts>? AND m.echoed_ts>?`, buffer.ID, deleted.Until-confirmWithin, deleted.Until)
	if err != nil {
		return SojuDeletion{}, err
	}
	for _, message := range answered {
		deleted.Unechoed = append(deleted.Unechoed, UnechoedMessage(message.Echoed.At, message.Text))
	}
	mark.Chats.Delete(buffer.Name, deleted)
	return deleted, saveSojuMark(ctx, tx, buffer.Network, mark)
}

// OldestSaid returns when the oldest message of a conversation was sent, or 0.
func (r *Reader) OldestSaid(ctx context.Context, room domain.BufferID) (domain.UnixMilli, error) {
	var at domain.UnixMilli
	if err := r.db.QueryRowContext(ctx, `SELECT coalesce((SELECT ts FROM message_log WHERE buffer_id=? AND flags&?!=0 ORDER BY ts LIMIT 1),0)`, room, flagConversational).Scan(&at); err != nil {
		return 0, fmt.Errorf("find the oldest message of conversation %d: %w", room, err)
	}
	return at, nil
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

func (r *Reader) SojuCopies(ctx context.Context, search CopySearch) (*Copies, error) {
	copies := &Copies{words: fingerprint{maphash.MakeSeed()}, whole: search.Whole}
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
