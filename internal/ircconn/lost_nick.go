package ircconn

import "github.com/s0up4200/blabbrr/internal/domain"

// nickTries is how often the network may take our nick away before we stop
// asking for it. The second try helps when NickServ signs us in late.
const nickTries = 2

// lostNick is what happened to our nick on this connection.
type lostNick struct {
	times  int
	wanted string
	given  string
}

// onRenamed counts the times the network took our nick away. ircevent asks for
// it again at every keepalive, which every channel sees, so after nickTries we
// settle for the one we were given.
func (s *Session) onRenamed(from, to string) {
	wanted := s.conn.PreferredNick()
	if domain.Fold(from) != domain.Fold(wanted) || domain.Fold(to) == domain.Fold(wanted) {
		return
	}
	s.mu.Lock()
	s.lost.times++
	settle := s.lost.times >= nickTries
	if settle {
		s.lost.wanted, s.lost.given = wanted, to
	}
	s.mu.Unlock()
	if settle {
		s.conn.SetNick(to)
	}
}

// wantNickAgain asks for the nick we gave up, unless the person picked another
// one since. After a disconnect this sets the nick for the next connection.
func (s *Session) wantNickAgain() {
	s.mu.Lock()
	lost := s.lost
	s.lost = lostNick{}
	s.mu.Unlock()
	if lost.wanted != "" && s.conn.PreferredNick() == lost.given {
		s.conn.SetNick(lost.wanted)
	}
}
