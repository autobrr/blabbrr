package ircconn

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/roster"
)

const (
	// channelsPerJoin and joinLength bound one JOIN line. Servers cut a line
	// at 512 bytes, and some take only so many channels from one.
	channelsPerJoin = 10
	joinLength      = 400
	// whoWait is how long one channel may keep the others from being asked
	// for when the server never ends its answer.
	whoWait = 15 * time.Second
)

// joinAll joins many channels with as few lines as it can. Servers disconnect
// a client that has too many lines waiting, and solanum takes 20. A few
// channels go out one by one.
func (s *Session) joinAll(channels []Channel) {
	if len(channels) <= channelsPerJoin {
		for _, channel := range channels {
			_ = s.join(channel)
		}
		return
	}
	for _, params := range joinLines(channels, s.joinTargets()) {
		_ = s.conn.Send("JOIN", params...)
	}
}

// joinTargets is how many channels the server takes in one JOIN.
func (s *Session) joinTargets() int {
	for limit := range strings.SplitSeq(s.conn.ISupport()["TARGMAX"], ",") {
		command, count, _ := strings.Cut(limit, ":")
		if targets, err := strconv.Atoi(count); err == nil && targets > 0 && strings.EqualFold(command, "JOIN") {
			return min(targets, channelsPerJoin)
		}
	}
	return channelsPerJoin
}

// joinLines returns the parameters of each JOIN, with the channels in order.
// Keys go by position, so a channel with a key starts a new line when one
// without comes before it.
func joinLines(channels []Channel, targets int) [][]string {
	var lines [][]string
	var names, keys []string
	width := 0
	flush := func() {
		if len(names) == 0 {
			return
		}
		line := []string{strings.Join(names, ",")}
		if len(keys) > 0 {
			line = append(line, strings.Join(keys, ","))
		}
		lines = append(lines, line)
		names, keys, width = nil, nil, 0
	}
	for _, channel := range channels {
		size := len(channel.Name) + len(channel.Key) + 2
		if len(names) == targets || width+size > joinLength || channel.Key != "" && len(keys) < len(names) {
			flush()
		}
		names = append(names, channel.Name)
		if channel.Key != "" {
			keys = append(keys, channel.Key)
		}
		width += size
	}
	flush()
	return lines
}

// whoQueue asks for the people of one channel at a time.
type whoQueue struct {
	asked   string
	asks    uint64
	waiting []string
	late    *time.Timer
}

func (s *Session) askWho(channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.who.waiting, func(name string) bool { return domain.Fold(name) == domain.Fold(channel) }) {
		s.who.waiting = append(s.who.waiting, channel)
	}
	if s.who.asked == "" {
		s.askNextWhoLocked()
	}
}

func (s *Session) askNextWhoLocked() {
	s.dropWhoLocked()
	for len(s.who.waiting) > 0 && s.who.asked == "" {
		channel := s.who.waiting[0]
		s.who.waiting = s.who.waiting[1:]
		ask := roster.WhoAsk(channel)
		if !s.roster.Seat(channel, "", "").Joined || s.conn.Send("WHO", ask...) != nil {
			continue
		}
		s.asked = append(s.asked, hiddenRequest(ircevent.RPL_ENDOFWHO, "WHO", ask...))
		s.who.asked = channel
		s.who.asks++
		asks := s.who.asks
		s.who.late = time.AfterFunc(whoWait, func() { s.whoLate(asks) })
	}
}

func (s *Session) dropWhoLocked() {
	if s.who.late != nil {
		s.who.late.Stop()
	}
	s.who.asked, s.who.late = "", nil
}

func (s *Session) whoLate(ask uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.who.asked != "" && s.who.asks == ask {
		s.askNextWhoLocked()
	}
}

func (s *Session) whoAnswered(mask string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A server that is too busy ends the answer with * for the channel.
	if s.who.asked != "" && (mask == "*" || domain.Fold(mask) == domain.Fold(s.who.asked)) {
		s.askNextWhoLocked()
	}
}

func (s *Session) onEndOfWho(message ircmsg.Message) {
	s.onRoster(message)
	if len(message.Params) > 1 {
		s.whoAnswered(message.Params[1])
	}
}
