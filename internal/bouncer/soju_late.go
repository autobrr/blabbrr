package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
func (w *sojuMove) doubt(ctx context.Context) error { return w.tellCatchUp(ctx, (*catchUp).behind) }

// lookAgain compares what is here since that place with what soju has.
func (w *sojuMove) lookAgain(ctx context.Context, patience time.Duration) error {
	if err := w.tellCatchUp(ctx, (*catchUp).again); err != nil {
		return err
	}
	return w.collect(ctx, patience)
}

func (w *sojuMove) tellCatchUp(ctx context.Context, tell func(*catchUp)) error {
	_, err := perform(ctx, w.bouncer, func(context.Context) (struct{}, error) {
		running, err := w.bouncer.running(w.network)
		if err == nil && running.catchUp != nil {
			tell(running.catchUp)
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
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (w *sojuMove) fetchChannel(ctx context.Context, old *ircconn.OldChats, name string, blocked map[string]bool) error {
	complete, err := perform(ctx, w.bouncer, func(ctx context.Context) (domain.UnixMilli, error) { return w.completeUntil(ctx, name) })
	if err != nil {
		return err
	}
	since := max(0, complete-catchUpOverlap)
	through, err := ircconn.Since(since - since%1000)
	if err != nil {
		return err
	}
	chat := &missedChat{name: name, through: through}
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
	room, err := w.bouncer.reader.BufferNamed(ctx, w.network, running.nameOf(ircconn.OldPage{Name: name}))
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

// receive saves a message from the direct connection before the next one is
// read. It stays here, even if the network goes back to soju.
func (w *sojuMove) receive(ctx context.Context, line ircconn.Line) {
	_, err := finish(context.WithoutCancel(ctx), w.bouncer, func(context.Context) (struct{}, error) {
		running, err := w.bouncer.running(w.network)
		if err == nil {
			w.bouncer.intake.receive(operation{network: w.network, generation: running.generation, line: &line, direct: w.plan.Config.Nick, released: true})
			w.bouncer.intake.flush()
		}
		return struct{}{}, err
	})
	if err != nil {
		w.log.Error().Err(err).Msg("could not take in a message from the direct connection")
	}
}

// placeDetached adds a page without showing the channel, because the person
// left it out of their chats in soju.
func (w *sojuMove) placeDetached(ctx context.Context, chat *missedChat, page missedPage) (finished bool, err error) {
	b := w.bouncer
	running, err := w.unchanged()
	if err != nil {
		return false, err
	}
	name := running.nameOf(page.OldPage)
	folded := domain.Fold(name)
	if running.leaving[folded].deleted || running.catchUp == nil {
		return true, nil
	}
	var room domain.Buffer
	if len(page.Lines) > 0 {
		if room, err = b.hiddenRoom(ctx, w.network, name); err != nil {
			return false, err
		}
		if _, known := running.buffers[folded]; !known {
			running.buffers[folded] = room.ID
			defer delete(running.buffers, folded)
		}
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
		return false, errUnsaved
	case !room.Closed:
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
