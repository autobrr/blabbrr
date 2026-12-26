package ircserver

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
)

// historyParams is how many parameters each CHATHISTORY subcommand takes,
// the subcommand included. The limit always comes last.
var historyParams = map[string]int{"LATEST": 4, "BEFORE": 4, "AFTER": 4, "AROUND": 4, "BETWEEN": 5, "TARGETS": 4}

var historyKinds = map[string]bouncer.HistoryKind{
	"LATEST": bouncer.HistoryLatest, "BEFORE": bouncer.HistoryBefore, "AFTER": bouncer.HistoryAfter,
	"AROUND": bouncer.HistoryAround, "BETWEEN": bouncer.HistoryBetween,
}

// history answers CHATHISTORY from the stored lines, as draft/chathistory
// describes.
func (a *attached) history(params []string, out *response) {
	if len(params) == 0 {
		out.fail("CHATHISTORY", "INVALID_PARAMS", "*", "Missing subcommand")
		return
	}
	sub := strings.ToUpper(params[0])
	need, known := historyParams[sub]
	switch {
	case !known:
		out.fail("CHATHISTORY", "INVALID_PARAMS", params[0], "Unknown subcommand")
		return
	case len(params) < need:
		out.fail("CHATHISTORY", "INVALID_PARAMS", sub, "Missing parameters")
		return
	}
	limit, err := strconv.Atoi(params[need-1])
	if err != nil || limit <= 0 {
		out.fail("CHATHISTORY", "INVALID_PARAMS", sub, params[need-1], "Invalid limit")
		return
	}
	limit = min(limit, bouncer.HistoryLimit)
	if sub == "TARGETS" {
		a.targets(params[1], params[2], limit, out)
		return
	}
	target := params[1]
	query := bouncer.HistoryQuery{Kind: historyKinds[sub], Target: target, Limit: limit, Everything: a.c.has("draft/event-playback")}
	refs := params[2 : need-1]
	if sub == "LATEST" && refs[0] == "*" {
		refs = nil
	}
	for index, ref := range refs {
		bound, ok := parseRef(ref)
		if !ok {
			out.fail("CHATHISTORY", "INVALID_PARAMS", sub, ref, "Invalid message reference")
			return
		}
		if index == 0 {
			query.From = bound
		} else {
			query.To = bound
		}
	}
	page, err := a.chat.History(a.c.ctx, a.network.ID, query)
	switch {
	case errors.Is(err, bouncer.ErrUnknownMessage):
		out.fail("CHATHISTORY", "INVALID_MSGREFTOKEN", sub, target, "No such message")
		return
	case err != nil:
		a.c.log.Debug().Err(err).Msg("could not read history for an IRC client")
		out.fail("CHATHISTORY", "MESSAGE_ERROR", sub, target, "Could not read the history")
		return
	}
	// The batch names the conversation the way blabbrr stores it, whatever
	// case the client asked in.
	buffer := page.Buffer
	if buffer.Name == "" {
		buffer = domain.Buffer{Name: target, Kind: domain.BufferQuery}
		if domain.IsChannelName(target) {
			buffer.Kind = domain.BufferChannel
		}
	}
	lines := make([]ircmsg.Message, 0, len(page.Messages))
	for _, m := range page.Messages {
		if line, ok := a.render(m, buffer); ok {
			lines = append(lines, line)
		}
	}
	out.batch("chathistory", []string{buffer.Name}, lines)
}

// targets answers CHATHISTORY TARGETS with the conversations that had a
// line between two times.
func (a *attached) targets(fromRef, toRef string, limit int, out *response) {
	from, okFrom := parseRef(fromRef)
	to, okTo := parseRef(toRef)
	if !okFrom || !okTo || !from.Timed || !to.Timed {
		out.fail("CHATHISTORY", "INVALID_PARAMS", "TARGETS", "Give two timestamps")
		return
	}
	targets, err := a.chat.HistoryTargets(a.c.ctx, a.network.ID, from.Time, to.Time, limit)
	if err != nil {
		a.c.log.Debug().Err(err).Msg("could not list history targets for an IRC client")
		out.fail("CHATHISTORY", "MESSAGE_ERROR", "TARGETS", "*", "Could not read the history")
		return
	}
	lines := make([]ircmsg.Message, len(targets))
	for i, target := range targets {
		lines[i] = ircmsg.MakeMessage(nil, serverName, "CHATHISTORY", "TARGETS", target.Name, formatTime(target.Latest))
	}
	out.batch("draft/chathistory-targets", nil, lines)
}

// parseRef reads a message reference: timestamp= with an ISO 8601 time, or
// msgid=. A msgid shaped like the ones blabbrr makes up also carries the
// line it would name, which counts only when no stored line has that msgid.
func parseRef(ref string) (bouncer.HistoryBound, bool) {
	name, value, _ := strings.Cut(ref, "=")
	if value == "" {
		return bouncer.HistoryBound{}, false
	}
	switch strings.ToLower(name) {
	case "timestamp":
		at, err := parseTime(value)
		if err != nil {
			return bouncer.HistoryBound{}, false
		}
		return bouncer.HistoryBound{Time: at, Timed: true}, true
	case "msgid":
		bound := bouncer.HistoryBound{MsgID: value}
		bound.Message = madeUp(value)
		return bound, true
	}
	return bouncer.HistoryBound{}, false
}

func madeUp(msgid string) domain.MessageID {
	number, ok := strings.CutPrefix(msgid, msgidPrefix)
	if id, err := strconv.ParseInt(number, 10, 64); ok && err == nil && id > 0 {
		return domain.MessageID(id)
	}
	return 0
}

func parseTime(value string) (domain.UnixMilli, error) {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return 0, err
	}
	return domain.UnixMilli(at.UnixMilli()), nil
}

// markRead answers MARKREAD: with only a target it gives the read marker,
// or * for a conversation blabbrr has not seen yet, and with a timestamp it
// moves the marker on, as draft/read-marker describes.
// Moving it clears unread lines in every client and drops notifications
// still held for them.
func (a *attached) markRead(params []string, out *response) {
	if len(params) == 0 || params[0] == "" {
		out.fail("MARKREAD", "NEED_MORE_PARAMS", "Missing target")
		return
	}
	target := params[0]
	read := func() (domain.UnixMilli, error) { return a.chat.ReadMarker(a.c.ctx, a.network.ID, target) }
	if len(params) > 1 {
		stamp, ok := strings.CutPrefix(params[1], "timestamp=")
		wanted, err := parseTime(stamp)
		if !ok || err != nil {
			out.fail("MARKREAD", "INVALID_PARAMS", target, params[1], "Invalid timestamp")
			return
		}
		read = func() (domain.UnixMilli, error) { return a.chat.MarkReadUntil(a.c.ctx, a.network.ID, target, wanted) }
	}
	a.holdMarkers(target)
	at, err := read()
	if len(params) == 1 && errors.Is(err, bouncer.ErrUnknownTarget) {
		// A conversation that never had a line has nothing read yet.
		at, err = 0, nil
	}
	switch {
	case errors.Is(err, bouncer.ErrUnknownTarget):
		a.answerMarker(target, nil, out, func() { out.fail("MARKREAD", "INVALID_PARAMS", target, "No such conversation") })
	case err != nil:
		a.c.log.Debug().Err(err).Msg("could not read or move a read marker for an IRC client")
		a.answerMarker(target, nil, out, func() {
			out.fail("MARKREAD", "INTERNAL_ERROR", target, "Could not read or move the read marker")
		})
	default:
		a.answerMarker(target, &at, out, nil)
	}
}
