package ircconn

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	awayReplyWait = time.Minute
	awayMemory    = time.Hour
	maxAwayReply  = 300
)

// A correspondent is someone the person wrote to in a private chat lately.
// The session keeps them by folded nick.
type correspondent struct {
	sending int
	wrote   time.Time
	away    string
	told    time.Time
	held    *Line
}

// writeTo notes a private message on its way to nick. The returned function
// ends it, and shows an away reply that came before the message was stored.
func (s *Session) writeTo(nick string) func() {
	if domain.IsChannelName(nick) || s.isSelf(nick) {
		return func() {}
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.wroteTo, func(_ string, each *correspondent) bool {
		return each.sending == 0 && now.Sub(each.wrote) > awayMemory
	})
	to := s.wroteTo[domain.Fold(nick)]
	if to == nil {
		to = &correspondent{}
		s.wroteTo[domain.Fold(nick)] = to
	}
	to.sending++
	to.wrote = now
	return func() {
		s.mu.Lock()
		to.sending--
		held := to.held
		if to.sending > 0 {
			held = nil
		}
		if held != nil {
			to.held = nil
		}
		s.mu.Unlock()
		if held != nil {
			s.sink.Line(*held)
		}
	}
}

// onAwayReply shows that someone the person just wrote to is away. The server
// repeats this for every message, so the same words show once an hour.
func (s *Session) onAwayReply(message ircmsg.Message) {
	if len(message.Params) < 3 || s.relayWants(message) {
		return
	}
	nick, now := message.Params[1], time.Now()
	line := Line{Target: nick, Kind: domain.KindNotice, Nick: message.Source, Time: now, Quiet: true}
	text := nick + " is away"
	if reason := message.Params[len(message.Params)-1]; !blank(reason) {
		text += ": " + strings.TrimSpace(reason)
	}
	line.Text, line.Style = Styled(text)
	line.Text, line.Style = shortened(line.Text, line.Style, maxAwayReply)
	s.mu.Lock()
	to := s.wroteTo[domain.Fold(nick)]
	asked := slices.ContainsFunc(s.inquiries, func(each *inquiry) bool { return each.whois == domain.Fold(nick) })
	if to == nil || asked || now.Sub(to.wrote) > awayReplyWait || to.away == text && now.Sub(to.told) < awayMemory {
		s.mu.Unlock()
		return
	}
	to.away, to.told = text, now
	if to.sending > 0 {
		to.held = &line
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.sink.Line(line)
}
