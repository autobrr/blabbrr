package ircconn

import (
	"strconv"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"
)

// replaceTakenNicks takes over from ircevent, which adds _0, _1 and so on to a
// taken nick. A server that cuts nicks at its limit turns those back into the
// taken nick, and ircevent never stops asking.
func (s *Session) replaceTakenNicks() {
	asked, room, tries := s.conn.PreferredNick(), 0, 0
	s.conn.ClearCallback(ircevent.ERR_NICKNAMEINUSE)
	s.conn.AddCallback(ircevent.ERR_NICKNAMEINUSE, func(message ircmsg.Message) {
		if s.conn.CurrentNick() != "" || len(message.Params) < 2 {
			return
		}
		if named := len(message.Params[1]); named > 0 && named < len(asked) {
			room = named
		}
		asked = standIn(s.conn.PreferredNick(), room, tries)
		tries++
		_ = s.conn.Send("NICK", asked)
	})
}

// standIn numbers a nick, and shortens it to fit in room when that is known.
func standIn(nick string, room, number int) string {
	suffix := "_" + strconv.Itoa(number)
	if room > len(suffix) {
		nick = nick[:min(len(nick), room-len(suffix))]
	}
	return nick + suffix
}
