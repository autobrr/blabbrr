package ircconn

import (
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
)

const rawReplyWait = 15 * time.Second

// Joining sends a topic and names that blabbrr shows elsewhere. A message of
// the day and a channel list have a place of their own.
var answeredElsewhere = map[string]bool{
	"JOIN": true, "PART": true, "QUIT": true, "PRIVMSG": true, "NOTICE": true, "MOTD": true, "LIST": true,
}

// A rawRequest is a raw line the person sent, whose replies they want to read.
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
	replies.labeled = false
	s.asked = append(s.asked, rawRequest{replies: replies, until: now.Add(rawReplyWait)})
}

// askedFor reports whether a numeric answers a raw line the person sent a
// moment ago. A long answer keeps the request open.
func (s *Session) askedFor(message ircmsg.Message) bool {
	if !numeric(message) || message.Command < "200" || slices.Contains(replyShapes["MOTD"].codes, message.Command) {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, each := range s.asked {
		if now.After(each.until) || !each.replies.known && stateNumerics[message.Command] {
			continue
		}
		if mine, _ := each.replies.takes(message); mine {
			s.asked[index].until = now.Add(rawReplyWait)
			return true
		}
	}
	return false
}
