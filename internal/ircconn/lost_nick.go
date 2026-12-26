package ircconn

import "github.com/s0up4200/blabbrr/internal/domain"

// nickTries is how often the network may take our nick away before we stop
// asking for it. The second try helps when NickServ signs us in late.
const nickTries = 2

// lostNick is what happened to one wanted nick on this connection. given is
// the nick we settled for, or empty while we still ask for the wanted one.
type lostNick struct {
	wanted string
	times  int
	given  string
}

// renamed takes in that our nick changed while we prefer one, and returns the
// nick to prefer from now on.
func (l *lostNick) renamed(preferred, from, to string) string {
	if domain.Fold(from) != domain.Fold(preferred) || domain.Fold(to) == domain.Fold(preferred) {
		return preferred
	}
	if l.given != "" && l.given == preferred {
		l.given = to
		return to
	}
	if l.wanted != preferred {
		*l = lostNick{wanted: preferred}
	}
	l.times++
	if l.times < nickTries {
		return preferred
	}
	l.given = to
	return to
}

// onRenamed settles for the nick the network gave us once it has taken ours
// often enough. ircevent would ask for ours at every keepalive, and every
// channel sees both changes.
func (s *Session) onRenamed(from, to string) {
	preferred := s.conn.PreferredNick()
	s.mu.Lock()
	next := s.lostNick.renamed(preferred, from, to)
	s.mu.Unlock()
	if next != preferred {
		s.conn.SetNick(next)
	}
}

// wantNickAgain asks for the nick we gave up, unless the person picked another
// one since. After a disconnect this sets the nick for the next connection.
func (s *Session) wantNickAgain() {
	s.mu.Lock()
	lost := s.lostNick
	s.lostNick = lostNick{}
	s.mu.Unlock()
	if lost.given != "" && s.conn.PreferredNick() == lost.given {
		s.conn.SetNick(lost.wanted)
	}
}

// keepNick forgets the nick we gave up, because the person chose this one.
func (s *Session) keepNick() {
	s.mu.Lock()
	s.lostNick = lostNick{}
	s.mu.Unlock()
}
