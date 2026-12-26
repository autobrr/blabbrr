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

const rawReplyWait = 15 * time.Second

// Joining sends a topic and names that blabbrr shows elsewhere. A message of
// the day and a channel list have a place of their own.
var answeredElsewhere = map[string]bool{
	"JOIN": true, "PART": true, "QUIT": true, "PRIVMSG": true, "NOTICE": true, "MOTD": true, "LIST": true,
}

// A rawRequest is a raw line the person sent, whose replies they want to read.
// The answer to a PING sent right after the line ends it, or the time does.
type rawRequest struct {
	replies *relay
	until   time.Time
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
	for index, each := range s.asked {
		if now.After(each.until) || !each.replies.known && stateNumerics[message.Command] {
			continue
		}
		mine, last := each.replies.takes(message)
		if last {
			s.asked = slices.Delete(s.asked, index, index+1)
		}
		if mine || last {
			return mine
		}
	}
	return false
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
