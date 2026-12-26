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
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	index := slices.IndexFunc(s.asked, func(each rawRequest) bool {
		mine, _ := each.replies.takes(message)
		return mine && !now.After(each.until)
	})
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
	if s.conn.Send("PING", replies.fence) != nil {
		return
	}
	s.asked = append(s.asked, rawRequest{replies: replies, until: now.Add(rawReplyWait)})
}

// askedFor reports whether a numeric answers a raw line the person sent a
// moment ago, and drops the request once its answer is complete.
func (s *Session) askedFor(message ircmsg.Message) bool {
	elsewhere := slices.Contains(replyShapes["MOTD"].codes, message.Command) || slices.Contains(replyShapes["LIST"].codes, message.Command)
	if message.Command != "PONG" && (!numeric(message) || message.Command < "200" || elsewhere) {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	relayed := slices.ContainsFunc(s.relays, func(each *relay) bool { return each.mayOwnUnnamed(message) })
	for index, each := range s.asked {
		if each.hiddenUntil != "" || now.After(each.until) || !each.replies.known && stateNumerics[message.Command] {
			continue
		}
		mine, last := each.replies.takes(message)
		mine = mine || !relayed && each.replies.mayOwnUnnamed(message)
		if last {
			s.asked = slices.Delete(s.asked, index, index+1)
		}
		if mine || last {
			return mine
		}
	}
	return false
}

func (r *relay) mayOwnUnnamed(message ircmsg.Message) bool {
	return r.unnamed && !r.labeled && message.Command == ircevent.RPL_WHOSPCRPL && !message.HasTag("label") && !message.HasTag("batch")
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
