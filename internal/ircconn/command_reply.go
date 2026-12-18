package ircconn

import (
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var commandErrors = map[string]string{
	"263": "The server is busy. Try again later.",
	"400": "The server could not process the command.",
	"402": "No such server.",
	"406": "No history for that nickname.",
	"407": "Too many targets.",
	"409": "No origin specified.",
	"411": "No recipient specified.",
	"412": "No text to send.",
	"417": "The line was too long.",
	"421": "Unknown command.",
	"423": "No administrator information.",
	"429": "Too many requests. Try again later.",
	"431": "No nickname supplied.",
	"441": "That user is not in the channel.",
	"442": "You are not in that channel.",
	"443": "That user is already in the channel.",
	"451": "You have not registered.",
	"461": "Not enough parameters.",
	"462": "You are already registered.",
	"464": "The server rejected the password.",
	"472": "Unknown mode.",
	"481": "Permission denied. IRC operator privileges required.",
	"482": "Channel operator privileges required.",
	"483": "You cannot disconnect a server.",
	"491": "Operator sign-in is unavailable from this host.",
	"501": "Unknown user mode.",
	"502": "You cannot change another user's modes.",
}

func (s *Session) serverReply(m ircmsg.Message) {
	if len(m.Params) == 0 || strings.ContainsAny(m.Source, "!@") {
		return
	}
	if tagged, _ := m.GetTag("label"); tagged {
		return
	}
	if batched, _ := m.GetTag("batch"); batched {
		return
	}
	if (commandErrors[m.Command] != "" || m.Command == "FAIL") && s.connectAnswer(m) {
		return
	}
	line := Line{Time: time.Now(), Nick: m.Source, Kind: domain.KindNotice, Quiet: true}
	switch m.Command {
	case "FAIL", "WARN", "NOTE":
		if len(m.Params) < 3 {
			return
		}
		if m.Command == "FAIL" {
			line.Kind = domain.KindError
		}
		line.Text = m.Command + " " + m.Params[1]
	case "303":
		line.Text = "None of those nicknames are online."
		if online := strings.TrimSpace(strings.Join(m.Params[1:], " ")); online != "" {
			line.Text = "Online: " + online
		}
	case "256", "257", "258", "259", "314", "351", "352", "364", "365", "369", "371", "374", "382", "391":
		line.Text = strings.Join(m.Params[1:], " ")
	default:
		if reason, known := commandErrors[m.Command]; known {
			line.Kind = domain.KindError
			line.Text = m.Command + " " + reason
		} else if m.Command >= "200" && m.Command < "250" && numeric(m) {
			line.Text = strings.Join(m.Params[1:], " ")
		} else {
			return
		}
	}
	line.Text, line.Style = Styled(line.Text)
	if line.Text != "" {
		s.sink.Line(line)
	}
}
