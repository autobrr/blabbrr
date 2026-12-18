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
	MsgID   string
	Time    domain.UnixMilli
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
}

// History returns stored lines of a conversation, oldest first, reading
// live rows and sealed blocks alike. A conversation blabbrr never saw has no
// lines.
func (b *Bouncer) History(ctx context.Context, network domain.NetworkID, query HistoryQuery) ([]domain.Message, error) {
	limit := min(max(query.Limit, 1), HistoryLimit)
	buffer, err := b.reader.BufferNamed(ctx, network, query.Target)
	if errors.Is(err, history.ErrNotFound) {
		return []domain.Message{}, nil
	}
	if err != nil {
		return nil, err
	}
	from, err := b.split(ctx, buffer.ID, query.From)
	if err != nil {
		return nil, err
	}
	pick := func(after, before domain.MessageID, limit int, nearBefore bool) ([]domain.Message, error) {
		return b.reader.Range(ctx, buffer.ID, after, before, limit, nearBefore, query.Everything)
	}
	switch query.Kind {
	case HistoryLatest:
		after := domain.MessageID(0)
		if !query.From.open() {
			after = from.after
		}
		return pick(after, 0, limit, true)
	case HistoryBefore:
		return pick(0, from.before, limit, true)
	case HistoryAfter:
		return pick(from.after, 0, limit, false)
	case HistoryAround:
		earlier, err := pick(0, from.split+1, (limit+1)/2, true)
		if err != nil || len(earlier) == limit {
			return earlier, err
		}
		later, err := pick(from.split, 0, limit-len(earlier), false)
		return append(earlier, later...), err
	case HistoryBetween:
		to, err := b.split(ctx, buffer.ID, query.To)
		if err != nil {
			return nil, err
		}
		if from.split <= to.split {
			return pick(from.after, to.before, limit, false)
		}
		return pick(to.after, from.before, limit, true)
	}
	return nil, fmt.Errorf("%w: unknown history request", ErrInvalid)
}

// point is where a bound falls among the stored lines. Lines before it have
// IDs below before, lines after it IDs above after. split is the last line
// on or before the bound, which AROUND counts as its middle.
type point struct {
	before, after, split domain.MessageID
}

func (b *Bouncer) split(ctx context.Context, buffer domain.BufferID, bound HistoryBound) (point, error) {
	switch {
	case bound.MsgID != "":
		id, err := b.reader.ByMsgID(ctx, buffer, bound.MsgID)
		if errors.Is(err, history.ErrNotFound) {
			return point{}, fmt.Errorf("%w: %s", ErrUnknownMessage, bound.MsgID)
		}
		return point{before: id, after: id, split: id}, err
	case bound.Message != 0:
		message, err := b.reader.Message(ctx, bound.Message)
		if errors.Is(err, history.ErrNotFound) || (err == nil && message.Buffer != buffer) {
			return point{}, fmt.Errorf("%w: %d", ErrUnknownMessage, bound.Message)
		}
		return point{before: bound.Message, after: bound.Message, split: bound.Message}, err
	case bound.Time != 0:
		earlier, err := b.reader.LastBefore(ctx, buffer, bound.Time)
		if err != nil {
			return point{}, err
		}
		through, err := b.reader.LastBefore(ctx, buffer, bound.Time+1)
		return point{before: earlier + 1, after: through, split: earlier}, err
	}
	return point{}, nil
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
// pending notification for those lines is dropped. It never moves the
// marker back and returns the marker afterwards.
func (b *Bouncer) MarkReadUntil(ctx context.Context, network domain.NetworkID, target string, t domain.UnixMilli) (domain.UnixMilli, error) {
	buffer, err := b.reader.BufferNamed(ctx, network, target)
	if errors.Is(err, history.ErrNotFound) {
		return 0, fmt.Errorf("%w: %s", ErrUnknownTarget, target)
	}
	if err != nil {
		return 0, err
	}
	through, err := b.reader.LastBefore(ctx, buffer.ID, t+1)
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
