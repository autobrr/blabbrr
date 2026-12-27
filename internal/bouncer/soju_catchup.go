package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	catchUpSoon    = 500 * time.Millisecond
	catchUpFirst   = 250 * time.Millisecond
	catchUpLast    = 30 * time.Second
	catchUpAtOnce  = 32
	catchUpOverlap = domain.UnixMilli(60_000)
	catchUpClocks  = domain.UnixMilli(60 * 60_000)
	markEvery      = 5 * time.Second
	// sojuLeaves is how long soju can need to leave a channel. It sends ten
	// messages at once and then one every two seconds.
	sojuLeaves = 2 * time.Minute
	// catchUpSpares is how long the history limit leaves new messages alone
	// while a network is behind.
	catchUpSpares = time.Hour
)

var errUnsaved = errors.New("bouncer: a message could not be saved")

// catchUp brings in what soju stored while blabbrr was away. Everything
// except for the worker's own steps runs on the bouncer queue.
type catchUp struct {
	bouncer  *Bouncer
	network  domain.NetworkID
	log      zerolog.Logger
	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	earliest atomic.Int64
	// read counts the messages that were fetched.
	read atomic.Int64
	// problem is why the last attempt failed. It goes once the next one runs
	// for longer than catchUpSoon.
	problem atomic.Pointer[error]

	mark    history.SojuMark
	marked  bool
	written time.Time
	// newest is the time of the newest message that is saved.
	newest domain.UnixMilli
	// unbased is the sign-in whose first live message made the mark, before
	// blabbrr had looked where the older messages end.
	unbased      uint64
	registration uint64
	// head is the newest message from before the live ones of this sign-in.
	// While mixed is set, others can have come after it.
	head    domain.MessageID
	mixed   bool
	history bool
	// current is set while everything that soju stored is saved or on its way.
	// Otherwise late has when that ended.
	current bool
	late    time.Time
	broken  bool
	// full is set when the next look goes back to everything that soju could not
	// hand out before.
	full   bool
	closed bool
	done   chan struct{}
	hold   *hold
	// repeats came from soju without a hold and still have to be compared.
	repeats []heldEntry
	sifting *time.Timer
	abandon context.CancelFunc
}

type catchUpPlan struct {
	registration uint64
	session      *ircconn.Session
	login        ircconn.HistoryLogin
	marked       bool
	since        domain.UnixMilli
	start        string
	listed       domain.UnixMilli
	seen         map[string]int
}

type missedChat struct {
	name    string
	since   domain.UnixMilli
	through string
	last    []ircconn.Line
	// seen counts the next messages that soju already had when blabbrr first
	// looked.
	seen    int
	skipped bool
}

type missedPage struct {
	ircconn.OldPage
	whole   bool
	head    domain.MessageID
	number  int
	blocked map[string]bool
	// quiet is set for a channel that nobody follows here. It learns whether each message was saved.
	quiet func(kept bool)
	// ensure makes the room of such a channel before its first message.
	ensure func() error
}

func (b *Bouncer) catchUpWith(ctx context.Context, running *network, config domain.NetworkConfig) *catchUp {
	running.catchUp.stop()
	running.catchUp = nil
	if _, _, soju := sojuBinding(config); !soju {
		b.leaveSoju(ctx, running.id)
		return nil
	}
	mark, marked, err := b.store.EnterSoju(ctx, running.id, sourceOf(config))
	if err != nil {
		b.log.Error().Err(err).Int64("network", int64(running.id)).Msg("could not read how far the network is caught up with soju, so missed messages stay there for now")
		return nil
	}
	c := &catchUp{bouncer: b, network: running.id, mark: mark, marked: marked, newest: mark.At, late: time.Now(), wake: make(chan struct{}, 1), done: make(chan struct{}), log: b.log.With().Int64("network", int64(running.id)).Logger()}
	c.ctx, c.cancel = context.WithCancel(context.WithoutCancel(ctx))
	running.catchUp = c
	b.catchUps.Go(c.run)
	return c
}

func (b *Bouncer) leaveSoju(ctx context.Context, network domain.NetworkID) {
	if err := b.store.ForgetSojuMark(ctx, network); err != nil {
		b.log.Error().Err(err).Int64("network", int64(network)).Msg("could not forget how far the network was caught up with soju")
	}
}

func (b *Bouncer) eachCatchUp(do func(*catchUp)) {
	b.mu.RLock()
	running := slices.Collect(maps.Values(b.networks))
	b.mu.RUnlock()
	for _, network := range running {
		do(network.catchUp)
	}
}

// awaitCatchUp waits until what was missed before a sign-in is saved, so old
// messages are compared with all of it.
func (b *Bouncer) awaitCatchUp(ctx context.Context, network domain.NetworkID, registration uint64) error {
	var c *catchUp
	done, err := perform(ctx, b, func(context.Context) (<-chan struct{}, error) {
		running, err := b.running(network)
		if err != nil {
			return nil, err
		}
		c = running.catchUp
		if c == nil || c.registration == registration && !c.history {
			return nil, nil
		}
		if c.registration != registration {
			return nil, ircconn.ErrOffline
		}
		return c.done, nil
	})
	if err != nil || done == nil {
		return err
	}
	timer := time.NewTimer(b.sojuPatience())
	defer timer.Stop()
	select {
	case <-done:
		if c.ctx.Err() != nil {
			return ircconn.ErrOffline
		}
		return nil
	case <-timer.C:
		if problem := c.problem.Load(); problem != nil {
			return errors.Join(errCatchingUp, *problem)
		}
		return errCatchingUp
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (b *Bouncer) looksAgain(ctx context.Context, network domain.NetworkID, registration uint64, page ircconn.OldPage) (bool, error) {
	return perform(ctx, b, func(ctx context.Context) (bool, error) {
		running, err := b.running(network)
		if err != nil || running.catchUp == nil || running.catchUp.registration != registration {
			return false, err
		}
		name, err := b.nameOf(ctx, running, page)
		if err != nil {
			return false, err
		}
		lacks, err := running.catchUp.lacks(name, page.Lines)
		if lacks {
			running.catchUp.again()
		}
		return lacks, err
	})
}

func (c *catchUp) lacks(chat string, lines []ircconn.Line) (bool, error) {
	if !c.current {
		return false, nil
	}
	since := c.since()
	recent := slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return domain.UnixMilli(line.Time.UnixMilli()) < since })
	if len(recent) == 0 {
		return false, nil
	}
	copies, files, err := c.exactCopies(chat, recent)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(recent, func(line ircconn.Line) bool {
		_, found := take(copies, line)
		return !found && !c.hidesRepeat(chat, line, nil, files)
	}), nil
}

// sent tells the catch-up about a message of your own. It can be from before
// the sign-in, so it proves nothing about what came after it.
func (b *Bouncer) sent(network domain.NetworkID, line *ircconn.Line, kept bool) {
	if running, err := b.running(network); err == nil && running.catchUp != nil {
		running.catchUp.mixed = true
		running.catchUp.saved(line, kept)
	}
}

func (c *catchUp) registered(ctx context.Context, registration uint64, hasHistory bool) {
	if c.abandon != nil {
		c.abandon()
	}
	c.behind()
	c.sift()
	c.registration, c.history = registration, hasHistory
	head, err := c.bouncer.reader.Head(ctx)
	if err != nil {
		c.log.Error().Err(err).Msg("could not read the newest message")
	}
	c.head, c.mixed = head, false
	if !hasHistory || !c.marked || c.closed || c.hold == nil && !c.soon() {
		c.giveUp()
	} else {
		c.startHold()
	}
	if hasHistory {
		c.start()
	}
}

// soon reports whether the next look at soju is close enough to wait for.
func (c *catchUp) soon() bool {
	return !time.UnixMilli(c.earliest.Load()).After(time.Now().Add(catchUpSoon))
}

// compares reports whether this sign-in fetches everything since the mark.
func (c *catchUp) compares() bool {
	return c.history && c.marked && c.unbased != c.registration
}

func (c *catchUp) start() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *catchUp) behind() {
	if c.current {
		c.current, c.late, c.done = false, time.Now(), make(chan struct{})
	}
}

// again starts a new look at soju. One that already runs counts no more.
func (c *catchUp) again() {
	c.broken = true
	c.behind()
	c.start()
}

// follow reports whether a line was saved, next to whoever else asks.
func (c *catchUp) follow(line *ircconn.Line) {
	if c == nil {
		return
	}
	settled, followed := line.Settled, *line
	line.Settled = func(kept bool) {
		if settled != nil {
			settled(kept)
		}
		c.saved(&followed, kept)
	}
}

func (c *catchUp) saved(line *ircconn.Line, kept bool) {
	switch {
	case !c.history:
		return
	case !kept:
		c.mixed = true
		c.lost(line)
		c.holdAfter(line)
		c.again()
		return
	case !line.Kind.Conversational() || line.Unconfirmed || line.Refused:
		return
	}
	at := ircconn.Trusted(domain.UnixMilli(line.Time.UnixMilli()), time.Now())
	c.newest = max(c.newest, at)
	switch {
	case !c.marked:
		c.mark.At, c.mark.Floor, c.marked, c.unbased = at, at, true, c.registration
		c.first(line)
	case c.unbased == c.registration:
		c.first(line)
	case c.current:
		c.mark.At = c.newest
		if time.Since(c.written) >= markEvery {
			c.write()
		}
	}
}

// lost makes sure that a message is fetched which could not be saved. Usually
// it is newer than the mark.
func (c *catchUp) lost(line *ircconn.Line) {
	if !line.Kind.Conversational() || line.Unconfirmed || line.Refused {
		return
	}
	at := ircconn.Trusted(domain.UnixMilli(line.Time.UnixMilli()), time.Now())
	// In its text logs, soju has the message at the whole second.
	before := at - at%1000 - 1
	if c.marked && c.unbased != c.registration {
		// Further back, soju is not asked again after a step of its clock.
		if before < c.mark.At && at > c.newest-catchUpOverlap {
			c.mark.At = before
			c.write()
		}
		return
	}
	if !c.marked {
		c.mark.At, c.mark.Floor, c.marked = at, at, true
	}
	if at <= c.mark.Floor {
		c.mark.Floor, c.mark.Chats.First = at, nil
	}
	c.mark.At, c.unbased = min(c.mark.At, before), 0
	c.write()
}

func (c *catchUp) first(line *ircconn.Line) {
	if chat := domain.Fold(chatOf(line)); !slices.Contains(c.mark.Chats.First, chat) {
		c.mark.Chats.First = append(c.mark.Chats.First, chat)
		c.write()
	}
}

func (c *catchUp) write() {
	if !c.marked {
		return
	}
	if err := c.save(c.ctx); err != nil {
		c.log.Error().Err(err).Msg("could not save how far the network is caught up with soju")
	}
}

func (c *catchUp) save(ctx context.Context) error {
	now := time.Now()
	c.mark.Saved = domain.UnixMilli(now.UnixMilli())
	old := c.outdated()
	if c.mark.Floor < old {
		c.mark.Chats.Seen, c.mark.Chats.First = nil, nil
	}
	if c.mark.Chats.Doubt < old {
		c.mark.Chats.Doubt = 0
	}
	maps.DeleteFunc(c.mark.Chats.Gone, func(_ string, until domain.UnixMilli) bool { return until < old })
	maps.DeleteFunc(c.mark.Chats.Hidden, func(chat string, all []history.HiddenMessage) bool {
		c.mark.Chats.Hidden[chat] = slices.DeleteFunc(all, func(each history.HiddenMessage) bool { return each.At < old })
		return len(c.mark.Chats.Hidden[chat]) == 0
	})
	if err := c.bouncer.store.SaveSojuMark(ctx, c.network, c.mark); err != nil {
		return err
	}
	c.written = now
	return nil
}

// outdated is the time before which nothing is fetched again.
func (c *catchUp) outdated() domain.UnixMilli { return c.mark.From() - 2*catchUpOverlap }

// hides remembers when soju got something from blabbrr that live chat never
// shows, such as an invite command with its key.
func (c *catchUp) hides(target string, hidden history.HiddenMessage) {
	if c.mark.Chats.Hidden == nil {
		c.mark.Chats.Hidden = make(map[string][]history.HiddenMessage)
	}
	chat := domain.Fold(target)
	c.mark.Chats.Hidden[chat] = append(c.mark.Chats.Hidden[chat], hidden)
	c.write()
}

func (c *catchUp) looksAt() history.SojuMark {
	if c == nil {
		return history.SojuMark{}
	}
	return c.mark
}

func (c *catchUp) arrived(chat string) domain.UnixMilli {
	if c == nil {
		return 0
	}
	until := c.mark.At
	waiting := c.repeats
	if c.hold != nil {
		waiting = slices.Concat(waiting, c.hold.entries)
	}
	for _, each := range waiting {
		if each.waitsIn(chat) {
			until = max(until, ircconn.Trusted(domain.UnixMilli(each.line.Time.UnixMilli()), time.Now()))
		}
	}
	return until
}

func (e heldEntry) waitsIn(chat string) bool {
	return e.run == nil && domain.Fold(e.chat) == domain.Fold(chat)
}

// forget keeps what was deleted here from coming back out of soju.
func (c *catchUp) forget(chat string, deleted history.SojuDeletion) {
	if c == nil {
		return
	}
	deleted.Until = max(deleted.Until, c.arrived(chat))
	belongs := func(each heldEntry) bool {
		if !each.waitsIn(chat) {
			return false
		}
		each.line.Settle(true)
		return true
	}
	c.repeats = slices.DeleteFunc(c.repeats, belongs)
	if c.hold != nil {
		c.hold.entries = slices.DeleteFunc(c.hold.entries, belongs)
	}
	c.mark.Chats.Delete(chat, deleted)
	delete(c.mark.Chats.Short, domain.Fold(chat))
	c.write()
	c.sift()
}

// beforeExpiry saves how far the network is caught up, so messages that expire
// next stay in soju even if blabbrr ends right after they are gone. It also
// works for a network that is disconnected.
func (c *catchUp) beforeExpiry(ctx context.Context) error {
	if c == nil || !c.marked {
		return nil
	}
	return c.save(ctx)
}

// spares is the time after which messages do not expire yet, and false when all
// of them can. soju is asked for everything after the mark, so what expires from
// there before the network is caught up would come back as new.
func (c *catchUp) spares() (after domain.UnixMilli, some bool) {
	if c == nil || !c.marked || c.current || time.Since(c.late) >= catchUpSpares {
		return 0, false
	}
	return c.mark.At, true
}

func (c *catchUp) expired(chat string, deleted history.SojuDeletion) {
	if c != nil && deleted.Source == c.mark.Source && c.mark.Expire(chat, deleted.Until) {
		c.write()
	}
}

func (c *catchUp) gone(chat string, until domain.UnixMilli) {
	if until = ircconn.Trusted(until, time.Now()); c != nil && until >= max(c.outdated(), c.mark.Chats.Gone[domain.Fold(chat)]+1) {
		c.mark.Chats.Delete(chat, history.SojuDeletion{Until: until})
		c.write()
	}
}

func (c *catchUp) justDeleted(channel string) bool {
	at := c.looksAt().Chats.Deleted[domain.Fold(channel)]
	return at > 0 && time.Since(time.UnixMilli(int64(at))) < sojuLeaves
}

func (c *catchUp) isGone(chat string, at domain.UnixMilli, files bool) bool {
	for gone, until := range c.mark.Chats.Gone {
		if at <= until && sameChat(files, gone, chat) {
			return true
		}
	}
	return false
}

// deletedOld takes out the old messages that a person deleted here with their
// chat. It reports whether the text log of another chat had them, which does
// not tell the two apart.
func (c *catchUp) deletedOld(chat string, page *ircconn.OldPage) (shared bool) {
	if c == nil {
		return false
	}
	files := fromFiles(page.Lines)
	for deleted, until := range c.mark.Chats.Deleted {
		if !sameChat(files, deleted, chat) {
			continue
		}
		before := len(page.Lines)
		page.Lines = slices.DeleteFunc(page.Lines, func(line ircconn.Line) bool { return domain.UnixMilli(line.Time.UnixMilli()) <= until })
		shared = shared || len(page.Lines) < before && domain.Fold(chat) != deleted
	}
	return shared
}

// deletedAll reports whether deletedOld takes out everything that soju has from
// one moment.
func (c *catchUp) deletedAll(chat string, at domain.UnixMilli) bool {
	return at <= c.mark.Chats.Deleted[domain.Fold(chat)]
}

// leavesOut reports whether a message from soju stays there, because it was
// removed here or live chat hid it.
func (c *catchUp) leavesOut(chat string, line ircconn.Line, blocked map[string]bool, files bool) bool {
	at := domain.UnixMilli(line.Time.UnixMilli())
	if c.isGone(chat, at, files) {
		return true
	}
	if !line.Self {
		return blocked[domain.Fold(line.Nick)]
	}
	to := domain.Fold(cmp.Or(line.Aside, chat))
	hidden := func(each history.HiddenMessage) bool {
		if each.Unechoed {
			return max(at-each.At, each.At-at) <= catchUpOverlap && history.UnechoedMessage(each.At, withoutSecrets(line.Said())) == each
		}
		return (at == each.At || at == each.At-each.At%1000) && len(line.Said()) == each.Length
	}
	for target, all := range c.mark.Chats.Hidden {
		if (sameChat(files, target, to) || said(line).Unaddressed() && partOf(files, target, chat)) && slices.ContainsFunc(all, hidden) {
			return true
		}
	}
	return false
}

// doubts reports whether a message can be one that was removed before blabbrr
// noted from which chat. soju sends what blabbrr never got on its own.
func (c *catchUp) doubts(running *network, chat string, line ircconn.Line, files bool) (bool, error) {
	at := domain.UnixMilli(line.Time.UnixMilli())
	if at > c.mark.Chats.Doubt {
		return false, nil
	}
	rooms := []domain.BufferID{running.buffers[domain.Fold(domain.ServerBufferName)]}
	if line.Kind != domain.KindNotice || domain.IsChannelName(chat) {
		var err error
		if rooms, err = c.roomsOf(chat, files); err != nil {
			return false, err
		}
	}
	for _, room := range rooms {
		if kept, err := c.bouncer.reader.KeptSince(c.ctx, room, at); kept || err != nil {
			return false, err
		}
	}
	return true, nil
}

// hidesRepeat reports whether something that soju sent again stays out. It can
// lack what live chat needs to tell, such as the host of an ignored person.
func (c *catchUp) hidesRepeat(chat string, line ircconn.Line, blocked map[string]bool, files bool) bool {
	if c.leavesOut(chat, line, blocked, files) {
		return true
	}
	running, err := c.bouncer.running(c.network)
	if err != nil || running.session == nil {
		return false
	}
	_, shown := running.session.Missed(line)
	return !shown
}

func (c *catchUp) close() {
	if c != nil {
		c.closed = true
		c.giveUp()
	}
}

func (c *catchUp) stop() {
	if c == nil || c.ctx.Err() != nil {
		return
	}
	c.close()
	c.bouncer.intake.flush()
	c.write()
	c.behind()
	c.cancel()
	close(c.done)
}

func (c *catchUp) run() {
	var ended time.Time
	var wait time.Duration
	for {
		select {
		case <-c.wake:
		case <-c.ctx.Done():
			return
		}
		for {
			if time.Since(ended) > catchUpLast {
				wait = 0
			}
			if !rest(c.ctx, time.Until(ended.Add(wait))) {
				return
			}
			ctx, cancel := context.WithCancel(c.ctx)
			problem := c.problem.Load()
			outdated := time.AfterFunc(catchUpSoon, func() { c.problem.CompareAndSwap(problem, nil) })
			plan, needed, err := c.begin(ctx, cancel)
			if err == nil && needed {
				err = c.attempt(ctx, plan)
			}
			outdated.Stop()
			cancel()
			if c.ctx.Err() != nil {
				return
			}
			if err == nil {
				c.problem.Store(nil)
			} else {
				c.problem.Store(&err)
			}
			if !needed && err == nil {
				break
			}
			ended, wait = time.Now(), min(max(2*wait, catchUpFirst), catchUpLast)
			if err == nil {
				wait = min(wait, catchUpSoon)
			}
			c.earliest.Store(ended.Add(wait).UnixMilli())
			if err == nil {
				break
			}
			c.log.Debug().Err(err).Msg("could not ask soju for missed messages yet")
		}
	}
}

func (c *catchUp) begin(ctx context.Context, cancel context.CancelFunc) (plan catchUpPlan, needed bool, err error) {
	plan, err = finish(ctx, c.bouncer, func(context.Context) (catchUpPlan, error) {
		running, err := c.bouncer.running(c.network)
		if err != nil {
			return catchUpPlan{}, err
		}
		if !c.history || c.current || running.session == nil || running.session.Generation() != c.registration {
			return catchUpPlan{}, nil
		}
		c.broken, c.abandon = false, cancel
		plan := catchUpPlan{registration: c.registration, session: running.session, marked: c.compares()}
		plan.login = historyLogin(c.bouncer.configOf(running), c.bouncer.statusOf(running).Nick)
		plan.since = c.since()
		if plan.since == c.mark.Floor {
			plan.seen = maps.Clone(c.mark.Chats.Seen)
		}
		plan.listed = min(plan.since, c.mark.Saved) - catchUpClocks
		if plan.since > 0 {
			plan.start, err = ircconn.Since(plan.since)
		}
		return plan, err
	})
	return plan, plan.session != nil, err
}

// step runs work on the bouncer queue for as long as the sign-in lasts.
func step[T any](ctx context.Context, c *catchUp, plan catchUpPlan, work func(context.Context) (T, error)) (T, error) {
	return finish(ctx, c.bouncer, func(ctx context.Context) (T, error) {
		var zero T
		if c.registration != plan.registration || c.ctx.Err() != nil {
			return zero, ircconn.ErrOffline
		}
		value, err := work(ctx)
		if err != nil {
			return zero, err
		}
		c.bouncer.intake.flush()
		if c.broken {
			return zero, errUnsaved
		}
		return value, nil
	})
}

func (c *catchUp) attempt(ctx context.Context, plan catchUpPlan) error {
	old, err := ircconn.OpenOldChats(ctx, plan.login)
	if err != nil {
		return err
	}
	defer old.Close()
	if !plan.marked {
		return c.baseline(ctx, old, plan)
	}
	if err := c.fetch(ctx, old, plan); err != nil {
		return err
	}
	_, err = step(ctx, c, plan, func(context.Context) (struct{}, error) {
		if c.hold != nil {
			c.finishChats(func(string) bool { return true })
		}
		c.sift()
		if c.bouncer.intake.flush(); !c.broken {
			c.giveUp()
			c.caughtUp()
		}
		return struct{}{}, nil
	})
	return err
}

func (c *catchUp) caughtUp() {
	c.mark.At = max(c.mark.At, c.newest)
	c.current, c.full = true, false
	c.problem.Store(nil)
	c.write()
	close(c.done)
}

// baseline finds where the messages end that soju had before blabbrr came.
func (c *catchUp) baseline(ctx context.Context, old *ircconn.OldChats, plan catchUpPlan) error {
	began := domain.UnixMilli(time.Now().UnixMilli())
	edge, err := old.Edge(ctx)
	if err != nil {
		return err
	}
	if err := plan.session.Heard(ctx, plan.registration); err != nil {
		return err
	}
	_, err = step(ctx, c, plan, func(context.Context) (struct{}, error) {
		if c.bouncer.intake.flush(); c.broken {
			return struct{}{}, errUnsaved
		}
		c.marked, c.unbased = true, 0
		c.mark.Floor, c.mark.Chats.Seen, c.mark.Chats.First, c.mark.Chats.Began = edge.At, edge.Seen, nil, began
		c.mark.At, c.newest = max(edge.At, c.newest), max(edge.At, c.newest)
		c.caughtUp()
		return struct{}{}, nil
	})
	return err
}

type cut struct {
	head   domain.MessageID
	number int
}

// fetch asks for the chats with news in rounds. After each round, everything
// that soju sent live before its answers is in the queue or saved.
func (c *catchUp) fetch(ctx context.Context, old *ircconn.OldChats, plan catchUpPlan) error {
	var blocked map[string]bool
	var waiting []*missedChat
	list, whole := old.ChatsSince(plan.listed), true
	for begun := false; !list.Last || len(waiting) > 0; begun = true {
		cut, err := step(ctx, c, plan, func(ctx context.Context) (cut, error) { return c.cut(ctx) })
		if err != nil {
			return err
		}
		round := slices.Clone(waiting[:min(len(waiting), catchUpAtOnce)])
		pages := make([]ircconn.OldPage, len(round))
		asking, asked := errgroup.WithContext(ctx)
		for i, chat := range round {
			asking.Go(func() (err error) {
				pages[i], err = old.Page(asked, chat.name, chat.through)
				return err
			})
		}
		var more []ircconn.OldChat
		listing := !list.Last
		if listing {
			if !begun {
				asking.Go(func() (err error) {
					blocked, err = old.Blocked(asked)
					return err
				})
			}
			asking.Go(func() (err error) {
				more, err = list.More(asked)
				return err
			})
		}
		if err := asking.Wait(); err != nil {
			return err
		}
		whole = whole && !slices.ContainsFunc(pages, func(page ircconn.OldPage) bool { return !fromFiles(page.Lines) })
		if len(round) > 0 {
			if err := plan.session.Heard(ctx, plan.registration); err != nil {
				return err
			}
		}
		for i, chat := range round {
			page := missedPage{OldPage: pages[i], whole: whole, head: cut.head, number: cut.number, blocked: blocked}
			finished, err := step(ctx, c, plan, func(context.Context) (bool, error) { return c.deliver(chat, page) })
			if err != nil {
				return fmt.Errorf("%s: %w", chat.name, err)
			}
			if finished {
				waiting = slices.DeleteFunc(waiting, func(each *missedChat) bool { return each == chat })
			}
		}
		if listing {
			whole = whole && !slices.ContainsFunc(more, func(chat ircconn.OldChat) bool { return chat.Latest%1000 != 0 })
			for _, chat := range more {
				if whole || chat.Latest >= plan.since {
					waiting = append(waiting, &missedChat{name: chat.Name, since: plan.since, through: plan.start, seen: plan.seen[chat.Name]})
				}
			}
		}
		if _, err := step(ctx, c, plan, func(context.Context) (struct{}, error) {
			if c.hold != nil {
				c.hold.files = whole
			}
			c.narrow(waiting, list.Last)
			if list.Last {
				c.handedOut("", plan.since, !list.Crowded && !list.Unsure)
			}
			return struct{}{}, nil
		}); err != nil {
			return err
		}
	}
	if list.Crowded {
		c.log.Warn().Msg("soju can have missed messages in more chats than it lists. This can happen with 1,000 detached channels, or after soju's text logs are restored without their modification times")
	} else if list.Unsure {
		c.log.Debug().Msg("soju can have missed messages in chats that it did not list, because of detached channels")
	}
	return nil
}

func (c *catchUp) cut(ctx context.Context) (cut, error) {
	if c.mixed {
		c.bouncer.intake.flush()
	}
	head, err := c.bouncer.reader.Head(ctx)
	if err != nil {
		return cut{}, err
	}
	if c.mixed {
		c.head, c.mixed = head, false
	}
	if c.hold == nil {
		return cut{head: head}, nil
	}
	return cut{head: head, number: c.hold.next}, nil
}

// narrow lets go of the chats that soju has no news from.
func (c *catchUp) narrow(waiting []*missedChat, listed bool) {
	if c.hold == nil || !listed {
		return
	}
	c.hold.listed, c.hold.waiting = true, nil
	for _, chat := range waiting {
		c.hold.waiting = append(c.hold.waiting, chat.name)
	}
	c.finishChats(func(chat string) bool { return !c.hold.covers(chat) })
}

func (c *catchUp) roomsOf(chat string, files bool) ([]domain.BufferID, error) {
	var rooms []domain.BufferID
	room, err := c.bouncer.reader.BufferNamed(c.ctx, c.network, chat)
	switch {
	case err == nil:
		rooms = append(rooms, room.ID)
	case !errors.Is(err, history.ErrNotFound):
		return nil, err
	}
	if !files || !strings.Contains(ircconn.FileName(chat), "-") {
		return rooms, nil
	}
	chats, err := c.bouncer.reader.SavedChats(c.ctx, c.network)
	if err != nil {
		return nil, err
	}
	for _, each := range chats {
		if ircconn.SameFile(each.Name, chat) && !slices.Contains(rooms, each.ID) {
			rooms = append(rooms, each.ID)
		}
	}
	return rooms, nil
}

func (c *catchUp) since() domain.UnixMilli {
	since := c.mark.At - catchUpOverlap
	if c.full {
		since = min(since, c.mark.From())
	}
	return max(since-since%1000, c.mark.Floor)
}

// exactCopies also reports whether the lines can be from the text logs of soju.
func (c *catchUp) exactCopies(chat string, lines []ircconn.Line) (copies *history.Copies, files bool, err error) {
	files = fromFiles(lines)
	copies, err = c.copies(chat, lines, files)
	if err == nil && files && copies.Milliseconds() {
		files = false
		copies, err = c.copies(chat, lines, false)
	}
	return copies, files, err
}

func (c *catchUp) copies(chat string, lines []ircconn.Line, whole bool) (*history.Copies, error) {
	b := c.bouncer
	running, err := b.running(c.network)
	if err != nil {
		return nil, err
	}
	search := history.CopySearch{Server: running.buffers[domain.Fold(domain.ServerBufferName)], Whole: whole}
	if !domain.IsChannelName(chat) {
		search.Person = chat
	}
	if search.Rooms, err = c.roomsOf(chat, whole); err != nil {
		return nil, err
	}
	for i, line := range lines {
		at := domain.UnixMilli(line.Time.UnixMilli())
		if i == 0 || at < search.From {
			search.From = at
		}
		search.To = max(search.To, at)
	}
	return b.reader.SojuCopies(c.ctx, search)
}

// unsaved leaves out what soju repeated although it is saved. In a text log it
// would stand in for an equal message from the same second, which then shows
// twice.
func (c *catchUp) unsaved(chat string, lines []ircconn.Line, held []heldEntry, files bool) ([]heldEntry, error) {
	repeated := func(entry heldEntry) bool { return entry.line.Repeated }
	if !files || !slices.ContainsFunc(held, repeated) {
		return held, nil
	}
	saved, err := c.copies(chat, lines, files)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(held), func(entry heldEntry) bool {
		if !repeated(entry) {
			return false
		}
		_, found := take(saved, *entry.line)
		return found
	}), nil
}

// deliver puts the messages of a page in place that are not here yet, in the
// order of soju, and lets go of the held ones it contains. It reports false
// when the chat needs another page, or the same one again.
func (c *catchUp) deliver(chat *missedChat, page missedPage) (finished bool, err error) {
	b := c.bouncer
	running, err := b.running(c.network)
	if err != nil {
		return false, err
	}
	// Only the messages have the exact name of a chat, because soju can list it
	// in lower case. It lists its detached channels with their own names.
	name := page.Name
	lines, before, seen := slices.Concat(chat.last, page.Lines), len(chat.last), 0
	page.whole = page.whole && fromFiles(lines)
	switch {
	case page.quiet != nil:
		name = chat.name
	case page.whole:
		if name, err = b.nameOf(c.ctx, running, page.OldPage); err != nil {
			return false, err
		}
	}
	here := func(each string) bool {
		return sameChat(page.whole, each, name) || sameChat(page.whole, each, chat.name)
	}
	if c.hold != nil {
		c.hold.files = page.whole
	}
	var waiting, held []heldEntry
	if len(lines) > 0 {
		copies, err := c.copies(name, lines, page.whole)
		if err != nil {
			return false, err
		}
		if c.hold != nil {
			for _, entry := range c.hold.entries {
				if !entry.heldBefore && entry.line.Kind.Conversational() && here(entry.chat) {
					waiting = append(waiting, entry)
				}
			}
			if held, err = c.unsaved(name, lines, waiting, page.whole); err != nil {
				return false, err
			}
			for _, entry := range held {
				copies.Hold(said(*entry.line))
			}
		}
		seen = min(chat.seen, sentAt(page.Lines, c.mark.Floor))
		switch first := slices.ContainsFunc(c.mark.Chats.First, func(each string) bool { return sameChat(page.whole, each, name) }); {
		case before > 0:
			before += seen
		case first || seen > 0:
			drafts := make([]history.Draft, 0, len(lines))
			for _, line := range lines {
				drafts = append(drafts, said(line))
			}
			older := copies.Older(drafts, c.mark.Floor, seen)
			lines, before = lines[older:], max(0, seen-older)
		}
		if page.Crowded {
			lines = withReplayed(lines, before, waiting)
		}
		steps, sure := c.compare(copies, lines, before, held, page)
		if !sure {
			return false, nil
		}
		if !c.place(running, name, steps, page) {
			return false, errUnsaved
		}
	}
	c.read.Add(int64(len(page.Lines)))
	last := page.Last || page.Through == chat.through
	chat.through = page.Through
	chat.last, chat.seen = sameTimeAsLast(lines), chat.seen-seen
	if page.Skipped {
		gone := len(lines) > 0 && c.isGone(name, domain.UnixMilli(lines[0].Time.UnixMilli()), page.whole)
		chat.skipped = chat.skipped || !gone
		c.log.Warn().Str("chat", name).Msg("soju can have more messages from one second than it hands out, so some of them can be missing")
	}
	if !last {
		return false, nil
	}
	c.handedOut(name, chat.since, !chat.skipped)
	if c.hold != nil {
		c.hold.done = append(c.hold.done, chat.name, name)
		c.finishChats(here)
	}
	return true, nil
}

// handedOut remembers whether soju could hand out everything of a chat since a
// time.
func (c *catchUp) handedOut(chat string, since domain.UnixMilli, whole bool) {
	chat = domain.Fold(chat)
	before, short := c.mark.Chats.Short[chat]
	switch {
	case whole && short && since <= before:
		delete(c.mark.Chats.Short, chat)
	case !whole && (!short || since < before):
		if c.mark.Chats.Short == nil {
			c.mark.Chats.Short = make(map[string]domain.UnixMilli)
		}
		c.mark.Chats.Short[chat] = since
	default:
		return
	}
	c.write()
}

type placing struct {
	line ircconn.Line
	held *heldEntry
	// answers is a message of our own that was saved without an answer.
	answers domain.MessageID
}

type wording struct {
	at                domain.UnixMilli
	nick, text, msgid string
}

func wordingOf(line ircconn.Line) wording {
	draft := said(line)
	return wording{at: draft.Time, nick: domain.Fold(draft.Nick), text: draft.Text, msgid: draft.MsgID}
}

// withReplayed puts what soju repeated from the middle of a crowded moment
// between the two ends that it hands out. It leaves the lines alone unless the
// repeats continue the first end and lead up to the last one.
func withReplayed(lines []ircconn.Line, before int, held []heldEntry) []ircconn.Line {
	moment := sameTimeAsLast(lines)
	start := len(lines) - len(moment)
	if len(moment) == 0 || !lines[start].Time.Equal(moment[0].Time) {
		return lines
	}
	var repeats []ircconn.Line
	for _, entry := range held {
		if entry.line.Repeated && entry.line.Time.Equal(moment[0].Time) {
			repeats = append(repeats, *entry.line)
		}
	}
	first, middle := moment, repeats
	for len(first) > 0 && len(middle) > 0 && wordingOf(first[len(first)-1]) == wordingOf(middle[len(middle)-1]) {
		first, middle = first[:len(first)-1], middle[:len(middle)-1]
	}
	same := func(a, b ircconn.Line) bool { return wordingOf(a) == wordingOf(b) }
	overlap := min(len(first), len(middle))
	for !slices.EqualFunc(first[len(first)-overlap:], middle[:overlap], same) {
		overlap--
	}
	middle = middle[overlap:]
	unrepeated := make(map[wording]bool)
	for _, line := range first[:len(first)-overlap] {
		unrepeated[wordingOf(line)] = true
	}
	at := start + len(first)
	if len(first) == len(moment) || at < before || slices.ContainsFunc(middle, func(line ircconn.Line) bool { return unrepeated[wordingOf(line)] }) {
		return lines
	}
	return slices.Insert(slices.Clone(lines), at, middle...)
}

// compare finds what is missing. A line that soju sent live since the sign-in
// can have an equal one before it that was missed. When it arrived after the
// page was asked for, only another look at the page can tell.
func (c *catchUp) compare(copies *history.Copies, lines []ircconn.Line, before int, held []heldEntry, page missedPage) (steps []placing, sure bool) {
	live := false
	equals := make(map[wording]int)
	for i, line := range lines {
		twin := wordingOf(line)
		equals[twin]++
		known, found := take(copies, line)
		if i < before {
			continue
		}
		if !found {
			steps = append(steps, placing{line: line})
			continue
		}
		entry, since := (*heldEntry)(nil), known.ID > c.head && !c.mixed
		fresh := known.ID > page.head
		if known.Held >= 0 {
			entry = &held[known.Held]
			fresh = entry.live(c.registration) && entry.number >= page.number
			since = entry.live(c.registration) && entry.run == nil
			steps = append(steps, placing{line: line, held: entry})
		} else if known.Unconfirmed {
			steps = append(steps, placing{line: line, answers: known.ID})
		}
		if fresh && (!live || equals[twin] > 1) {
			return nil, false
		}
		live = live || since
	}
	return steps, true
}

// take finds the copy of a line, which history keeps without its secrets.
func take(copies *history.Copies, line ircconn.Line) (history.Copy, bool) {
	draft := said(line)
	known, found := copies.Take(draft)
	if masked := withoutSecrets(line.Text); !found && line.Self && masked != line.Text {
		draft.Text = masked
		return copies.Take(draft)
	}
	return known, found
}

// place reports false when a message could not be saved. The held ones after it
// stay where they are then, and while there is a hold, the missed ones stay in
// soju.
func (c *catchUp) place(running *network, name string, steps []placing, page missedPage) bool {
	b, added, doubted := c.bouncer, 0, 0
	adding, releasing := false, false
	saved := func() bool {
		if adding || releasing {
			b.intake.flush()
			adding, releasing = false, false
		}
		return page.quiet != nil || !c.broken
	}
	for _, next := range steps {
		line, at := next.line, domain.UnixMilli(next.line.Time.UnixMilli())
		if next.answers != 0 {
			c.confirm(next.answers, line)
			continue
		}
		if page.quiet == nil {
			c.newest = max(c.newest, ircconn.Trusted(at, time.Now()))
		}
		if next.held != nil {
			// A message of your own cannot be fetched again with the others.
			if (adding || next.held.run != nil) && !saved() || c.broken && page.quiet == nil {
				return false
			}
			releasing = true
			if next.held.line.Repeated && c.hidesRepeat(name, *next.held.line, page.blocked, page.whole) {
				c.drop(*next.held)
			} else {
				if page.whole {
					belongsTo(next.held.line, name)
				}
				c.release(*next.held, name)
			}
			continue
		}
		if page.quiet == nil && c.broken && c.hold != nil && c.hold.covers(name) {
			return false
		}
		if c.leavesOut(name, line, page.blocked, page.whole) {
			continue
		}
		doubt, err := c.doubts(running, name, line, page.whole)
		if err != nil {
			c.log.Error().Err(err).Msg("could not tell whether a missed message was deleted before the upgrade")
			return false
		}
		if doubt {
			doubted++
			continue
		}
		line.Target = name
		line, shown := running.session.Missed(line)
		if !shown {
			continue
		}
		if line.Self && line.Kind == domain.KindNotice && !domain.IsChannelName(name) {
			line = aside(line)
		}
		if page.ensure != nil {
			if err := page.ensure(); err != nil {
				c.log.Error().Err(err).Msg("could not make the room of a detached channel")
				return false
			}
		}
		c.mixed = true
		if line.Settled, line.Quiet = page.quiet, page.quiet != nil; !line.Quiet {
			c.follow(&line)
		}
		b.intake.receive(operation{network: c.network, generation: running.generation, line: &line, released: true, missed: page.quiet == nil})
		added, adding = added+1, true
	}
	if !saved() {
		return false
	}
	if doubted > 0 {
		c.log.Info().Int("messages", doubted).Msg("left messages in soju that could have been deleted here before the upgrade")
	}
	if added > 0 {
		c.log.Info().Str("chat", name).Int("messages", added).Msg("added messages that were missed")
	}
	return true
}

func (c *catchUp) confirm(id domain.MessageID, line ircconn.Line) {
	if err := c.bouncer.confirm(c.ctx, id, domain.UnixMilli(line.Time.UnixMilli()), line.MsgID); err != nil {
		c.log.Error().Err(err).Msg("could not save that soju has a message of your own")
	}
}

func sentAt(lines []ircconn.Line, at domain.UnixMilli) int {
	for i, line := range lines {
		if domain.UnixMilli(line.Time.UnixMilli()) != at {
			return i
		}
	}
	return len(lines)
}

func sameTimeAsLast(lines []ircconn.Line) []ircconn.Line {
	if len(lines) == 0 {
		return nil
	}
	newest := slices.MaxFunc(lines, func(a, b ircconn.Line) int { return a.Time.Compare(b.Time) }).Time
	return slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return !line.Time.Equal(newest) })
}
