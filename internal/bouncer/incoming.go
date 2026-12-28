package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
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
	// direct is your nick on the direct connection that a line came from while
	// the network can still go back to soju.
	direct string
	// waiting is the row that the line waited in until now.
	waiting  int64
	released bool
	missed   bool
	members  *membership
}

type membership struct {
	channel string
	change  domain.NickChange
}

type incomingBurst struct {
	ops      []operation
	drafts   []history.Draft
	outbound []delivery
	members  []memberNotice
}

type memberNotice struct {
	after int
	event domain.MembersChanged
}

func (b *incomingBurst) reset() {
	clear(b.ops)
	b.ops = b.ops[:0]
	clear(b.drafts)
	clear(b.outbound)
	clear(b.members)
	b.drafts, b.outbound, b.members = b.drafts[:0], b.outbound[:0], b.members[:0]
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
	var pending incomingBurst
	timer := time.NewTimer(burstDelay)
	timer.Stop()
	defer timer.Stop()
	var due <-chan time.Time
	var last time.Time
	flush := func() {
		if len(pending.drafts) == 0 {
			return
		}
		due = nil
		b.storeIncoming(incoming, pending)
		pending.reset()
	}
	receive := func(op operation) {
		if b.holdsBack(op) {
			return
		}
		if op.run != nil {
			flush()
			switch {
			case op.finish:
				op.run(incoming)
			case ctx.Err() == nil:
				op.run(ctx)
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
			if op.members != nil {
				if op.members.change == (domain.NickChange{}) && running.session != nil && running.session.MembersListed(op.members.channel) {
					b.backInSoju(incoming, running)
				}
				buffer, cached := running.buffers[domain.Fold(op.members.channel)]
				if !cached {
					return
				}
				changed := domain.MembersChanged{Buffer: buffer, NickChange: op.members.change}
				if len(pending.drafts) == 0 {
					b.hub.Publish(changed)
				} else {
					pending.members = append(pending.members, memberNotice{after: len(pending.drafts), event: changed})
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
			if !forgotten && op.line.OpenOnly {
				var open bool
				open, err = b.queryOpen(incoming, running, op.line.Target)
				forgotten = err == nil && !open
			}
			if !forgotten && err == nil {
				draft, err = b.draft(incoming, running, *op.line, op.direct, 0, flush)
				draft.Direct, draft.Waiting = op.direct != "", op.waiting
			}
			switch {
			case forgotten:
				op.line.Settle(true)
			case err != nil:
				op.line.Settle(false)
				running.live.prepare(op.line).finish(err)
				b.ingestStats.failures.Add(1)
				b.log.Error().Err(err).Msg("could not prepare an incoming line")
			case op.line.Repeated && op.line.Self && b.confirmSaved(incoming, draft, flush):
				op.line.Settle(true)
				running.live.prepare(op.line).finish(nil)
			case b.logging.Skips(op.network, draft.Buffer, draft.Kind):
				// IRC clients still need the line to keep up with the
				// channel. The stored lines before it go out first.
				flush()
				b.hub.Publish(domain.ActivityUnlogged{Message: unlogged(draft)})
				op.line.Settle(true)
			default:
				pending.drafts = append(pending.drafts, draft)
				pending.ops = append(pending.ops, op)
				if b.options.Autobrr {
					pending.outbound = append(pending.outbound, running.live.prepare(op.line))
				}
			}
		}
		now := time.Now()
		quiet := len(b.ops) == 0 && now.Sub(last) >= 2*burstDelay
		last = now
		if len(pending.drafts) >= burstLimit || quiet {
			flush()
		} else if len(pending.drafts) > 0 && due == nil {
			timer.Reset(burstDelay)
			due = timer.C
		}
	}
	b.intake = intake{receive: receive, flush: flush}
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
	b.eachCatchUp((*catchUp).close)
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
	b.eachCatchUp((*catchUp).stop)
	if incoming.Err() != nil {
		return fmt.Errorf("could not finish saving incoming messages before shutdown: %w", context.DeadlineExceeded)
	}
	return nil
}

// confirmSaved takes a line of our own that soju repeats as the answer to a
// message that was saved without one before the connection dropped.
func (b *Bouncer) confirmSaved(ctx context.Context, draft history.Draft, flush func()) bool {
	id, err := b.reader.Unconfirmed(ctx, draft)
	if err == nil {
		flush()
		err = b.confirm(ctx, id, draft.Time, draft.MsgID)
	}
	if err != nil && !errors.Is(err, history.ErrNotFound) {
		b.log.Error().Err(err).Msg("could not match a line of our own with a saved message")
	}
	return err == nil
}

func (b *Bouncer) storeIncoming(ctx context.Context, burst incomingBurst) {
	started := time.Now()
	stored, err := b.store.Append(ctx, burst.drafts...)
	longest(time.Since(started), &b.ingestStats.longestWrite)
	if len(burst.drafts) > 1 && errors.Is(err, history.ErrAppendRolledBack) && ctx.Err() == nil {
		for i := range burst.drafts {
			single := burst.only(i)
			if !b.holdsAfterAll(single.ops[0]) {
				b.storeIncoming(ctx, single)
				continue
			}
			for _, notice := range single.members {
				b.hub.Publish(notice.event)
			}
		}
		return
	}
	for _, op := range burst.ops {
		op.line.Settle(err == nil)
	}
	members := burst.members
	for i := range burst.drafts {
		if err == nil {
			b.hub.Publish(domain.MessageAppended{Message: stored[i]})
		}
		for len(members) > 0 && members[0].after == i+1 {
			b.hub.Publish(members[0].event)
			members = members[1:]
		}
	}
	for _, event := range burst.outbound {
		event.finish(err)
	}
	if err == nil {
		return
	}
	b.ingestStats.failures.Add(int64(len(burst.drafts)))
	b.log.Error().Err(err).Int("lines", len(burst.drafts)).Msg("could not store incoming lines")
}

func (b *incomingBurst) only(index int) incomingBurst {
	single := incomingBurst{drafts: b.drafts[index : index+1], ops: b.ops[index : index+1]}
	if len(b.outbound) > 0 {
		single.outbound = b.outbound[index : index+1]
	}
	for _, notice := range b.members {
		if notice.after == index+1 {
			single.members = append(single.members, memberNotice{after: 1, event: notice.event})
		}
	}
	return single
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
	draft, err := b.draft(ctx, running, line, "", replyTo, nil)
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

func (b *Bouncer) draft(ctx context.Context, running *network, line ircconn.Line, ownNick string, replyTo domain.MessageID, flush func()) (history.Draft, error) {
	bufferID, name, kind, err := b.bufferFor(ctx, running, line.Target, flush)
	if err != nil {
		return history.Draft{}, err
	}
	b.mu.RLock()
	ownNick = cmp.Or(ownNick, running.status.Nick)
	b.mu.RUnlock()
	relayed := b.relayed(ctx, bufferID, name, line, flush)
	said := line
	said.Text = line.Text[relayed.Cut:]
	if line.Aside != "" {
		said.Text = strings.TrimPrefix(said.Text, line.Aside+": ")
	}
	reply := replyTarget(said, kind, replyTo)
	switch {
	case line.Aside != "":
		reply.Lead = 0
	case reply.Lead > 0:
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
		Refused:     line.Refused,
		MsgID:       line.MsgID,
		Highlight:   !line.Self && !line.Quiet && line.Kind.Conversational() && (kind == domain.BufferQuery || line.Command == "INVITE" || b.pings(said.Text, ownNick)) && !sameNick(relayed.Speaker, ownNick),
		Reply:       reply,
		Speaker:     relayed.Speaker,
		Cut:         relayed.Cut,
		Origin:      domain.Origin{User: line.User, Account: line.Account, Command: line.Command, ReplyTo: line.ReplyTo, Aside: line.Aside, Realname: line.Realname},

		AudienceUnknown: line.AudienceUnknown,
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
