package bouncer

import (
	"context"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	holdLimit = 2 * time.Second
	holdLines = 5000
	holdStop  = time.Second
	siftWait  = 250 * time.Millisecond
)

// intake is how work on the bouncer queue takes in lines of its own.
type intake struct {
	receive func(operation)
	flush   func()
}

// hold keeps what arrives after a sign-in until what was missed before it is
// in place. It ends on its own after holdLimit.
type hold struct {
	entries []heldEntry
	next    int
	// only names the chats to hold. It is nil for all of them.
	only []string
	// listed is set once soju named every chat with news. Then only the
	// waiting ones are held.
	listed  bool
	waiting []string
	done    []string
	timer   *time.Timer
	ended   chan struct{}
}

type heldEntry struct {
	operation
	chat         string
	number       int
	registration uint64
}

func (e heldEntry) live(registration uint64) bool {
	return !e.line.Repeated && e.registration == registration
}

// chatOf names the chat of soju that a line belongs to.
func chatOf(line *ircconn.Line) string {
	switch {
	case line.Target != "":
		return line.Target
	case line.Aside != "":
		return line.Aside
	case line.Kind == domain.KindNotice:
		return line.Nick
	}
	return ""
}

func isChat(chat string) func(string) bool {
	return func(listed string) bool { return ircconn.SameChat(chat, listed) }
}

func (h *hold) covers(chat string) bool {
	if chat == "" || slices.ContainsFunc(h.done, isChat(chat)) || h.only != nil && !slices.ContainsFunc(h.only, isChat(chat)) {
		return false
	}
	return !h.listed || slices.ContainsFunc(h.waiting, isChat(chat))
}

func (b *Bouncer) holdsBack(op operation) bool {
	if op.line == nil || op.released {
		return false
	}
	b.mu.RLock()
	running := b.networks[op.network]
	b.mu.RUnlock()
	if running == nil || running.catchUp == nil || op.run == nil && running.generation != op.generation {
		return false
	}
	c, chat := running.catchUp, chatOf(op.line)
	holds := c.hold != nil && c.hold.covers(chat)
	if !holds && (!op.line.Repeated || !c.compares()) {
		if op.line.Kind.Conversational() {
			c.sift()
		}
		return false
	}
	if op.run == nil && running.forgets(op.line) {
		op.line.Settle(true)
		return true
	}
	if !holds {
		c.repeat(heldEntry{operation: op, chat: chat, registration: c.registration})
		return true
	}
	if c.keep(op, chat); len(c.hold.entries) > holdLines {
		c.giveUp()
	}
	return true
}

func (c *catchUp) keep(op operation, chat string) {
	c.hold.entries = append(c.hold.entries, heldEntry{operation: op, chat: chat, number: c.hold.next, registration: c.registration})
	c.hold.next++
}

// holdsAfterAll holds a line back that was about to be saved together with
// one that could not be saved.
func (b *Bouncer) holdsAfterAll(op operation) bool {
	running := b.currentNetwork(op.network, op.generation)
	if op.released || running == nil || running.catchUp == nil {
		return false
	}
	c, chat := running.catchUp, chatOf(op.line)
	if c.hold == nil || !c.hold.covers(chat) {
		return false
	}
	c.keep(op, chat)
	return true
}

func (c *catchUp) startHold() {
	if c.hold != nil {
		c.hold.only, c.hold.listed, c.hold.waiting, c.hold.done = nil, false, nil, nil
		return
	}
	held := &hold{ended: make(chan struct{})}
	held.timer = time.AfterFunc(holdLimit, func() {
		_ = c.bouncer.queue(c.ctx, operation{finish: true, run: func(context.Context) {
			if c.hold == held {
				c.log.Debug().Int("lines", len(held.entries)).Msg("live chat goes on before the missed messages")
				c.giveUp()
			}
		}})
	})
	c.hold = held
}

// holdAfter holds a chat until its message that could not be saved is fetched.
// Only the first failure starts a hold, so a message that is refused every
// time does not keep live chat waiting.
func (c *catchUp) holdAfter(line *ircconn.Line) {
	chat := chatOf(line)
	if chat == "" || !line.Kind.Conversational() || line.Unconfirmed || !c.compares() {
		return
	}
	if c.hold == nil && c.current && !c.closed && c.soon() {
		c.startHold()
		c.hold.only = []string{chat}
	} else if c.hold != nil && c.hold.only != nil {
		c.hold.listed, c.hold.only = false, append(c.hold.only, chat)
	}
}

// giveUp lets everything go that is held.
func (c *catchUp) giveUp() {
	if c == nil {
		return
	}
	if held := c.hold; held != nil {
		held.timer.Stop()
		c.hold = nil
		c.let(held.entries)
		close(held.ended)
		return
	}
	c.sift()
}

// let hands on lines in their order. What soju sent again is compared first.
func (c *catchUp) let(entries []heldEntry) {
	for _, entry := range entries {
		if entry.line.Repeated {
			c.repeats = append(c.repeats, entry)
			continue
		}
		if entry.line.Kind.Conversational() {
			c.sift()
		}
		c.hand(entry)
	}
	c.sift()
}

func (c *catchUp) hand(entry heldEntry) {
	c.mixed, entry.released = true, true
	c.bouncer.intake.receive(entry.operation)
}

// repeat keeps what soju sends again until its first live message, or for
// siftWait, so all of it is compared at once.
func (c *catchUp) repeat(entry heldEntry) {
	c.repeats = append(c.repeats, entry)
	switch len(c.repeats) {
	case 1:
		c.sifting = time.AfterFunc(siftWait, func() {
			_ = c.bouncer.queue(c.ctx, operation{finish: true, run: func(context.Context) { c.sift() }})
		})
	case holdLines:
		c.sift()
	}
}

// sift saves what soju sent again and is not here yet.
func (c *catchUp) sift() {
	if c.sifting != nil {
		c.sifting.Stop()
		c.sifting = nil
	}
	if len(c.repeats) == 0 {
		return
	}
	repeats := c.repeats
	c.repeats = nil
	c.bouncer.intake.flush()
	known := c.saves(repeats)
	for i, entry := range repeats {
		if known[i] {
			entry.line.Settle(true)
			continue
		}
		c.hand(entry)
	}
	c.bouncer.intake.flush()
}

// saves tells which of the repeats have a copy that is saved.
func (c *catchUp) saves(repeats []heldEntry) []bool {
	known := make([]bool, len(repeats))
	chats := make(map[string][]int)
	for i, entry := range repeats {
		folded := domain.Fold(entry.chat)
		chats[folded] = append(chats[folded], i)
	}
	for chat, places := range chats {
		lines := make([]ircconn.Line, 0, len(places))
		for _, i := range places {
			lines = append(lines, *repeats[i].line)
		}
		copies, err := c.copies(chat, lines, allWhole(lines))
		if err == nil && allWhole(lines) && copies.Milliseconds() {
			copies, err = c.copies(chat, lines, false)
		}
		if err != nil {
			c.log.Error().Err(err).Str("chat", chat).Msg("could not compare what soju repeated, so some of it can show twice")
			continue
		}
		for n, i := range places {
			_, found := take(copies, lines[n])
			known[i] = found || c.hidesRepeat(chat, lines[n], nil)
		}
	}
	return known
}

// release lets the held lines of a chat go up to an entry. What soju keeps no
// copy of, such as a join, stays in its place that way.
func (c *catchUp) release(entry heldEntry, chat string) {
	c.hold.entries = slices.DeleteFunc(c.hold.entries, func(each heldEntry) bool {
		before := each.number < entry.number && !each.line.Kind.Conversational() && ircconn.SameChat(each.chat, chat)
		if before || each.number == entry.number {
			c.hand(each)
			return true
		}
		return false
	})
}

// drop forgets a held line that stays in soju.
func (c *catchUp) drop(entry heldEntry) {
	c.hold.entries = slices.DeleteFunc(c.hold.entries, func(each heldEntry) bool { return each.number == entry.number })
	entry.line.Settle(true)
}

// finishChats lets go what is left of chats that are caught up.
func (c *catchUp) finishChats(finished func(chat string) bool) {
	var left, stay []heldEntry
	for _, each := range c.hold.entries {
		if finished(each.chat) {
			left = append(left, each)
		} else {
			stay = append(stay, each)
		}
	}
	c.hold.entries = stay
	c.let(left)
}

func said(line ircconn.Line) history.Draft {
	draft := history.Draft{Time: domain.UnixMilli(line.Time.UnixMilli()), Kind: line.Kind, Nick: line.Nick, Text: line.Text, MsgID: line.MsgID, Unconfirmed: line.Unconfirmed}
	if draft.Origin = (domain.Origin{User: line.User, Aside: line.Aside}); line.Target == "" {
		draft.Text, draft.Origin.Aside = line.Said(), ""
	}
	return draft
}

func allWhole(lines []ircconn.Line) bool {
	return !slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.Time.UnixMilli()%1000 != 0 })
}

// held is closed once nothing is held any more. It is nil without a hold.
func (c *catchUp) held() <-chan struct{} {
	if c == nil || c.hold == nil {
		return nil
	}
	return c.hold.ended
}

func awaitHeld(ctx context.Context, held <-chan struct{}) {
	if held == nil {
		return
	}
	timer := time.NewTimer(holdStop)
	defer timer.Stop()
	select {
	case <-held:
	case <-timer.C:
	case <-ctx.Done():
	}
}
