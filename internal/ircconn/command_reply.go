package ircconn

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const maxRefusalLength = 512

type commandError struct {
	names    int
	optional bool
	mode     bool
	fallback string
}

var commandErrors = map[string]commandError{
	"263": {names: 1, fallback: "The server is busy. Try again later."},
	"400": {names: 1, fallback: "The server could not process the command."},
	"402": {names: 1, fallback: "No such server."},
	"406": {names: 1, fallback: "No history for that nickname."},
	"407": {names: 1, fallback: "Too many targets."},
	"409": {fallback: "No origin specified."},
	"411": {fallback: "No recipient specified."},
	"412": {fallback: "No text to send."},
	"417": {fallback: "The line was too long."},
	"421": {names: 1, fallback: "Unknown command."},
	"423": {names: 1, fallback: "No administrator information."},
	"429": {fallback: "Too many requests. Try again later."},
	"431": {fallback: "No nickname supplied."},
	"441": {names: 2, fallback: "That user is not in the channel."},
	"442": {names: 1, fallback: "You are not in that channel."},
	"443": {names: 2, fallback: "That user is already in the channel."},
	"451": {names: 1, optional: true, fallback: "You have not registered."},
	"461": {names: 1, fallback: "Not enough parameters."},
	"462": {fallback: "You are already registered."},
	"464": {fallback: "The server rejected the password."},
	"472": {names: 1, mode: true, fallback: "Unknown mode."},
	"481": {fallback: "Permission denied. IRC operator privileges required."},
	"482": {names: 1, fallback: "Channel operator privileges required."},
	"483": {fallback: "You cannot disconnect a server."},
	"491": {fallback: "Operator sign-in is unavailable from this host."},
	"501": {names: 1, optional: true, mode: true, fallback: "Unknown user mode."},
	"502": {fallback: "You cannot change another user's modes."},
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
	refused, known := commandErrors[m.Command]
	if (known || m.Command == "FAIL") && s.connectAnswer(m) {
		return
	}
	asked := s.askedFor(m)
	line := Line{Time: time.Now(), Nick: m.Source, Kind: domain.KindNotice, Quiet: true}
	switch m.Command {
	case "FAIL", "WARN", "NOTE":
		if len(m.Params) < 3 {
			return
		}
		if m.Command == "FAIL" {
			line.Kind = domain.KindError
		}
		code, reason := plainNames(m.Params[1:2], false), m.Params[len(m.Params)-1]
		if blank(reason) {
			reason = code
		} else if code != "" {
			reason = strings.TrimSpace(reason) + string(rune(codeReset)) + " (" + code + ")"
		}
		line.Text, line.Style = refusal(plainNames(m.Params[:1], false), reason)
	case "303":
		line.Text = "None of those nicknames are online."
		if online := strings.TrimSpace(strings.Join(m.Params[1:], " ")); online != "" {
			line.Text, line.Style = Styled("Online: " + online)
		}
	case "256", "257", "258", "259", "314", "351", "352", "364", "365", "369", "371", "374", "382", "391":
		line.Text, line.Style = Styled(strings.Join(m.Params[1:], " "))
	default:
		switch {
		case known:
			line.Kind = domain.KindError
			line.Text, line.Style = refusal(refused.read(m.Params[1:]))
			if m.Command == "442" && len(m.Params) > 1 {
				line.NotIn = m.Params[1]
			}
		case m.Command >= "200" && m.Command < "250" && numeric(m):
			line.Text, line.Style = Styled(strings.Join(m.Params[1:], " "))
		default:
			if shownAsTargetError(m) || mayRevealChannelKey(m) || !asked {
				return
			}
			line.Text, line.Style = Styled(strings.Join(m.Params[1:], " "))
		}
	}
	if line.Text != "" {
		s.sink.Line(line)
	}
}

func (e commandError) read(params []string) (name, reason string) {
	required := e.names
	if e.optional {
		required = 0
	}
	names := params
	if last := len(params) - 1; last >= required || last >= 0 && strings.Contains(params[last], " ") {
		names, reason = params[:last], params[last]
	}
	if blank(reason) {
		reason = e.fallback
	}
	return plainNames(names[:min(len(names), e.names)], e.mode), reason
}

func plainNames(params []string, mode bool) string {
	var names []string
	for _, param := range params {
		if words := strings.Fields(Plain(param)); len(words) > 0 && (mode || words[0] != "*") {
			names = append(names, words[0])
		}
	}
	return strings.Join(names, " ")
}

func blank(raw string) bool { return strings.TrimSpace(Plain(raw)) == "" }

func refusal(name, reason string) (string, []domain.Span) {
	raw := strings.TrimSpace(reason)
	if name != "" {
		raw = name + ": " + raw
	}
	text, style := Styled(raw)
	return shortened(text, style, maxRefusalLength)
}

func shortened(text string, style []domain.Span, limit int) (string, []domain.Span) {
	if utf8.RuneCountInString(text) <= limit {
		return text, style
	}
	text = string([]rune(text)[:limit-1])
	left := len(text)
	for index, span := range style {
		if left <= len(span.Text) {
			style[index].Text = span.Text[:left] + "…"
			style = style[:index+1]
			break
		}
		left -= len(span.Text)
	}
	return text + "…", style
}
