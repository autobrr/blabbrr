package ircconn

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var ErrRefused = errors.New("ircconn: the server refused the message")

type RefusedError struct {
	Target string
	Reason string
}

func (e RefusedError) Error() string {
	if e.Reason == "" {
		return ErrRefused.Error()
	}
	return ErrRefused.Error() + ": " + e.Reason
}

func (e RefusedError) Unwrap() error { return ErrRefused }

func (e RefusedError) Line() Line {
	return errorLine(e.Target, e.Reason)
}

func errorLine(target, text string) Line {
	line := Line{Kind: domain.KindError, Text: text, Time: time.Now()}
	if domain.IsChannelName(target) {
		line.Target = target
	} else {
		line.Text = target + ": " + text
	}
	return line
}

const (
	echoCap    = "echo-message"
	labelCap   = "labeled-response"
	batchCap   = "batch"
	tagsCap    = "message-tags"
	replyTag   = "+reply"
	draftReply = "+draft/reply"
	echoMemory = 2 * time.Minute
)

type receipt struct {
	// complaint is what the server said about a message it may have refused.
	complaint *Line
	echo      *ircmsg.Message
	refused   bool
	reason    string
	answered  bool
	// turnedDown is a refusal that names the target and not the message.
	turnedDown bool
}

type responseLabel struct {
	name    string
	batch   string
	refusal *ircmsg.Message
}

type awaited struct {
	own      *saving
	command  string
	target   string
	payload  string
	label    *responseLabel
	echoID   string
	selfCopy bool
	// labeled is set on a send whose answer carries a label. Until the server
	// took it with a bare ACK, an echo without the label can be another client's.
	labeled bool
	acked   bool
	// echoed is set once an echo without a label counted as the answer.
	echoed    bool
	unclaimed bool
	sent      time.Time
	waiting   bool
	hidden    bool
	private   bool
	result    chan receipt
	// heard gets the echo before the server's next line reaches the sink.
	heard func(ircmsg.Message)
	late  *receipt
	later func(receipt)
}

func (s *Session) negotiated(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps[name]
}

func (s *Session) expect(entry *awaited) *awaited {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expectLocked(entry)
	return entry
}

func (s *Session) expectLocked(entry *awaited) {
	entry.target, entry.sent, entry.waiting = domain.Fold(entry.target), time.Now(), true
	forgotten := entry.sent.Add(-echoMemory)
	// Only the finite set of sign-in messages survives ordinary echo expiry.
	// Disconnect clears them. Raw commands keep the normal two-minute window.
	s.awaited = slices.DeleteFunc(s.awaited, func(old *awaited) bool { return !old.private && old.sent.Before(forgotten) })
	s.awaited = append(s.awaited, entry)
}

func (s *Session) unexpect(entries ...*awaited) {
	s.mu.Lock()
	s.awaited = slices.DeleteFunc(s.awaited, func(old *awaited) bool { return slices.Contains(entries, old) })
	s.mu.Unlock()
}

func (s *Session) answer(entry *awaited, got receipt) bool {
	s.mu.Lock()
	waiting := entry.waiting
	entry.waiting = false
	if s.config.Receipts && got.echo != nil && entry.own != nil {
		entry.own.echoed = true
		s.receipts.said = utteranceOf(*got.echo)
		s.receipts.await(entry.own)
	}
	later := entry.later
	late := !waiting && entry.result != nil && (got.echo != nil || got.refused || got.turnedDown)
	if late {
		entry.late, entry.later = &got, nil
	}
	s.mu.Unlock()
	if late && later != nil {
		later(got)
	}
	if !waiting || entry.result == nil {
		return false
	}
	if got.echo != nil && entry.heard != nil {
		entry.heard(*got.echo)
	}
	select {
	case entry.result <- got:
	default:
	}
	return true
}

// answerLater passes on the answer that arrives after the send gave up on it.
func (s *Session) answerLater(entry *awaited, later func(receipt)) {
	s.mu.Lock()
	late := entry.late
	if late == nil {
		entry.later = later
	}
	s.mu.Unlock()
	if late != nil {
		later(*late)
	}
}

func (s *Session) claim(message ircmsg.Message) bool {
	if s.claimLabel(&ircevent.Batch{Message: message}) {
		return true
	}
	if len(message.Params) < 2 || !s.isSelf(message.Nick()) {
		return false
	}
	target, payload := domain.Fold(message.Params[0]), message.Params[1]
	s.mu.Lock()
	_, id := message.GetTag("msgid")
	index := s.claimedLocked(message.Command, target, payload, id)
	if index < 0 {
		for _, entry := range s.awaited {
			if entry.waiting && entry.result != nil && entry.target == target && entry.payload == payload {
				entry.unclaimed = true
			}
		}
		s.mu.Unlock()
		return false
	}
	entry := s.awaited[index]
	// A server can rewrite an echo. Hiding that possible answer must not
	// consume the exact match if the original command arrives later.
	if entry.private && entry.payload != payload && Plain(entry.payload) != Plain(payload) {
		entry.waiting = false
		s.mu.Unlock()
		s.hid(message)
		return true
	}
	entry.echoID, entry.echoed = id, !entry.selfCopy
	// A message to our own nick arrives both as a delivery and as an echo.
	// Both copies belong to this send, in either order.
	if entry.selfCopy {
		entry.selfCopy = false
	} else if entry.label == nil || entry.label.name == "" || id == "" {
		s.awaited = slices.Delete(s.awaited, index, index+1)
	}
	s.mu.Unlock()
	if entry.hidden {
		s.hid(message)
	}
	s.answer(entry, receipt{echo: &message, answered: true})
	return true
}

func (s *Session) hid(message ircmsg.Message) {
	if s.config.OnHidden != nil {
		s.config.OnHidden(message.Params[0], wordsOf(message.Params[len(message.Params)-1]), sentAt(message))
	}
}

func wordsOf(payload string) string {
	line := Line{Text: payload}
	if line.speech() {
		return line.Text
	}
	return Plain(payload)
}

func (s *Session) claimedLocked(command, target, payload, id string) int {
	plain := Plain(payload)
	recent := time.Now().Add(-echoMemory)
	pending, quiet, late, hidden := -1, -1, -1, -1
	for index, entry := range s.awaited {
		if entry.command != command || entry.target != target {
			continue
		}
		if entry.echoID != "" {
			if entry.echoID == id && entry.sent.After(recent) {
				return index
			}
			continue
		}
		if pending >= 0 || !s.takesEchoLocked(entry) {
			continue
		}
		if !entry.waiting && !entry.private && entry.sent.Before(recent) {
			continue
		}
		same := entry.payload == payload || Plain(entry.payload) == plain
		switch {
		case same && entry.waiting && entry.result != nil:
			// A later entry can already own this ID through its labeled echo.
			pending = index
		case same && entry.waiting && quiet < 0:
			quiet = index
		case same && !entry.waiting && late < 0:
			late = index
		case !same && entry.waiting && entry.hidden && hidden < 0 && entry.sent.After(recent):
			hidden = index
		}
	}
	for _, index := range []int{pending, quiet, late, hidden} {
		if index >= 0 {
			return index
		}
	}
	return -1
}

// takesEchoLocked reports whether an echo without a label can be the answer to
// a send. A server can stop with labels and not say so, so a send that waits
// takes one. When its labeled echo still comes, that one is shown as well.
func (s *Session) takesEchoLocked(entry *awaited) bool {
	if !entry.labeled {
		return true
	}
	return s.caps[echoCap] && (entry.waiting || entry.selfCopy || entry.acked || !s.caps[labelCap])
}

// refusesSpeech lists the errors that a server answers a message with.
var refusesSpeech = append([]string{
	ircevent.ERR_NOSUCHNICK, ircevent.ERR_NOSUCHCHANNEL, ircevent.ERR_CANNOTSENDTOCHAN, ircevent.ERR_NEEDREGGEDNICK, "489",
}, messageRefusals...)

// refusedAt returns the send that an error about a target most likely refuses,
// which is the oldest one, and the others that it may be about.
func (s *Session) refusedAt(command, target string) (refused *awaited, unsure []*awaited) {
	folded := domain.Fold(target)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaited = slices.DeleteFunc(s.awaited, func(entry *awaited) bool {
		if refused == nil && entry.target == folded && entry.result != nil && entry.label == nil && entry.echoID == "" && slices.Contains(refusesSpeech, command) {
			refused = entry
			return true
		}
		if entry.target != folded || !entry.waiting {
			return false
		}
		if entry.result != nil && entry.label == nil {
			unsure = append(unsure, entry)
		}
		if entry.private {
			entry.waiting = false
			return false
		}
		return entry.hidden
	})
	return refused, unsure
}

// messageRefusals answer only a message: to someone who takes them only from
// registered users, to one of too many people in a short time, in color, as a
// CTCP, while our own mode keeps the answer out, or to someone who has to
// accept us first.
var messageRefusals = []string{"408", "439", "486", "492", "494", "531", "707", callerID}

const callerID = "716"

func (s *Session) onMessageRefused(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	// This reads "is in +g mode" and needs the nick in front.
	if message.Command == callerID {
		message.Params = slices.Clone(message.Params)
		last := len(message.Params) - 1
		message.Params[last] = message.Params[1] + " " + message.Params[last]
	}
	s.onTargetError(message)
}

func (s *Session) noteRecipient(target string) {
	if domain.IsChannelName(target) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.lastMessaged, func(_ string, at time.Time) bool { return time.Since(at) > echoMemory })
	if s.lastMessaged == nil {
		s.lastMessaged = make(map[string]time.Time)
	}
	s.lastMessaged[domain.Fold(target)] = time.Now()
}

// complain shows a refusal in the private chat when we just wrote there. It
// goes below the message that was refused, or below the first one in doubt,
// which the server may still have to echo. It returns the messages left in
// doubt.
func (s *Session) complain(target string, line Line, refused *awaited, unsure []*awaited) []*awaited {
	s.mu.Lock()
	at, private := s.lastMessaged[domain.Fold(target)]
	s.mu.Unlock()
	if private && time.Since(at) < echoMemory {
		line.Target, line.Text = target, strings.TrimPrefix(line.Text, target+": ")
	}
	if refused != nil {
		if !s.answer(refused, receipt{turnedDown: true, complaint: &line}) {
			s.sink.Line(line)
		}
		return unsure
	}
	if len(unsure) > 0 && s.answer(unsure[0], receipt{complaint: &line}) {
		return unsure[1:]
	}
	s.sink.Line(line)
	return unsure
}

func (s *Session) dropAwaitedLocked() []*awaited {
	dropped := s.awaited
	s.awaited = nil
	return dropped
}

func (s *Session) transmit(ctx context.Context, entry *awaited, reply string, patience time.Duration) (receipt, error) {
	command, target, payload := entry.command, entry.target, entry.payload
	self := s.isSelf(target)
	s.mu.Lock()
	var tags map[string]string
	if s.caps[tagsCap] && reply != "" {
		tags = map[string]string{replyTag: reply, draftReply: reply}
	}
	echoed := s.caps[echoCap]
	labeled := s.caps[labelCap] && s.caps[batchCap]
	if !echoed && !labeled {
		s.mu.Unlock()
		return receipt{}, s.conn.SendWithTags(tags, command, target, payload)
	}
	entry.result = make(chan receipt, 1)
	entry.selfCopy, entry.labeled = echoed && self, labeled
	if labeled {
		entry.label = &responseLabel{}
	}
	s.expectLocked(entry)
	s.mu.Unlock()
	var err error
	if labeled {
		err = s.sendLabeled(entry, tags, target)
	} else {
		err = s.conn.SendWithTags(tags, command, target, payload)
	}
	if err != nil {
		s.unexpect(entry)
		return receipt{}, err
	}
	if patience > 0 {
		timer := time.NewTimer(patience)
		defer timer.Stop()
		select {
		case got := <-entry.result:
			return got, nil
		case <-timer.C:
			if s.answer(entry, receipt{}) && entry.unclaimed && s.config.OnMissedEcho != nil {
				s.config.OnMissedEcho()
			}
			return <-entry.result, nil
		case <-ctx.Done():
		}
	}
	s.answer(entry, receipt{})
	return <-entry.result, nil
}

func (s *Session) sendLabeled(entry *awaited, tags map[string]string, target string) error {
	err := s.conn.SendWithLabel(func(answer *ircevent.Batch) { s.onLabeled(entry, answer) }, tags, entry.command, target, entry.payload)
	if !errors.Is(err, ircevent.CapabilityNotNegotiated) {
		return err
	}
	label := "send-" + rand.Text()
	s.mu.Lock()
	entry.label.name = label
	s.mu.Unlock()
	message := ircmsg.MakeMessage(tags, "", entry.command, target, entry.payload)
	message.SetTag("label", label)
	return s.conn.SendIRCMessage(message)
}

func (s *Session) onLabelFrame(_ string, message ircmsg.Message, err error) {
	if err != nil {
		return
	}
	_, batch := message.GetTag("batch")
	if message.Command != "BATCH" && batch == "" {
		if message.HasTag("label") && (message.Command == "ACK" || message.Command == "FAIL" || numeric(message)) {
			s.claimLabel(&ircevent.Batch{Message: message})
		}
		return
	}
	if len(message.Params) == 0 || message.Command != "BATCH" && !refuses(message) {
		return
	}
	_, label := message.GetTag("label")
	s.mu.Lock()
	for _, entry := range s.awaited {
		response := entry.label
		if response == nil || response.name == "" {
			continue
		}
		// ircevent assembles batches only when negotiated at sign-in. Keep
		// the first refusal in case no batch callback runs before the close.
		switch {
		case message.Command != "BATCH":
			if batch == response.batch && response.refusal == nil {
				response.refusal = &message
			}
		case label == response.name && strings.HasPrefix(message.Params[0], "+"):
			response.batch = message.Params[0][1:]
		case message.Params[0] == "-"+response.batch:
			response.batch = ""
			if response.refusal != nil {
				entry.label = nil
				s.mu.Unlock()
				s.onLabeled(entry, &ircevent.Batch{Message: *response.refusal})
				return
			}
		}
	}
	s.mu.Unlock()
}

func (s *Session) claimLabel(answer *ircevent.Batch) bool {
	_, label := answer.GetTag("label")
	_, batch := answer.GetTag("batch")
	if label == "" && batch == "" {
		return false
	}
	s.mu.Lock()
	for _, entry := range s.awaited {
		if entry.label == nil {
			continue
		}
		if label != "" && entry.label.name == label || batch != "" && entry.label.batch == batch {
			entry.label = nil
			s.mu.Unlock()
			s.onLabeled(entry, answer)
			return true
		}
	}
	s.mu.Unlock()
	return false
}

func (s *Session) onLabeled(entry *awaited, answer *ircevent.Batch) {
	if answer == nil {
		s.answer(entry, receipt{})
		return
	}
	var (
		got      receipt
		refusals []ircmsg.Message
		rest     []ircmsg.Message
	)
	for message := range flattened(answer) {
		got.answered = true
		switch {
		case message.Command == entry.command && s.isSelf(message.Nick()) && got.echo == nil:
			got.echo = &message
		case refuses(message):
			refusals = append(refusals, message)
		case message.Command != "ACK":
			rest = append(rest, message)
		}
	}
	if got.echo == nil && len(refusals) > 0 {
		got.refused = true
		got.reason = strings.TrimSpace(refusals[0].Params[len(refusals[0].Params)-1])
	}
	switch {
	case got.echo != nil:
		_, id := got.echo.GetTag("msgid")
		s.mu.Lock()
		plainID := entry.echoID
		another := entry.echoed && id == "" || id != "" && plainID != "" && plainID != id
		entry.echoID = id
		firstCopy := entry.selfCopy
		entry.selfCopy = false
		s.mu.Unlock()
		if !firstCopy && (id == "" || plainID != "") {
			s.unexpect(entry)
		}
		if another {
			rest, got.echo = append(rest, *got.echo), nil
		}
	case got.refused || got.answered && !s.negotiated(echoCap):
		s.unexpect(entry)
	case got.answered:
		s.mu.Lock()
		entry.acked = true
		s.mu.Unlock()
	}
	if s.answer(entry, got) && got.refused {
		refusals = refusals[1:]
	}
	for _, message := range append(rest, refusals...) {
		s.conn.HandleMessage(message)
	}
}

func flattened(answer *ircevent.Batch) func(yield func(ircmsg.Message) bool) {
	return func(yield func(ircmsg.Message) bool) {
		var walk func(*ircevent.Batch) bool
		walk = func(batch *ircevent.Batch) bool {
			if batch.Command != "BATCH" && !yield(batch.Message) {
				return false
			}
			for _, item := range batch.Items {
				if !walk(item) {
					return false
				}
			}
			return true
		}
		walk(answer)
	}
}

func refuses(message ircmsg.Message) bool {
	if len(message.Params) == 0 {
		return false
	}
	if message.Command == "FAIL" {
		return true
	}
	return len(message.Command) == 3 && (message.Command[0] == '4' || message.Command[0] == '5')
}

func (s *Session) whisper(target, text string) error {
	var entries []*awaited
	if s.negotiated(echoCap) {
		for each := range strings.SplitSeq(target, ",") {
			entries = append(entries, s.expect(&awaited{command: "PRIVMSG", target: each, payload: text, hidden: true, private: true}))
		}
	}
	err := s.conn.Privmsg(target, text)
	if err != nil {
		s.unexpect(entries...)
	}
	return err
}

func (s *Session) expectRawLocked(message ircmsg.Message) {
	s.askedRawLocked(message)
	if message.Command == "MOTD" {
		target := s.topics.server
		if len(message.Params) > 0 {
			target = message.Params[0]
		}
		s.topics.requestMotd(domain.Fold(target))
		return
	}
	if !s.caps[echoCap] || len(message.Params) < 2 {
		return
	}
	if command := strings.ToUpper(message.Command); command == "PRIVMSG" || command == "NOTICE" {
		for target := range strings.SplitSeq(message.Params[0], ",") {
			s.expectLocked(&awaited{command: command, target: target, payload: message.Params[1], hidden: true})
		}
	}
}
