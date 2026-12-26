package ircconn

import (
	"strings"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func ArchiveLine(raw, nick string) (Line, bool) {
	msg, err := ircmsg.ParseLine(raw)
	if err != nil {
		return Line{}, false
	}
	return archivedLine(msg, nick)
}

func archivedLine(msg ircmsg.Message, nick string) (Line, bool) {
	p := msg.Params
	text := ""
	var kind domain.MessageKind
	switch {
	case (msg.Command == "PRIVMSG" || msg.Command == "NOTICE") && len(p) >= 2:
		kind, text = domain.KindMessage, p[1]
		if msg.Command == "NOTICE" {
			kind = domain.KindNotice
		}
	case msg.Command == "JOIN" && len(p) > 0:
		kind = domain.KindJoin
	case msg.Command == "PART" && len(p) > 0:
		kind = domain.KindPart
		if len(p) > 1 {
			text = p[1]
		}
	case msg.Command == "QUIT":
		kind = domain.KindQuit
		if len(p) > 0 {
			text = p[0]
		}
	case msg.Command == "KICK" && len(p) > 1:
		kind, text = domain.KindKick, strings.Join(p[1:], " ")
	case msg.Command == "NICK" && len(p) > 0:
		kind, text = domain.KindNick, p[0]
	case msg.Command == "TOPIC" && len(p) > 1:
		kind, text = domain.KindTopic, p[1]
	case msg.Command == "MODE" && len(p) > 1:
		kind, text = domain.KindMode, strings.Join(p[1:], " ")
	default:
		return Line{}, false
	}
	line := Line{Nick: msg.Nick(), Kind: kind, Text: text}
	line.Self = line.Nick != "" && domain.Fold(line.Nick) == domain.Fold(nick)
	line.readIDs(msg)
	line.readOrigin(msg)
	if kind == domain.KindMessage {
		ok := line.speech()
		return line, ok
	}
	if kind == domain.KindNotice || kind == domain.KindTopic {
		line.Text, line.Style = Styled(text)
	} else {
		line.Text = Plain(text)
	}
	return line, true
}
