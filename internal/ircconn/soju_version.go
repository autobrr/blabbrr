package ircconn

import (
	"slices"
	"strings"
)

func outdatedSoju(support map[string]string) bool {
	_, limited := support["CHATHISTORY"]
	return limited && !slices.Contains(strings.Split(support["MSGREFTYPES"], ","), "timestamp")
}

func (c *SojuControl) Outdated() bool { return outdatedSoju(c.conn.ISupport()) }

func (o *OldChats) Outdated() bool { return outdatedSoju(o.conn.ISupport()) }

func (s *Session) OutdatedSoju() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registered && outdatedSoju(s.isupport.values)
}
