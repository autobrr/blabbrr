package bouncer

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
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
// in place. It ends on its own after holdLimit, or Options.SojuHold.
type hold struct {
	entries []heldEntry
	next    int
	// only names the chats to hold. It is nil for all of them.
	only []string
	// listed is set once soju named every chat with news. Then only the
	// waiting ones are held.
	listed  bool
	files   bool
	waiting []string
	done    []string
	earlier map[string]*history.Copies
	timer   *time.Timer
	ended   chan struct{}
}

type heldEntry struct {
	operation
	chat         string
	number       int
	registration uint64
	heldBefore   bool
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

func sameChat(files bool, name, listed string) bool {
	return domain.Fold(name) == domain.Fold(listed) || files && ircconn.SameFile(name, listed)
}

func partOf(files bool, target, channel string) bool {
	at := strings.IndexByte(target, '#')
	return at > 0 && sameChat(files, target[at:], channel)
}

func (h *hold) covers(chat string) bool {
	named := func(listed string) bool { return sameChat(h.files, chat, listed) }
	refetched := func(held string) bool { return sameChat(false, held, chat) }
	if chat == "" || slices.ContainsFunc(h.done, named) || h.only != nil && !slices.ContainsFunc(h.only, refetched) {
		return false
	}
	return !h.listed || slices.ContainsFunc(h.waiting, named)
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
	entry := heldEntry{operation: op, chat: chat, number: c.hold.next, registration: c.registration}
	entry.heldBefore = op.line.Repeated && c.hold.heardEarlier(chat, *op.line)
	c.hold.entries = append(c.hold.entries, entry)
	c.hold.next++
}

// holdsAfterAll holds a line back that was about to be saved together with
// one that could not be saved. A missed one is fetched again with it.
func (b *Bouncer) holdsAfterAll(op operation) bool {
	running := b.currentNetwork(op.network, op.generation)
	if running == nil || running.catchUp == nil {
		return false
	}
	c, chat := running.catchUp, chatOf(op.line)
	switch {
	case c.hold == nil || !c.hold.covers(chat), op.released && !c.broken:
		return false
	case op.missed:
		op.line.Settle(false)
	default:
		c.keep(op, chat)
	}
	return true
}

// rememberLive keeps what live chat got before another sign-in, which soju can
// send again after it.
func (h *hold) rememberLive() {
	chats := make(map[string][]ircconn.Line)
	for _, entry := range h.entries {
		if !entry.line.Repeated && entry.line.Kind.Conversational() {
			folded := domain.Fold(entry.chat)
			chats[folded] = append(chats[folded], *entry.line)
		}
	}
	h.earlier = make(map[string]*history.Copies, len(chats))
	for chat, lines := range chats {
		copies := history.NewCopies(wholeSeconds(lines))
		for _, line := range lines {
			copies.Hold(said(line))
		}
		h.earlier[chat] = copies
	}
}

func (h *hold) heardEarlier(chat string, line ircconn.Line) bool {
	copies := h.earlier[domain.Fold(chat)]
	if copies == nil {
		return false
	}
	_, found := take(copies, line)
	return found
}

func (c *catchUp) startHold() {
	if c.hold != nil {
		c.hold.rememberLive()
		c.hold.only, c.hold.listed, c.hold.files, c.hold.waiting, c.hold.done = nil, false, false, nil, nil
		return
	}
	held := &hold{ended: make(chan struct{})}
	held.timer = time.AfterFunc(cmp.Or(c.bouncer.options.SojuHold, holdLimit), func() {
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
	if chat == "" || !line.Kind.Conversational() || line.Unconfirmed || line.Refused || !c.compares() {
		return
	}
	if c.hold == nil && c.current && !c.closed && c.soon() {
		c.startHold()
		c.hold.only = []string{chat}
	} else if c.hold != nil {
		c.hold.reopen(chat)
	}
}

// reopen holds a chat again that was let go, until the hold ends.
func (h *hold) reopen(chat string) {
	h.done = slices.DeleteFunc(h.done, func(each string) bool { return sameChat(h.files, chat, each) })
	if h.only != nil {
		h.listed, h.only = false, append(h.only, chat)
		return
	}
	h.waiting = append(h.waiting, chat)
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
		c.handOrKeep(entry)
	}
	c.sift()
}

// handOrKeep keeps a line back again when one before it in its chat could not
// be saved, so the two stay in order.
func (c *catchUp) handOrKeep(entry heldEntry) {
	if c.broken && c.hold != nil && c.hold.covers(entry.chat) {
		c.keep(entry.operation, entry.chat)
		return
	}
	c.hand(entry)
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
		c.handOrKeep(entry)
	}
	c.bouncer.intake.flush()
}

// saves tells which of the repeats have a copy that is saved, or one among the
// repeats under another name of the same text log.
func (c *catchUp) saves(repeats []heldEntry) []bool {
	here := make([]bool, len(repeats))
	chats := make(map[string][]int)
	for i, entry := range repeats {
		folded := domain.Fold(entry.chat)
		chats[folded] = append(chats[folded], i)
	}
	taken := make(map[logged]int)
	for _, chat := range slices.SortedFunc(maps.Keys(chats), byFileName) {
		places := chats[chat]
		lines := make([]ircconn.Line, 0, len(places))
		for _, i := range places {
			lines = append(lines, *repeats[i].line)
		}
		running, err := c.bouncer.running(c.network)
		if err != nil {
			continue
		}
		copies, files, err := c.exactCopies(chat, lines)
		name := chat
		if err == nil {
			name, err = c.bouncer.nameOf(c.ctx, running, ircconn.OldPage{Name: chat, Lines: lines})
		}
		if err != nil {
			c.log.Error().Err(err).Str("chat", chat).Msg("could not compare what soju repeated, so some of it can show twice")
			continue
		}
		again := make(map[logged]int)
		for n, i := range places {
			known, found := take(copies, lines[n])
			if found && known.Unconfirmed {
				c.confirm(known.ID, lines[n])
			}
			here[i] = found || c.hidesRepeat(chat, lines[n], nil, files)
			if !files || !domain.IsChannelName(chat) {
				continue
			}
			belongsTo(repeats[i].line, name)
			if !here[i] {
				line := loggedAs(chat, lines[n])
				again[line]++
				here[i] = again[line] <= taken[line]
			}
		}
		for line, count := range again {
			taken[line] = max(taken[line], count)
		}
	}
	return here
}

// logged is a line of a text log. soju repeats it once under each name that it
// ever sent the log under.
type logged struct {
	file, nick, text string
	at               domain.UnixMilli
	kind             domain.MessageKind
}

func loggedAs(chat string, line ircconn.Line) logged {
	draft := said(line)
	return logged{file: ircconn.FileName(chat), nick: domain.Fold(draft.Nick), text: draft.Text, at: draft.Time, kind: draft.Kind}
}

// byFileName puts the names first that soju gives its text logs, because it
// hands out old messages under those.
func byFileName(a, b string) int {
	if own := ircconn.FileName(a) == a; own != (ircconn.FileName(b) == b) {
		if own {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// belongsTo moves what soju repeated to the channel that it is from. soju
// repeats a text log under the name of every channel that it ever sent from it,
// even one that was left.
func belongsTo(line *ircconn.Line, channel string) {
	if line.Repeated && domain.IsChannelName(line.Target) {
		line.Target = channel
	}
}

// release lets the held lines of a chat go up to an entry. What soju keeps no
// copy of, such as a join, stays in its place that way. The entry itself is in
// soju, so it can be fetched again if one before it cannot be saved.
func (c *catchUp) release(entry heldEntry, chat string) {
	c.hold.entries = slices.DeleteFunc(c.hold.entries, func(each heldEntry) bool {
		before := each.number < entry.number && !each.line.Kind.Conversational() && sameChat(c.hold.files, each.chat, chat)
		if before || each.number == entry.number {
			each.missed = each.number == entry.number && each.run == nil
			c.hand(each)
			return true
		}
		return false
	})
}

// saveSent saves your own messages to a chat that still wait for their place,
// so they can be deleted with it.
func (c *catchUp) saveSent(chat string) (sent bool, err error) {
	if c == nil || c.hold == nil {
		return false, nil
	}
	var own, stay []heldEntry
	for _, each := range c.hold.entries {
		if each.run != nil && domain.Fold(each.line.Target) == domain.Fold(chat) {
			own = append(own, each)
		} else {
			stay = append(stay, each)
		}
	}
	c.hold.entries = stay
	for _, each := range own {
		each.line.Settled = func(kept bool) {
			if !kept {
				err = errUnsaved
			}
		}
		c.hand(each)
	}
	return len(own) > 0, err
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

func wholeSeconds(lines []ircconn.Line) bool {
	return !slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.Time.UnixMilli()%1000 != 0 })
}

// fromFiles reports whether soju can have read all of these from its text logs.
// They have no host names, but soju before 0.6.0 adds yours.
func fromFiles(lines []ircconn.Line) bool {
	return wholeSeconds(lines) && !slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.User != "" && !line.Self || line.MsgID != "" })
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
