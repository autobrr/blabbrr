package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	brokenSignIns = 5
	collectCheck  = 50 * time.Millisecond
)

// standing is how far the live connection of a network is caught up with soju.
type standing struct {
	generation uint64
	caughtUp   bool
	read       int64
	problem    error
	done       <-chan struct{}
}

// collect waits until every message that soju stored before this call is saved
// here, except for those in detached channels. soju stores a message and sends
// it in one step, so on a connection that did not break, the answer to a ping
// comes after all of them. After a break, catchUp fetches what was missed.
func (w *sojuMove) collect(ctx context.Context, patience time.Duration) error {
	since, signIns := time.Now(), 0
	var before standing
	for {
		now, err := w.standing(ctx)
		switch {
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case err == nil && (now.caughtUp || errors.Is(now.problem, ircconn.ErrNoHistory)):
			return nil
		case cannotGoOn(cmp.Or(err, now.problem)):
			return cmp.Or(err, now.problem)
		}
		if err == nil {
			if signIns == 0 || now.generation != before.generation {
				signIns++
			}
			if before.done != nil && now.read != before.read {
				since = time.Now()
				if err := w.tell(ctx, int(now.read-before.read)); err != nil {
					return err
				}
			}
			before = now
		}
		switch {
		case signIns > brokenSignIns:
			return &moveError{reason: "The connection to soju keeps breaking, so blabbrr could not get all of its messages. Try again once it is stable."}
		case time.Since(since) > patience:
			return cmp.Or(err, now.problem, ircconn.ErrOffline)
		}
		select {
		case <-now.done:
		case <-time.After(collectCheck):
		case <-ctx.Done():
		}
	}
}

// doubt keeps the place of the last look at soju, however much arrives live
// after it. While soju turns a network off, it can store a message and send it
// to nobody.
func (w *sojuMove) doubt(ctx context.Context) error {
	return w.tellCatchUp(ctx, func(c *catchUp) error { c.behind(); return nil })
}

// lookAgain compares what is here since that place, and since anything that
// soju could not hand out before, with what soju has.
func (w *sojuMove) lookAgain(ctx context.Context, patience time.Duration) error {
	if err := w.tellCatchUp(ctx, func(c *catchUp) error { c.full = true; c.again(); return nil }); err != nil {
		return err
	}
	return w.collect(ctx, patience)
}

// fillGaps looks again only if soju could not hand out everything before.
func (w *sojuMove) fillGaps(ctx context.Context, patience time.Duration) error {
	gaps := false
	if err := w.tellCatchUp(ctx, func(c *catchUp) error { gaps = len(c.mark.Chats.Short) > 0; return nil }); err != nil || !gaps {
		return err
	}
	return w.lookAgain(ctx, patience)
}

// gotAll fails when soju could not hand out everything that it has. This is
// saved with the mark, so neither a restart nor a new attempt forgets it.
func (w *sojuMove) gotAll(ctx context.Context) error {
	return w.tellCatchUp(ctx, func(c *catchUp) error {
		short := slices.Sorted(maps.Keys(c.mark.Chats.Short))
		switch {
		case len(short) == 0:
			return nil
		case short[len(short)-1] == "":
			return &moveError{reason: "soju may have messages in more conversations than it can list, so blabbrr could not check that all of them are here."}
		}
		name := short[len(short)-1]
		if room, err := w.bouncer.reader.BufferNamed(ctx, w.network, name); err == nil {
			name = room.Name
		}
		return &moveError{reason: fmt.Sprintf("soju may have more messages from one second in %s than it can hand out, so blabbrr could not check that all of them are here.", name)}
	})
}

func (w *sojuMove) tellCatchUp(ctx context.Context, tell func(*catchUp) error) error {
	_, err := perform(ctx, w.bouncer, func(context.Context) (struct{}, error) {
		running, err := w.bouncer.running(w.network)
		if err == nil && running.catchUp != nil {
			err = tell(running.catchUp)
		}
		return struct{}{}, err
	})
	return err
}

func (w *sojuMove) standing(ctx context.Context) (standing, error) {
	session, generation, err := w.live()
	if err != nil {
		return standing{}, err
	}
	if err := session.CaughtUp(ctx, generation); err != nil {
		return standing{}, err
	}
	return perform(ctx, w.bouncer, func(context.Context) (standing, error) {
		running, err := w.unchanged()
		if err != nil {
			return standing{}, err
		}
		c := running.catchUp
		switch {
		case c == nil:
			return standing{}, &moveError{reason: "blabbrr could not read which messages from soju it already has. Restart blabbrr and try again."}
		case c.registration != generation:
			return standing{}, ircconn.ErrOffline
		}
		c.sift()
		w.bouncer.intake.flush()
		now := standing{generation: generation, caughtUp: c.current || !c.history, read: c.read.Load(), done: c.done}
		if problem := c.problem.Load(); problem != nil {
			now.problem = *problem
		}
		return now, nil
	})
}

// tell shows that a long wait goes on.
func (w *sojuMove) tell(ctx context.Context, read int) error {
	w.fetched, w.moved = w.fetched+read, w.moved || read > 0
	if read == 0 || time.Since(w.told) < sojuNews {
		return nil
	}
	w.told = time.Now()
	return w.save(ctx, nil, func(move *history.MoveRecord) { move.Fetched = w.fetched })
}

// fetchDetached brings what soju keeps in detached channels, which it never
// sends here. Each one goes on after the last message that is saved.
func (w *sojuMove) fetchDetached(ctx context.Context, patience time.Duration) error {
	return w.insist(ctx, patience, sojuRetryFirst, sojuRetryLast, func() error { return w.tryDetached(ctx) })
}

var errDetachedUnknown = errors.New("bouncer: soju did not say which channels are detached")

func (w *sojuMove) tryDetached(ctx context.Context) error {
	running, err := w.unchanged()
	if err != nil {
		return err
	}
	old, err := ircconn.OpenOldChats(ctx, historyLogin(w.bouncer.configOf(running), w.bouncer.statusOf(running).Nick))
	if errors.Is(err, ircconn.ErrNoHistory) {
		return nil
	}
	if err != nil {
		return err
	}
	defer old.Close()
	detached, complete, err := old.Detached(ctx)
	switch {
	case errors.Is(err, ircconn.ErrNoAnswer), err == nil && !complete:
		return errDetachedUnknown
	case err != nil:
		return err
	case len(detached) == 0:
		return nil
	}
	blocked, err := old.Blocked(ctx)
	if err != nil {
		return err
	}
	for _, name := range detached {
		if err := w.fetchChannel(ctx, old, name, blocked); errors.Is(err, ircconn.ErrNoHistory) {
			return nil
		} else if err != nil {
			return &ircconn.UnreadError{Chat: name, Err: err}
		}
	}
	return nil
}

func (w *sojuMove) fetchChannel(ctx context.Context, old *ircconn.OldChats, name string, blocked map[string]bool) error {
	complete, err := perform(ctx, w.bouncer, func(ctx context.Context) (domain.UnixMilli, error) {
		running, err := w.unchanged()
		if err != nil {
			return 0, err
		}
		complete, err := w.completeUntil(ctx, name)
		complete = max(0, complete-catchUpOverlap)
		if c := running.catchUp; c != nil {
			for chat, since := range c.mark.Chats.Short {
				if sameChat(true, chat, name) {
					complete = min(complete, since)
				}
			}
		}
		return complete, err
	})
	if err != nil {
		return err
	}
	since := complete - complete%1000
	through, err := ircconn.Since(since)
	if err != nil {
		return err
	}
	chat := &missedChat{name: name, since: since, through: through}
	for {
		page, err := old.Page(ctx, chat.name, chat.through)
		if err != nil {
			return err
		}
		finished, err := w.bouncer.moveStep(ctx, func(ctx context.Context) (bool, error) {
			return w.placeDetached(ctx, chat, missedPage{OldPage: page, whole: true, blocked: blocked})
		})
		if finished || err != nil {
			return err
		}
		if err := w.tell(ctx, len(page.Lines)); err != nil {
			return err
		}
	}
}

// completeUntil finds when a detached channel was last complete here. While it
// is attached, everything that others say arrives, so that is the last such
// message. Without one, the channel begins with the old messages, or where
// blabbrr began if they were not added.
func (w *sojuMove) completeUntil(ctx context.Context, name string) (domain.UnixMilli, error) {
	running, err := w.unchanged()
	if err != nil {
		return 0, err
	}
	room, err := w.bouncer.reader.BufferNamed(ctx, w.network, name)
	if err != nil && !errors.Is(err, history.ErrNotFound) {
		return 0, err
	}
	if err == nil {
		if heard, err := w.bouncer.reader.LastHeard(ctx, room.ID); heard != 0 || err != nil {
			return ircconn.Trusted(heard, time.Now()), err
		}
	}
	job, err := w.bouncer.reader.SojuJob(ctx, w.network)
	if err != nil && !errors.Is(err, history.ErrNotFound) {
		return 0, err
	}
	if job.State == domain.SojuDone || running.catchUp == nil {
		return 0, nil
	}
	return cmp.Or(running.catchUp.mark.Chats.Began, running.catchUp.mark.Floor), nil
}

// placeDetached adds a page without showing the channel, because the person
// left it out of their chats in soju.
func (w *sojuMove) placeDetached(ctx context.Context, chat *missedChat, page missedPage) (finished bool, err error) {
	b := w.bouncer
	running, err := w.unchanged()
	if err != nil {
		return false, err
	}
	name := chat.name
	folded := domain.Fold(name)
	if running.leaving[folded].deleted || running.catchUp == nil {
		return true, nil
	}
	page.Skipped = page.Skipped && !running.catchUp.deletedAll(name, page.At)
	if running.catchUp.deletedOld(name, &page.OldPage) {
		b.log.Warn().Int64("network", int64(w.network)).Str("chat", name).Msg("left messages in soju, because their text log also has those of a deleted channel")
		if err := b.store.MissSojuMessages(ctx, w.network); err != nil {
			return false, err
		}
	}
	var room domain.Buffer
	if _, known := running.buffers[folded]; !known {
		defer delete(running.buffers, folded)
	}
	page.ensure = func() (err error) {
		if room.ID != 0 {
			return nil
		}
		if room, err = b.hiddenRoom(ctx, w.network, name); err == nil {
			running.buffers[folded] = room.ID
		}
		return err
	}
	if page.head, err = b.reader.Head(ctx); err != nil {
		return false, err
	}
	var failed atomic.Bool
	page.quiet = func(kept bool) {
		if !kept {
			failed.Store(true)
		}
	}
	finished, err = running.catchUp.deliver(chat, page)
	b.intake.flush()
	switch {
	case err != nil:
		return false, err
	case failed.Load():
		// The next attempt has to begin here, even if later ones were saved.
		running.catchUp.handedOut(name, chat.since, false)
		return false, errUnsaved
	case room.ID == 0:
		// An earlier attempt can have saved the messages without marking them read.
		room, err = b.reader.BufferNamed(ctx, w.network, name)
		if errors.Is(err, history.ErrNotFound) {
			return finished, nil
		}
		if err != nil {
			return false, err
		}
	}
	if !room.Closed {
		return finished, nil
	}
	head, err := b.reader.Head(ctx)
	if err != nil {
		return false, err
	}
	state, err := b.store.SetRead(ctx, room.ID, domain.ReadChange{UpTo: head})
	if err == nil {
		b.hub.Publish(domain.ReadChanged{State: state})
	}
	return finished, err
}

// hiddenRoom is the conversation of a channel. A new one is not shown.
func (b *Bouncer) hiddenRoom(ctx context.Context, network domain.NetworkID, name string) (domain.Buffer, error) {
	room, created, err := b.store.EnsureBuffer(ctx, network, name, domain.BufferChannel, false)
	if err != nil || !created {
		return room, err
	}
	if room, err = b.store.SetBufferClosed(ctx, room.ID, true); err == nil {
		b.publishRooms(ctx, room)
	}
	return room, err
}
