package bouncer

import (
	"context"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

// HistoryLimit is the most lines one history request returns.
const HistoryLimit = 200

// ErrUnknownMessage reports a history bound that names no message of the
// conversation.
var ErrUnknownMessage = errors.New("bouncer: no such message")

// ErrUnknownTarget reports a conversation blabbrr has no buffer for.
var ErrUnknownTarget = errors.New("bouncer: no such conversation")

// HistoryKind says which lines a history request wants, as the IRCv3
// CHATHISTORY subcommands do.
type HistoryKind int

const (
	// HistoryLatest returns the newest lines, after From when it is set.
	HistoryLatest HistoryKind = iota
	// HistoryBefore returns the lines just before From.
	HistoryBefore
	// HistoryAfter returns the lines just after From.
	HistoryAfter
	// HistoryAround returns the lines on both sides of From, including the
	// line From names.
	HistoryAround
	// HistoryBetween returns the lines between From and To, nearest From.
	HistoryBetween
)

// HistoryBound is one end of a history request. It names a stored message,
// a message by its IRC msgid, or a moment. The zero bound is open.
type HistoryBound struct {
	Message domain.MessageID
	// MsgID is an IRC msgid. When Message is set too, MsgID is the one
	// blabbrr made up for that line, which counts only when no line carries
	// MsgID as its own and the line arrived without one.
	MsgID string
	Time  domain.UnixMilli
	// Timed makes Time the bound, so the epoch counts as a moment.
	Timed bool
}

func (h HistoryBound) open() bool { return h == HistoryBound{} }

// HistoryQuery asks for stored lines of one conversation on one network.
type HistoryQuery struct {
	Kind   HistoryKind
	Target string
	From   HistoryBound
	To     HistoryBound
	Limit  int
	// Everything includes joins, parts and the other events besides
	// conversation lines.
	Everything bool
	// Since keeps only the lines stored after this ID, which need not still
	// exist. It is for blabbrr's own cursors, such as a read marker whose
	// line has expired.
	Since domain.MessageID
}

// HistoryPage is what a history request found: the conversation as blabbrr
// stores it and its lines, oldest first. A conversation blabbrr never saw
// has a zero Buffer and no lines.
type HistoryPage struct {
	Buffer   domain.Buffer
	Messages []domain.Message
}

// History returns stored lines of a conversation, reading live rows and
// sealed blocks alike. A moment bound compares the time each line was sent,
// a message bound the order lines were stored in. BEFORE, AFTER and BETWEEN
// leave out lines sent at the moment itself.
func (b *Bouncer) History(ctx context.Context, network domain.NetworkID, query HistoryQuery) (HistoryPage, error) {
	limit := min(max(query.Limit, 1), HistoryLimit)
	buffer, err := b.reader.BufferNamed(ctx, network, query.Target)
	if errors.Is(err, history.ErrNotFound) {
		return HistoryPage{Messages: []domain.Message{}}, nil
	}
	if err != nil {
		return HistoryPage{}, err
	}
	from, err := b.locate(ctx, buffer.ID, query.From)
	if err != nil {
		return HistoryPage{}, err
	}
	page := HistoryPage{Buffer: buffer}
	pick := func(span history.Span, limit int, nearBefore bool) ([]domain.Message, error) {
		return b.reader.Range(ctx, buffer.ID, span, limit, nearBefore, query.Everything)
	}
	base := history.Span{After: query.Since}
	switch query.Kind {
	case HistoryLatest:
		span := base
		if !query.From.open() {
			span = from.after(span)
		}
		page.Messages, err = pick(span, limit, true)
	case HistoryBefore:
		page.Messages, err = pick(from.before(base), limit, true)
	case HistoryAfter:
		page.Messages, err = pick(from.after(base), limit, false)
	case HistoryAround:
		var earlier, later []domain.Message
		earlier, err = pick(from.through(base), (limit+1)/2, true)
		if err == nil && len(earlier) < limit {
			later, err = pick(from.past(base), limit-len(earlier), false)
		}
		earlier = append(earlier, later...)
		page.Messages = earlier
	case HistoryBetween:
		var to point
		to, err = b.locate(ctx, buffer.ID, query.To)
		switch {
		case err != nil:
		case from.precedes(to):
			page.Messages, err = pick(to.before(from.after(base)), limit, false)
		default:
			page.Messages, err = pick(from.before(to.after(base)), limit, true)
		}
	default:
		return HistoryPage{}, fmt.Errorf("%w: unknown history request", ErrInvalid)
	}
	if err != nil {
		return HistoryPage{}, err
	}
	return page, nil
}

// point is where a bound falls: a stored line, or a moment when moment is
// set. at is when the line was sent, or the moment.
type point struct {
	id     domain.MessageID
	at     domain.UnixMilli
	moment bool
}

// after narrows a span to what comes after the point.
func (p point) after(span history.Span) history.Span {
	if p.moment {
		if !span.HasSince || p.at > span.Since {
			span.Since, span.HasSince = p.at, true
		}
		return span
	}
	span.After = max(span.After, p.id)
	return span
}

// before narrows a span to what comes before the point.
func (p point) before(span history.Span) history.Span {
	if p.moment {
		if !span.HasUntil || p.at < span.Until {
			span.Until, span.HasUntil = p.at, true
		}
		return span
	}
	if span.Before == 0 || p.id < span.Before {
		span.Before = p.id
	}
	return span
}

// through narrows a span to the earlier half of AROUND: the line the point
// names and what comes before it, or what was sent before the moment.
func (p point) through(span history.Span) history.Span {
	if p.moment {
		return p.before(span)
	}
	return point{id: p.id + 1}.before(span)
}

// past narrows a span to the later half of AROUND, which through leaves out.
func (p point) past(span history.Span) history.Span {
	if p.moment {
		return point{at: p.at - 1, moment: true}.after(span)
	}
	return p.after(span)
}

// precedes reports whether p comes no later than q. Two lines compare by
// the order they were stored in, anything else by time.
func (p point) precedes(q point) bool {
	if !p.moment && !q.moment {
		return p.id <= q.id
	}
	return p.at <= q.at
}

func (b *Bouncer) locate(ctx context.Context, buffer domain.BufferID, bound HistoryBound) (point, error) {
	switch {
	case bound.MsgID != "":
		id, err := b.reader.ByMsgID(ctx, buffer, bound.MsgID)
		switch {
		case errors.Is(err, history.ErrNotFound) && bound.Message != 0:
			return b.locateLine(ctx, buffer, bound.Message, true)
		case errors.Is(err, history.ErrNotFound):
			return point{}, fmt.Errorf("%w: %s", ErrUnknownMessage, bound.MsgID)
		case err != nil:
			return point{}, err
		}
		return b.locateLine(ctx, buffer, id, false)
	case bound.Message != 0:
		return b.locateLine(ctx, buffer, bound.Message, false)
	case bound.Timed:
		return point{at: bound.Time, moment: true}, nil
	}
	return point{}, nil
}

// locateLine finds a stored line of the buffer. A line named by a msgid
// blabbrr made up must have arrived without one.
func (b *Bouncer) locateLine(ctx context.Context, buffer domain.BufferID, id domain.MessageID, generated bool) (point, error) {
	message, err := b.reader.Message(ctx, id)
	switch {
	case errors.Is(err, history.ErrNotFound):
	case err != nil:
		return point{}, err
	case message.Buffer == buffer && (!generated || message.MsgID == ""):
		return point{id: id, at: message.Time}, nil
	}
	return point{}, fmt.Errorf("%w: %d", ErrUnknownMessage, id)
}

// HistoryTarget is a conversation and when its newest line was sent.
type HistoryTarget struct {
	Name   string
	Latest domain.UnixMilli
}

// HistoryTargets returns the conversations of a network whose newest line
// was sent strictly between from and to, oldest first. When from is later
// than to it keeps the conversations nearest from.
func (b *Bouncer) HistoryTargets(ctx context.Context, network domain.NetworkID, from, to domain.UnixMilli, limit int) ([]HistoryTarget, error) {
	active, err := b.reader.Active(ctx, network, from, to, min(max(limit, 1), HistoryLimit), from > to)
	if err != nil {
		return nil, err
	}
	targets := make([]HistoryTarget, len(active))
	for i, conversation := range active {
		targets[i] = HistoryTarget{Name: conversation.Name, Latest: conversation.Latest}
	}
	return targets, nil
}

// ReadMarker returns when the last line read in a conversation was sent,
// or zero when nothing there was read.
func (b *Bouncer) ReadMarker(ctx context.Context, network domain.NetworkID, target string) (domain.UnixMilli, error) {
	buffer, err := b.reader.BufferNamed(ctx, network, target)
	if errors.Is(err, history.ErrNotFound) {
		return 0, fmt.Errorf("%w: %s", ErrUnknownTarget, target)
	}
	if err != nil {
		return 0, err
	}
	return b.MessageTime(ctx, buffer.ReadUpTo)
}

// MarkReadUntil marks a conversation read through the lines sent at or
// before t, as the web client does, so unread counts clear everywhere and a
// pending notification for those lines is dropped. The marker is a line, so
// it stops short of an unread line sent after t that was stored before one
// sent earlier. It never moves the marker back and returns the marker
// afterwards.
func (b *Bouncer) MarkReadUntil(ctx context.Context, network domain.NetworkID, target string, t domain.UnixMilli) (domain.UnixMilli, error) {
	buffer, err := b.reader.BufferNamed(ctx, network, target)
	if errors.Is(err, history.ErrNotFound) {
		return 0, fmt.Errorf("%w: %s", ErrUnknownTarget, target)
	}
	if err != nil {
		return 0, err
	}
	through, err := b.reader.ReadThrough(ctx, buffer.ID, buffer.ReadUpTo, t)
	if err != nil {
		return 0, err
	}
	upTo := buffer.ReadUpTo
	if through > upTo {
		state, err := b.SetRead(ctx, buffer.ID, domain.ReadChange{UpTo: through})
		if err != nil {
			return 0, err
		}
		upTo = state.ReadUpTo
	}
	return b.MessageTime(ctx, upTo)
}

// MessageTime returns when a stored line was sent, or zero for no line.
func (b *Bouncer) MessageTime(ctx context.Context, id domain.MessageID) (domain.UnixMilli, error) {
	if id <= 0 {
		return 0, nil
	}
	t, err := b.reader.MessageTime(ctx, id)
	if errors.Is(err, history.ErrNotFound) {
		return 0, nil
	}
	return t, err
}
