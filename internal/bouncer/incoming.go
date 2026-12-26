package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	burstLimit   = 64
	drainTimeout = 5 * time.Second
	burstDelay   = 12 * time.Millisecond
	sojuGoodbye  = 2 * time.Second
)

type operation struct {
	run        func(context.Context)
	refuse     func()
	finish     bool
	network    domain.NetworkID
	generation uint64
	update     func(context.Context, *network)
	line       *ircconn.Line
	saved      func(bool)
}

type confirmation struct {
	network domain.NetworkID
	saved   func(bool)
}

func (b *Bouncer) process(ctx context.Context) error {
	incoming, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		timer := time.NewTimer(drainTimeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-incoming.Done():
		}
	})
	defer stop()
	var pending []history.Draft
	var outbound []delivery
	var origins []domain.NetworkID
	var confirmations []confirmation
	unsaved := make(map[domain.NetworkID]struct{})
	timer := time.NewTimer(burstDelay)
	timer.Stop()
	defer timer.Stop()
	var due <-chan time.Time
	var last time.Time
	flush := func() {
		if len(pending) > 0 {
			due = nil
			if err := b.storeIncoming(incoming, pending, outbound); err != nil {
				for _, id := range origins {
					unsaved[id] = struct{}{}
				}
			}
		}
		for _, receipt := range confirmations {
			_, failed := unsaved[receipt.network]
			receipt.saved(!failed)
		}
		for _, receipt := range confirmations {
			delete(unsaved, receipt.network)
		}
		origins = origins[:0]
		clear(confirmations)
		confirmations = confirmations[:0]
		clear(outbound)
		outbound = outbound[:0]
		clear(pending)
		pending = pending[:0]
	}
	receive := func(op operation) {
		if op.run != nil {
			flush()
			switch {
			case ctx.Err() == nil:
				op.run(ctx)
			case op.finish:
				op.run(incoming)
			case op.refuse != nil:
				op.refuse()
			}
			return
		}
		if running := b.currentNetwork(op.network, op.generation); running != nil {
			if op.update != nil {
				flush()
				op.update(incoming, running)
				return
			}
			if op.saved != nil {
				confirmations = append(confirmations, confirmation{network: op.network, saved: op.saved})
				if len(pending) == 0 {
					flush()
				}
				return
			}
			if !op.line.Received.IsZero() {
				longest(time.Since(op.line.Received), &b.ingestStats.longestWait)
			}
			if op.line.Joined != nil || op.line.Left {
				flush()
				running.live.membership(op.line)
			}
			forgotten := running.forgets(op.line)
			var draft history.Draft
			var err error
			if !forgotten {
				draft, err = b.draft(incoming, running, *op.line, 0, flush)
			}
			switch {
			case forgotten:
			case err != nil:
				unsaved[op.network] = struct{}{}
				running.live.prepare(op.line).finish(err)
				b.ingestStats.failures.Add(1)
				b.log.Error().Err(err).Msg("could not prepare an incoming line")
			case b.logging.Skips(op.network, draft.Buffer, draft.Kind):
				// IRC clients still need the line to keep up with the
				// channel. The stored lines before it go out first.
				flush()
				b.hub.Publish(domain.ActivityUnlogged{Message: unlogged(draft)})
			default:
				pending = append(pending, draft)
				origins = append(origins, op.network)
				if b.options.Autobrr {
					outbound = append(outbound, running.live.prepare(op.line))
				}
			}
		}
		now := time.Now()
		quiet := len(b.ops) == 0 && now.Sub(last) >= 2*burstDelay
		last = now
		if len(pending) >= burstLimit || quiet {
			flush()
		} else if len(pending) > 0 && due == nil {
			timer.Reset(burstDelay)
			due = timer.C
		}
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-due:
			flush()
		case op := <-b.ops:
			receive(op)
		}
	}
	for heard := b.hearSojuOut(incoming); heard != nil; {
		select {
		case <-heard:
			heard = nil
		case <-due:
			flush()
		case op := <-b.ops:
			receive(op)
		}
	}
	close(b.draining)
	b.submitting.Lock()
	close(b.ops)
	b.submitting.Unlock()
	for op := range b.ops {
		if incoming.Err() != nil {
			break
		}
		receive(op)
	}
	flush()
	if incoming.Err() != nil {
		return fmt.Errorf("could not finish saving incoming messages before shutdown: %w", context.DeadlineExceeded)
	}
	return nil
}

func (b *Bouncer) storeIncoming(ctx context.Context, drafts []history.Draft, outbound []delivery) error {
	started := time.Now()
	_, err := b.appendLines(ctx, drafts)
	longest(time.Since(started), &b.ingestStats.longestWrite)
	if len(drafts) > 1 && errors.Is(err, history.ErrAppendRolledBack) && ctx.Err() == nil {
		var failed error
		for i := range drafts {
			var line []delivery
			if len(outbound) > 0 {
				line = outbound[i : i+1]
			}
			failed = errors.Join(failed, b.storeIncoming(ctx, drafts[i:i+1], line))
		}
		return failed
	}
	for _, event := range outbound {
		event.finish(err)
	}
	if err == nil {
		return nil
	}
	b.ingestStats.failures.Add(int64(len(drafts)))
	b.log.Error().Err(err).Int("lines", len(drafts)).Msg("could not store incoming lines")
	return err
}

// unlogged is the message a draft would have become, for an activity line
// that history does not keep.
func unlogged(draft history.Draft) domain.Message {
	origin := draft.Origin
	origin.Command = cmp.Or(origin.Command, draft.Kind.Command())
	return domain.Message{
		Buffer: draft.Buffer,
		Time:   draft.Time,
		Kind:   draft.Kind,
		Nick:   draft.Nick,
		Text:   draft.Text,
		Style:  draft.Style,
		Role:   draft.Role,
		Self:   draft.Self,
		MsgID:  draft.MsgID,
		Origin: origin,
	}
}

func (b *Bouncer) appendLines(ctx context.Context, drafts []history.Draft) ([]domain.Message, error) {
	stored, err := b.store.Append(ctx, drafts...)
	if err != nil {
		return nil, err
	}
	for _, message := range stored {
		b.hub.Publish(domain.MessageAppended{Message: message})
	}
	return stored, nil
}

func (b *Bouncer) ingest(ctx context.Context, id domain.NetworkID, line ircconn.Line, clientTag string, replyTo domain.MessageID) (domain.Message, error) {
	running, err := b.running(id)
	if err != nil {
		return domain.Message{}, err
	}
	draft, err := b.draft(ctx, running, line, replyTo, nil)
	if err != nil {
		return domain.Message{}, err
	}
	draft.ClientTag = clientTag
	stored, err := b.appendLines(ctx, []history.Draft{draft})
	if err != nil {
		return domain.Message{}, err
	}
	return stored[0], nil
}

func (b *Bouncer) draft(ctx context.Context, running *network, line ircconn.Line, replyTo domain.MessageID, flush func()) (history.Draft, error) {
	bufferID, name, kind, err := b.bufferFor(ctx, running, line.Target, flush)
	if err != nil {
		return history.Draft{}, err
	}
	b.mu.RLock()
	ownNick := running.status.Nick
	b.mu.RUnlock()
	relayed := b.relayed(ctx, bufferID, name, line, flush)
	said := line
	said.Text = line.Text[relayed.Cut:]
	reply := replyTarget(said, kind, replyTo)
	if reply.Lead > 0 {
		reply.Lead += relayed.Cut
	}
	return history.Draft{
		Buffer:      bufferID,
		Time:        domain.UnixMilli(line.Time.UnixMilli()),
		Kind:        line.Kind,
		Nick:        line.Nick,
		Text:        line.Text,
		Style:       line.Style,
		Role:        line.Role,
		Self:        line.Self,
		Unconfirmed: line.Unconfirmed,
		MsgID:       line.MsgID,
		Highlight:   !line.Self && !line.Quiet && line.Kind.Conversational() && (kind == domain.BufferQuery || b.pings(said.Text, ownNick)) && !sameNick(relayed.Speaker, ownNick),
		Reply:       reply,
		Speaker:     relayed.Speaker,
		Cut:         relayed.Cut,
		Origin:      domain.Origin{User: line.User, Account: line.Account, Command: line.Command, ReplyTo: line.ReplyTo, Aside: line.Aside, Realname: line.Realname},
	}, nil
}

func (b *Bouncer) SetLogging(ctx context.Context, change history.LoggingChange) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		updated, err := b.store.SetLogging(ctx, change)
		if err == nil {
			b.logging = updated
		}
		return struct{}{}, err
	})
	return err
}
