package ircconn

import (
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func ArchiveLine(raw, chat, nick string) (Line, bool) {
	msg, err := ircmsg.ParseLine(raw)
	if err != nil {
		return Line{}, false
	}
	return archivedLine(msg, chat, nick)
}

func archivedLine(msg ircmsg.Message, chat, nick string) (Line, bool) {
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
	if kind == domain.KindMessage && !line.speech() {
		return Line{}, false
	}
	if kind == domain.KindNotice || kind == domain.KindTopic {
		line.Text, line.Style = Styled(text)
	} else if kind != domain.KindMessage {
		line.Text = Plain(text)
	}
	if kind.Conversational() && PartOf(p[0], chat) {
		line.label(p[0])
	}
	return line, true
}

func PartOf(target, channel string) bool {
	at := strings.IndexByte(target, '#')
	return at > 0 && SameChat(target[at:], channel)
}

func (line *Line) label(target string) {
	prefix := target + ": "
	if line.Style != nil {
		line.Style = append([]domain.Span{{Text: prefix}}, line.Style...)
	}
	line.Aside, line.Text = target, prefix+line.Text
}

func (line Line) Said() string {
	if line.Aside == "" {
		return line.Text
	}
	return strings.TrimPrefix(line.Text, line.Aside+": ")
}

func (line Line) WithoutTarget(channel string, at time.Time) bool {
	return domain.IsChannelName(channel) && line.Kind.Conversational() && line.Aside == "" && line.User == "" && line.MsgID == "" && at.Nanosecond() == 0
}
