package ircconn

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	ErrLocalCommand = errors.New("ircconn: the bouncer answers this command itself")
	ErrConversation = errors.New("ircconn: send messages with Say")
)

// Commands that belong to the downstream connection or the upstream session
// as a whole. Forwarding them would sign the upstream in again or end it.
var localCommands = map[string]bool{"CAP": true, "PASS": true, "USER": true, "AUTHENTICATE": true, "QUIT": true, "PONG": true}

// Echoes of these commands change what blabbrr knows about the network, so a
// labeled answer still goes through the ordinary handlers instead of only to
// the client that asked.
var sharedCommands = map[string]bool{
	"JOIN": true, "PART": true, "KICK": true, "MODE": true, "TOPIC": true, "NICK": true, "QUIT": true,
	"INVITE": true, "AWAY": true, "CHGHOST": true, "ACCOUNT": true, "SETNAME": true,
}

// These answers only update what blabbrr knows, such as modes, topics and
// members, and never make a chat line. A labeled answer still feeds them to
// the ordinary handlers.
var stateNumerics = map[string]bool{
	"315": true, "324": true, "331": true, "332": true, "333": true, "352": true, "353": true, "354": true, "366": true,
}

// A replyShape says which numerics answer a command when the server cannot
// label its replies. With subject set, a numeric must also name one of the
// command's parameters.
type replyShape struct {
	codes   []string
	subject bool
}

var replyShapes = map[string]replyShape{
	"WHO":      {codes: []string{"352", "354", "315"}, subject: true},
	"WHOIS":    {codes: []string{"276", "301", "307", "311", "312", "313", "317", "318", "319", "320", "330", "335", "338", "378", "379", "671"}, subject: true},
	"WHOWAS":   {codes: []string{"312", "314", "330", "338", "369"}, subject: true},
	"MODE":     {codes: []string{"221", "324", "329", "346", "347", "348", "349", "367", "368", "728", "729"}, subject: true},
	"TOPIC":    {codes: []string{"331", "332", "333"}, subject: true},
	"NAMES":    {codes: []string{"353", "366"}, subject: true},
	"INVITE":   {codes: []string{"336", "337", "341"}, subject: true},
	"LIST":     {codes: []string{"321", "322", "323"}},
	"KICK":     {},
	"AWAY":     {codes: []string{"305", "306"}},
	"ISON":     {codes: []string{"303"}},
	"USERHOST": {codes: []string{"302"}},
	"MOTD":     {codes: []string{"372", "375", "376", "422"}},
	"LUSERS":   {codes: []string{"251", "252", "253", "254", "255", "265", "266"}},
	"VERSION":  {codes: []string{"351", "005"}},
	"TIME":     {codes: []string{"391"}},
	"ADMIN":    {codes: []string{"256", "257", "258", "259"}},
	"INFO":     {codes: []string{"371", "374"}},
	"LINKS":    {codes: []string{"364", "365"}},
}

// An Answer is one upstream message that answers a downstream request,
// without the tags that only mattered on the upstream connection.
type Answer struct {
	Tags    map[string]string
	Source  string
	Command string
	Params  []string
}

// ParseCommand reads the command, in upper case, and the parameters of a raw
// line.
func ParseCommand(line string) (string, []string, error) {
	message, err := ircmsg.ParseLine(line)
	if err != nil {
		return "", nil, ErrEmpty
	}
	return strings.ToUpper(message.Command), message.Params, nil
}

// lineLimit is the line length ircevent uses when none is set, as here. The
// connection's own copy changes while it connects, so it is not read.
const lineLimit = 512

type relay struct {
	command  string
	shape    replyShape
	known    bool
	subjects []string
	// token is the WHOX query token. A 354 reply with the token field names
	// the request by it alone.
	token    string
	unnamed  bool
	pong     string
	fence    string
	labeled  bool
	reply    func(Answer)
	done     chan struct{}
	timer    *time.Timer
	finished bool
	// turn is set while the relay holds the session's single slot for
	// unlabeled requests.
	turn bool
}

// Passthrough sends a raw line from a downstream IRC client upstream and
// passes each upstream message that answers it to reply. The returned channel
// closes once the answer is complete, the wait runs out or the connection
// drops.
//
// A server with labeled-response labels the answer. Otherwise the session
// sends a PING after the line and takes the numerics that fit the command
// until the PONG comes back. Such requests go out one at a time, so the next
// waits for the PONG of the one before and cannot take its numerics.
//
// Answers are copies: blabbrr's own requests still see them, answers about
// modes, topics and members still update what blabbrr knows, and only the
// chat lines they would have made are left out. Echoes that change shared
// state, such as a TOPIC or MODE, reach blabbrr as usual and are not passed
// to reply.
//
// reply runs on the connection's reader and must not block.
func (s *Session) Passthrough(ctx context.Context, line string, reply func(Answer)) (<-chan struct{}, error) {
	if strings.TrimSpace(line) == "" || strings.ContainsAny(line, "\r\n\x00") {
		return nil, ErrEmpty
	}
	message, err := ircmsg.ParseLineStrict(line, true, lineLimit)
	if errors.Is(err, ircmsg.ErrorBodyTooLong) || errors.Is(err, ircmsg.ErrorTagsTooLong) {
		return nil, ErrTooLong
	}
	if err != nil {
		return nil, ErrEmpty
	}
	message.Command = strings.ToUpper(message.Command)
	switch {
	case localCommands[message.Command]:
		return nil, fmt.Errorf("%w: %s", ErrLocalCommand, message.Command)
	case message.Command == "PRIVMSG" || message.Command == "NOTICE":
		return nil, ErrConversation
	case message.Command == "OPER" || IsOperatorLine(line):
		return nil, ErrOperatorPrompt
	}
	if !s.online() {
		return nil, ErrOffline
	}
	pending := newRelay(message, reply)
	if !s.negotiated(labelCap) {
		if err := s.awaitTurn(ctx, pending); err != nil {
			return nil, err
		}
	}
	if err := s.limiter.Wait(ctx); err != nil {
		s.finishRelay(pending)
		return nil, fmt.Errorf("wait for send slot: %w", err)
	}
	var tags map[string]string
	if s.negotiated(tagsCap) {
		tags = message.ClientOnlyTags()
	}
	s.mu.Lock()
	s.relays = append(s.relays, pending)
	s.mu.Unlock()
	err = s.conn.SendWithLabel(func(answer *ircevent.Batch) { s.onRelayLabeled(pending, answer) }, tags, message.Command, message.Params...)
	if errors.Is(err, ircevent.CapabilityNotNegotiated) {
		// The connection lost labeled-response after the check above. The
		// relay takes nothing until sendFenced marks it unlabeled.
		err = s.awaitTurn(ctx, pending)
		if err == nil {
			err = s.sendFenced(ctx, pending, tags, message)
		}
	}
	if err != nil {
		s.finishRelay(pending)
		return nil, fmt.Errorf("%w: %w", ErrOffline, err)
	}
	s.mu.Lock()
	if !pending.finished {
		pending.timer = time.AfterFunc(4*s.timing.AnswerWait, func() { s.finishRelay(pending) })
	}
	s.mu.Unlock()
	return pending.done, nil
}

func newRelay(message ircmsg.Message, reply func(Answer)) *relay {
	shape, known := replyShapes[message.Command]
	pending := &relay{command: message.Command, shape: shape, known: known, labeled: true, reply: reply, done: make(chan struct{})}
	for index, param := range message.Params {
		// WHOX names its token after the comma in the field list. A reply
		// without the channel field names the request only by the token.
		if fields, token, whox := strings.Cut(param, ","); message.Command == "WHO" && index == 1 && whox {
			if strings.Contains(fields, "t") {
				pending.token = token
			}
			continue
		}
		if param == "" || strings.ContainsAny(param, "*?,") {
			continue
		}
		pending.subjects = append(pending.subjects, domain.Fold(param))
	}
	pending.unnamed = message.Command == "WHO" && len(message.Params) > 1 && strings.Contains(message.Params[1], "%") && pending.token == ""
	if message.Command == "PING" && len(message.Params) > 0 {
		pending.pong = message.Params[len(message.Params)-1]
	}
	return pending
}

// awaitTurn waits until no other unlabeled request is waiting for its
// answer. The relay keeps the turn until it finishes.
func (s *Session) awaitTurn(ctx context.Context, pending *relay) error {
	s.mu.Lock()
	held := pending.turn
	s.mu.Unlock()
	if held {
		return nil
	}
	select {
	case s.unlabeled <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("wait for earlier raw commands: %w", ctx.Err())
	case <-pending.done:
		return ErrOffline
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pending.finished {
		<-s.unlabeled
		return ErrOffline
	}
	pending.turn = true
	return nil
}

func (s *Session) sendFenced(ctx context.Context, pending *relay, tags map[string]string, message ircmsg.Message) error {
	s.mu.Lock()
	pending.labeled = false
	if pending.pong == "" {
		pending.fence = "blabbrr-" + rand.Text()
	}
	s.mu.Unlock()
	if err := s.conn.SendWithTags(tags, message.Command, message.Params...); err != nil {
		return err
	}
	if pending.fence == "" {
		return nil
	}
	if err := s.limiter.Wait(ctx); err != nil {
		return err
	}
	return s.conn.Send("PING", pending.fence)
}

func (s *Session) finishRelay(pending *relay) {
	s.mu.Lock()
	s.finishRelayLocked(pending)
	s.mu.Unlock()
}

func (s *Session) finishRelayLocked(pending *relay) {
	if pending.finished {
		return
	}
	pending.finished = true
	if pending.timer != nil {
		pending.timer.Stop()
	}
	if pending.turn {
		pending.turn = false
		<-s.unlabeled
	}
	s.relays = slices.DeleteFunc(s.relays, func(each *relay) bool { return each == pending })
	close(pending.done)
}

func (s *Session) dropRelaysLocked() {
	for _, pending := range slices.Clone(s.relays) {
		s.finishRelayLocked(pending)
	}
}

// takes reports whether this answer belongs to the relay and whether it ends it.
func (r *relay) takes(message ircmsg.Message) (mine, last bool) {
	if r.labeled || message.HasTag("label") || message.HasTag("batch") {
		return false, false
	}
	switch message.Command {
	case "PONG":
		token := ""
		if len(message.Params) > 0 {
			token = message.Params[len(message.Params)-1]
		}
		switch {
		case r.pong != "" && token == r.pong:
			return true, true
		case r.fence != "" && token == r.fence:
			return false, true
		}
		return false, false
	case "FAIL", "WARN", "NOTE":
		return len(message.Params) > 0 && strings.EqualFold(message.Params[0], r.command), false
	}
	if !numeric(message) || len(message.Params) == 0 {
		return false, false
	}
	if refuses(message) || message.Command == "263" {
		return r.refers(message, true), false
	}
	if !r.known {
		return true, false
	}
	if !slices.Contains(r.shape.codes, message.Command) {
		return false, false
	}
	// The token comes first in a WHOX reply, and another query's token
	// means another query's reply, even for the same channel.
	if message.Command == "354" && r.token != "" {
		return len(message.Params) > 1 && message.Params[1] == r.token, false
	}
	return !r.shape.subject || len(r.subjects) == 0 || r.refers(message, false), false
}

func (r *relay) refers(message ircmsg.Message, byCommand bool) bool {
	params := message.Params[1:]
	if byCommand && len(params) > 0 && strings.EqualFold(params[0], r.command) {
		return true
	}
	return slices.ContainsFunc(params, func(param string) bool {
		return slices.Contains(r.subjects, domain.Fold(param)) || slices.Contains(r.subjects, param)
	})
}

// relayWants reports whether an unlabeled downstream request will take this
// answer, so the handlers that would show it in the chat can leave it alone.
func (s *Session) relayWants(message ircmsg.Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.relays, func(pending *relay) bool {
		mine, _ := pending.takes(message)
		return mine
	})
}

// relayAnswer hands an unlabeled answer to the oldest downstream request it
// fits. Requests go out in order, so the first one that still waits owns it.
func (s *Session) relayAnswer(message ircmsg.Message) bool {
	s.mu.Lock()
	for _, pending := range s.relays {
		mine, last := pending.takes(message)
		if !mine && !last {
			continue
		}
		s.mu.Unlock()
		if mine {
			pending.reply(answerOf(message))
		}
		if last {
			s.finishRelay(pending)
		}
		return mine || last
	}
	s.mu.Unlock()
	return false
}

func (s *Session) onRelayLabeled(pending *relay, answer *ircevent.Batch) {
	defer s.finishRelay(pending)
	if answer == nil {
		return
	}
	items := []*ircevent.Batch{answer}
	if answer.Command == "BATCH" {
		items = answer.Items
	}
	for _, item := range items {
		switch {
		case item.Command == "BATCH":
			for message := range flattened(item) {
				pending.reply(answerOf(message))
			}
		case item.Command == "ACK":
		case sharedCommands[item.Command]:
			shared := private(item.Message)
			s.conn.HandleMessage(shared)
			s.operatorReply(shared)
		default:
			if stateNumerics[item.Command] {
				s.conn.HandleMessage(private(item.Message))
			}
			pending.reply(answerOf(item.Message))
		}
	}
}

func answerOf(message ircmsg.Message) Answer {
	copied := private(message)
	return Answer{Tags: copied.AllTags(), Source: copied.Source, Command: copied.Command, Params: copied.Params}
}

// private drops the tags that only make sense on the upstream connection.
// The copy keeps other handlers from seeing the change.
func private(message ircmsg.Message) ircmsg.Message {
	tags := message.AllTags()
	delete(tags, "label")
	delete(tags, "batch")
	return ircmsg.MakeMessage(tags, message.Source, message.Command, slices.Clone(message.Params)...)
}
