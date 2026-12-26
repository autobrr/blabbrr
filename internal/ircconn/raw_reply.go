package ircconn

import (
	"crypto/rand"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const rawReplyWait = 2 * time.Minute

// Joining sends a topic and names that blabbrr shows elsewhere. A message of
// the day and a channel list have a place of their own.
var answeredElsewhere = map[string]bool{
	"JOIN": true, "PART": true, "QUIT": true, "PRIVMSG": true, "NOTICE": true, "MOTD": true, "LIST": true,
}

type rawRequest struct {
	replies     *relay
	until       time.Time
	hiddenUntil string
	last        string
	complete    bool
	fenced      bool
}

var lastReplies = map[string]string{
	"WHO": ircevent.RPL_ENDOFWHO, "NAMES": ircevent.RPL_ENDOFNAMES, "WHOIS": ircevent.RPL_ENDOFWHOIS,
	"WHOWAS": ircevent.RPL_ENDOFWHOWAS, "LUSERS": "266", "HELP": "706",
	"INVITE": ircevent.RPL_INVITING, "USERHOST": ircevent.RPL_USERHOST, "KNOCK": "711",
}

var typedShapes = map[string]replyShape{
	"HELP":  {codes: []string{"704", "705", "706"}},
	"KNOCK": {codes: []string{"711", "712", "713", "714", "715"}},
}

var lastListReplies = map[string]string{
	"b": ircevent.RPL_ENDOFBANLIST, "e": ircevent.RPL_ENDOFEXCEPTLIST, "I": ircevent.RPL_ENDOFINVITELIST, "q": "729",
}

func lastReply(message ircmsg.Message) string {
	switch {
	case message.Command == "MODE" && len(message.Params) == 2:
		return lastListReplies[strings.TrimLeft(message.Params[1], "+-")]
	case message.Command == "INVITE" && len(message.Params) == 0:
		return "337"
	case len(message.Params) > 0 && strings.Contains(message.Params[0], ","):
		return ""
	}
	return lastReplies[message.Command]
}

func hiddenRequest(lastNumeric, command string, params ...string) rawRequest {
	replies := newRelay(ircmsg.MakeMessage(nil, "", command, params...), nil)
	replies.labeled = false
	return rawRequest{replies: replies, until: time.Now().Add(rawReplyWait), hiddenUntil: lastNumeric}
}

func (s *Session) answersHiddenRequest(message ircmsg.Message) bool {
	if message.HasTag("label") || message.HasTag("batch") || len(message.Params) == 0 {
		return false
	}
	switch message.Command {
	case "JOIN":
		if s.isSelf(message.Nick()) {
			s.mu.Lock()
			s.asked = slices.Insert(s.asked, 0, hiddenRequest(ircevent.RPL_ENDOFNAMES, "NAMES", message.Params[0]))
			s.mu.Unlock()
		}
		return false
	case ircevent.RPL_NAMREPLY, ircevent.RPL_ENDOFNAMES, ircevent.RPL_WHOSPCRPL, ircevent.RPL_ENDOFWHO:
	default:
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.ownerLocked(message, true)
	if index < 0 || s.asked[index].hiddenUntil == "" {
		return false
	}
	if s.asked[index].hiddenUntil == message.Command {
		s.asked = slices.Delete(s.asked, index, index+1)
	}
	return true
}

func (s *Session) askedRawLocked(message ircmsg.Message) {
	now := time.Now()
	s.asked = slices.DeleteFunc(s.asked, func(each rawRequest) bool { return now.After(each.until) })
	message.Command = strings.ToUpper(message.Command)
	if answeredElsewhere[message.Command] {
		return
	}
	replies := newRelay(message, nil)
	replies.labeled, replies.fence = false, "blabbrr-"+rand.Text()
	if shape, ok := typedShapes[message.Command]; ok {
		replies.shape, replies.known = shape, true
	}
	if s.conn.Send("PING", replies.fence) != nil {
		return
	}
	s.asked = append(s.asked, rawRequest{replies: replies, until: now.Add(rawReplyWait), last: lastReply(message)})
}

// askedFor reports whether a numeric answers a raw line the person sent a
// moment ago, and drops the request once its answer is complete.
func (s *Session) askedFor(message ircmsg.Message) bool {
	elsewhere := slices.Contains(replyShapes["MOTD"].codes, message.Command) || slices.Contains(replyShapes["LIST"].codes, message.Command)
	if message.Command != "PONG" && (!numeric(message) || message.Command < "200" || elsewhere) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.ownerLocked(message, false)
	mine := index >= 0
	if message.Command == "PONG" {
		index = slices.IndexFunc(s.asked, func(each rawRequest) bool {
			_, last := each.replies.takes(message)
			return last
		})
	}
	if index < 0 {
		return false
	}
	owner := &s.asked[index]
	owner.fenced = owner.fenced || message.Command == "PONG"
	owner.complete = owner.complete || message.Command == owner.last || mine && owner.replies.command == "KNOCK" || message.Command == "263" || refuses(message)
	if owner.fenced && (owner.complete || owner.last == "") {
		s.asked = slices.Delete(s.asked, index, index+1)
	}
	return mine
}

func (s *Session) ownerLocked(message ircmsg.Message, hidden bool) int {
	now, unnamed := time.Now(), -1
	relayed := slices.ContainsFunc(s.relays, func(each *relay) bool { return each.mayOwnUnnamed(message) })
	for index, each := range s.asked {
		if now.After(each.until) || each.hiddenUntil != "" && !hidden || !each.replies.known && stateNumerics[message.Command] {
			continue
		}
		mine, _ := each.replies.takes(message)
		if mine && each.replies.refers(message, true) {
			return index
		}
		if unnamed < 0 && (mine || !relayed && each.replies.mayOwnUnnamed(message)) {
			unnamed = index
		}
	}
	return unnamed
}

func (r *relay) mayOwnUnnamed(message ircmsg.Message) bool {
	ofWho := message.Command == ircevent.RPL_WHOSPCRPL || message.Command == ircevent.RPL_ENDOFWHO
	return r.unnamed && !r.labeled && ofWho && !message.HasTag("label") && !message.HasTag("batch")
}

func shownAsTargetError(message ircmsg.Message) bool {
	if len(message.Params) < 3 {
		return false
	}
	switch message.Command {
	case ircevent.ERR_NOSUCHNICK, ircevent.ERR_NOSUCHCHANNEL, ircevent.ERR_CANNOTSENDTOCHAN:
		return true
	}
	return slices.Contains(joinRefusals, message.Command) && domain.IsChannelName(message.Params[1])
}

func mayRevealChannelKey(message ircmsg.Message) bool {
	return message.Command == ircevent.RPL_CHANNELMODEIS && len(message.Params) > 2 && strings.Contains(message.Params[2], "k")
}
