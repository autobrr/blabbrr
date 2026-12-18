package simnet

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	whoisIdle   = "125"
	whoisSignOn = "1767225600"
)

func (s *Server) whoisLocked(c *client, nick string) {
	known := s.ghosts[domain.Fold(nick)]
	if present := s.clientLocked(nick); present != nil {
		known = present.nick
	}
	if known == "" {
		s.numericLocked(c, "401", nick, "No such nick/channel")
		s.numericLocked(c, "318", nick, "End of /WHOIS list")
		return
	}
	lower := strings.ToLower(known)
	s.numericLocked(c, "311", known, lower, lower+".sim", "*", known+" of Simnet")
	var seats []string
	for _, ch := range s.channels {
		if _, present := ch.members[domain.Fold(known)]; present {
			seats = append(seats, ch.roles[domain.Fold(known)]+ch.name)
		}
	}
	if slices.Sort(seats); len(seats) > 0 {
		s.numericLocked(c, "319", known, strings.Join(seats, " "))
	}
	s.numericLocked(c, "312", known, serverName, "Simnet")
	if account := s.accountOfLocked(known); account != "" {
		s.numericLocked(c, "330", known, account, "is logged in as")
	}
	if message, away := s.away[domain.Fold(known)]; away {
		s.numericLocked(c, "301", known, message)
	}
	s.numericLocked(c, "671", known, "is using a secure connection")
	s.numericLocked(c, "317", known, whoisIdle, whoisSignOn, "seconds idle, signon time")
	s.numericLocked(c, "318", known, "End of /WHOIS list")
}

func (s *Server) channelsLocked(c *client, pattern string) {
	if c.lists++; s.options.ListLimit > 0 && c.lists > s.options.ListLimit {
		s.numericLocked(c, "263", "LIST", "Server load is temporarily too heavy. Please wait a while and try again.")
		return
	}
	names := make([]string, 0, len(s.channels))
	for _, ch := range s.channels {
		if matched, err := path.Match(strings.ToLower(pattern), strings.ToLower(ch.name)); pattern == "" || err == nil && matched {
			names = append(names, ch.name)
		}
	}
	slices.Sort(names)
	s.numericLocked(c, "321", "Channel", "Users  Name")
	for _, name := range names {
		ch := s.channels[domain.Fold(name)]
		s.numericLocked(c, "322", ch.name, strconv.Itoa(len(ch.members)), ch.topic)
	}
	finish := func() {
		if _, connected := s.clients[c]; connected {
			s.numericLocked(c, "323", "End of /LIST")
		}
	}
	if s.holding {
		s.held = append(s.held, finish)
		return
	}
	finish()
}

func (s *Server) awayLocked(c *client, message string) {
	if c.aways++; s.options.AwayLimit > 0 && c.aways > s.options.AwayLimit {
		s.numericLocked(c, "263", "AWAY", "This command could not be completed because it has been used recently, and is rate-limited")
		return
	}
	numeric, text := "306", "You have been marked as being away"
	if message == "" {
		delete(s.away, domain.Fold(c.nick))
		numeric, text = "305", "You are no longer marked as being away"
	} else {
		s.away[domain.Fold(c.nick)] = message
	}
	s.awayNotifyLocked(c.nick, message)
	answer := func() {
		if _, connected := s.clients[c]; connected {
			s.numericLocked(c, numeric, text)
		}
	}
	if s.holding {
		s.held = append(s.held, answer)
		return
	}
	answer()
}
