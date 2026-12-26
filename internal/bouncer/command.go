package bouncer

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
)

type commandKind int

const (
	commandSay commandKind = iota
	commandAction
	commandMessage
	commandJoin
	commandPart
	commandQuote
	commandModerate
	commandNotice
	commandNick
	commandWhois
	commandAway
	commandIgnore
	commandUnignore
	commandList
	commandOpenQuery
	commandCloseQuery
)

// speaks reports whether a command changes something on the IRC network.
func (k commandKind) speaks() bool { return k <= commandNick }

type command struct {
	kind   commandKind
	target string
	text   string
	key    string
	opens  bool
	here   bool
	action moderation.Action
}

var listVerbs = map[string]moderation.Kind{"ban": moderation.Ban, "unban": moderation.Unban, "quiet": moderation.Quiet, "unquiet": moderation.Unquiet}

var rankVerbs = map[string]moderation.Kind{"op": moderation.Op, "deop": moderation.Deop, "voice": moderation.Voice, "devoice": moderation.Devoice}

type modeLetter struct {
	on, off moderation.Kind
	aimed   bool
}

var modeLetters = map[byte]modeLetter{
	'm': {moderation.Moderated, moderation.Moderated, false},
	'i': {moderation.InviteOnly, moderation.InviteOnly, false},
	't': {moderation.TopicLock, moderation.TopicLock, false},
	'k': {moderation.Key, moderation.Key, false},
	'l': {moderation.Limit, moderation.Limit, false},
	'b': {moderation.Ban, moderation.Unban, true},
	'e': {"", moderation.Unexempt, true},
	'I': {"", moderation.Uninvex, true},
	'o': {moderation.Op, moderation.Deop, true},
	'v': {moderation.Voice, moderation.Devoice, true},
}

const (
	masked        = "••••••"
	maxNickLength = 64
	maxAwayLength = 300
)

var secretVerbs = []string{"identify", "register", "ghost", "recover", "release", "regain", "login", "auth"}

// cutChannels splits a comma-separated list of channels from the text after
// it and gives each channel its prefix. The list goes on after a comma and a
// space when another channel follows. An empty place before the last channel
// stays, so each key still goes to its own channel.
func cutChannels(text string) (names, rest string, unfinished bool) {
	names, rest, _ = strings.Cut(text, " ")
	rest = strings.TrimSpace(rest)
	for strings.HasSuffix(names, ",") && domain.IsChannelName(rest) {
		next, after, _ := strings.Cut(rest, " ")
		names, rest = names+next, strings.TrimSpace(after)
	}
	unfinished = strings.HasSuffix(names, ",") && rest != ""
	channels := strings.Split(strings.TrimRight(names, ","), ",")
	for i, name := range channels {
		if name != "" && !domain.IsChannelName(name) {
			channels[i] = "#" + name
		}
	}
	return strings.Join(channels, ","), rest, unfinished
}

func operatorInput(text string) bool {
	text = strings.TrimSpace(text)
	for verb := range strings.FieldsSeq(text) {
		return strings.EqualFold(verb, "/oper") ||
			(strings.EqualFold(verb, "/raw") || strings.EqualFold(verb, "/quote")) && ircconn.IsOperatorLine(text[len(verb):])
	}
	return false
}

func parseCommand(text string, buffer domain.Buffer) (command, error) {
	if operatorInput(text) {
		return command{}, fmt.Errorf("%w: %w", ErrInvalid, ircconn.ErrOperatorPrompt)
	}
	if literal, escaped := strings.CutPrefix(text, "//"); escaped {
		return say(buffer, "/"+literal)
	}
	if !strings.HasPrefix(text, "/") {
		return say(buffer, text)
	}
	line := text[1:]
	verb, rest, _ := strings.Cut(line, " ")
	name := strings.ToLower(verb)
	rest = strings.TrimSpace(rest)
	singleLine := line
	switch name {
	case "me":
		singleLine = verb
	case "msg", "query", "notice":
		if target, _, ok := strings.Cut(rest, " "); ok {
			singleLine = target
		}
	}
	if strings.ContainsRune(line, '\x00') || strings.ContainsAny(singleLine, "\r\n") {
		return command{}, fmt.Errorf("%w: a raw line is one line of text", ErrInvalid)
	}
	if !validVerb(verb) {
		return command{}, fmt.Errorf("%w: write a command after / or start with // to send a literal slash", ErrInvalid)
	}
	switch name {
	case "me":
		if rest == "" || buffer.Kind == domain.BufferServer {
			return command{}, fmt.Errorf("%w: /me needs words, in a channel or a private chat", ErrInvalid)
		}
		return command{kind: commandAction, target: buffer.Name, text: rest}, nil
	case "query":
		if rest == "" && buffer.Kind == domain.BufferQuery {
			return command{kind: commandOpenQuery, target: buffer.Name}, nil
		}
		target, _, withMessage := strings.Cut(rest, " ")
		if !withMessage {
			if target == "" || domain.IsChannelName(target) || strings.ContainsAny(target, " ,*?!@:\r\n\x00\t") {
				return command{}, fmt.Errorf("%w: write /query and a nickname", ErrInvalid)
			}
			return command{kind: commandOpenQuery, target: target}, nil
		}
		fallthrough
	case "msg":
		target, words, _ := strings.Cut(rest, " ")
		words = strings.TrimSpace(words)
		if target == "" || words == "" {
			return command{}, fmt.Errorf("%w: write /msg, a nick or a channel, then the message", ErrInvalid)
		}
		if strings.Contains(target, ",") {
			return command{}, fmt.Errorf("%w: /msg goes to one nick or channel at a time", ErrInvalid)
		}
		return command{kind: commandMessage, target: target, text: words, opens: name == "query"}, nil
	case "close":
		if buffer.Kind != domain.BufferQuery || rest != "" {
			return command{}, fmt.Errorf("%w: use /close in a private chat", ErrInvalid)
		}
		return command{kind: commandCloseQuery}, nil
	case "notice":
		target, words, _ := strings.Cut(rest, " ")
		words = strings.TrimSpace(words)
		if target == "" || words == "" || strings.Contains(target, ",") {
			return command{}, fmt.Errorf("%w: write /notice, one nick or channel, then the message", ErrInvalid)
		}
		return command{kind: commandNotice, target: target, text: words}, nil
	case "nick":
		if rest == "" || len(rest) > maxNickLength || strings.ContainsAny(rest, " ,*?!@\r\n") {
			return command{}, fmt.Errorf("%w: write /nick and the new nick, without spaces", ErrInvalid)
		}
		return command{kind: commandNick, target: rest}, nil
	case "whois":
		nick, _, _ := strings.Cut(rest, " ")
		if nick == "" && buffer.Kind == domain.BufferQuery {
			nick = buffer.Name
		}
		if nick == "" || len(nick) > maxNickLength || strings.ContainsAny(nick, ",*?!@\r\n") {
			return command{}, fmt.Errorf("%w: write /whois and a nick", ErrInvalid)
		}
		return command{kind: commandWhois, target: nick}, nil
	case "away":
		if len(rest) > maxAwayLength || strings.ContainsAny(rest, "\r\n") {
			return command{}, fmt.Errorf("%w: an away message is one line of at most %d characters", ErrInvalid, maxAwayLength)
		}
		return command{kind: commandAway, text: cmp.Or(rest, "Away")}, nil
	case "back":
		return command{kind: commandAway}, nil
	case "ignore", "unignore":
		kind := commandIgnore
		if strings.EqualFold(verb, "unignore") {
			kind = commandUnignore
		}
		if rest == "" && kind == commandIgnore {
			return command{kind: kind}, nil
		}
		mask, valid := ircconn.NormalMask(rest)
		if !valid {
			return command{}, fmt.Errorf("%w: write /%s and a nick or a mask, such as /%[2]s troll or /%[2]s *!*@host.example", ErrInvalid, strings.ToLower(verb))
		}
		return command{kind: kind, target: mask}, nil
	case "list":
		if len(rest) > maxNickLength || strings.ContainsAny(rest, " \r\n") {
			return command{}, fmt.Errorf("%w: write /list, or /list and one pattern, such as /list *linux*", ErrInvalid)
		}
		return command{kind: commandList, text: rest}, nil
	case "join", "j":
		names, key, unfinished := cutChannels(rest)
		if names == "" {
			return command{}, fmt.Errorf("%w: write /join and a channel", ErrInvalid)
		}
		if unfinished {
			return command{}, fmt.Errorf("%w: write # before each channel after a space, such as /join #ops, #help", ErrInvalid)
		}
		return command{kind: commandJoin, target: names, key: key}, nil
	case "part", "leave":
		name, reason, here := buffer.Name, rest, true
		if domain.IsChannelName(rest) {
			name, reason, _ = cutChannels(rest)
			here = false
		}
		if !domain.IsChannelName(name) {
			return command{}, fmt.Errorf("%w: write /part and the channel to leave", ErrInvalid)
		}
		return command{kind: commandPart, target: name, text: reason, here: here}, nil
	case "kick", "k", "kickban", "kb":
		nick, reason, _ := strings.Cut(rest, " ")
		action := moderation.Action{Kind: moderation.Kick, Nick: nick, Reason: strings.TrimSpace(reason)}
		if banning := strings.ToLower(verb); banning == "kickban" || banning == "kb" {
			action.Kind, action.Kick = moderation.Ban, true
		}
		return moderate(buffer, verb, action)
	case "ban", "unban", "quiet", "unquiet":
		who, _, _ := strings.Cut(rest, " ")
		action := moderation.Action{Kind: listVerbs[strings.ToLower(verb)], Nick: who}
		if strings.ContainsAny(who, "!@:$~*?") {
			action.Nick, action.Mask = "", who
		}
		return moderate(buffer, verb, action)
	case "op", "deop", "voice", "devoice":
		return moderate(buffer, verb, moderation.Action{Kind: rankVerbs[strings.ToLower(verb)], Nick: strings.Join(strings.Fields(rest), " ")})
	case "topic", "t":
		if rest == "" {
			return command{}, fmt.Errorf("%w: write /topic and the new topic", ErrInvalid)
		}
		return moderate(buffer, verb, moderation.Action{Kind: moderation.Topic, Text: rest})
	case "mode":
		return modeCommand(buffer, rest)
	case "invite":
		nick, channel, _ := strings.Cut(rest, " ")
		if channel = strings.TrimSpace(channel); domain.IsChannelName(channel) {
			return command{kind: commandModerate, target: channel, action: moderation.Action{Kind: moderation.Invite, Nick: nick}}, nil
		}
		return moderate(buffer, verb, moderation.Action{Kind: moderation.Invite, Nick: nick})
	case "quote", "raw":
		if rest == "" {
			return command{}, fmt.Errorf("%w: write /quote and the line to send", ErrInvalid)
		}
		return command{kind: commandQuote, text: strings.TrimLeft(line[len(verb):], " ")}, nil
	}
	return command{kind: commandQuote, text: strings.ToUpper(verb) + line[len(verb):]}, nil
}

func validVerb(verb string) bool {
	for i, ch := range verb {
		if ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' {
			continue
		}
		if i > 0 && (ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			continue
		}
		return false
	}
	return verb != ""
}

func modeCommand(buffer domain.Buffer, rest string) (command, error) {
	words := strings.Fields(rest)
	if len(words) > 1 && !strings.ContainsAny(words[0][:1], "+-") && !domain.IsChannelName(words[0]) {
		return command{kind: commandQuote, text: "MODE " + strings.Join(words, " ")}, nil
	}
	channel := buffer.Name
	if len(words) > 0 && !strings.HasPrefix(words[0], "+") && domain.IsChannelName(words[0]) {
		channel, words = words[0], words[1:]
	} else if buffer.Kind != domain.BufferChannel {
		return command{}, fmt.Errorf("%w: /mode works in a channel", ErrInvalid)
	}
	raw := strings.TrimSpace("MODE " + channel + " " + strings.Join(words, " "))
	if len(words) == 0 || len(words[0]) != 2 || words[0][0] != '+' && words[0][0] != '-' {
		return command{}, fmt.Errorf("%w: write /mode and one change, such as /mode +m or /mode +l 50. To send it as it is, type /quote %s", ErrInvalid, raw)
	}
	on, letter := words[0][0] == '+', words[0][1]
	argument := strings.Join(words[1:], " ")
	known, found := modeLetters[letter]
	kind := known.off
	if on {
		kind = known.on
	}
	if !found || kind == "" {
		return command{}, fmt.Errorf("%w: blabbrr does not set %s itself. To send it as it is, type /quote %s", ErrInvalid, words[0], raw)
	}
	action := moderation.Action{Kind: kind, On: on, Text: argument}
	if known.aimed {
		action = moderation.Action{Kind: kind, Nick: argument}
		if strings.ContainsAny(argument, "!@:$~*?") {
			action.Nick, action.Mask = "", argument
		}
	}
	return command{kind: commandModerate, target: channel, action: action}, nil
}

func moderate(buffer domain.Buffer, verb string, action moderation.Action) (command, error) {
	if buffer.Kind != domain.BufferChannel {
		return command{}, fmt.Errorf("%w: /%s works in a channel", ErrInvalid, strings.ToLower(verb))
	}
	return command{kind: commandModerate, target: buffer.Name, action: action}, nil
}

func say(buffer domain.Buffer, text string) (command, error) {
	if buffer.Kind == domain.BufferServer {
		return command{}, fmt.Errorf("%w: the server buffer takes commands, such as /msg NickServ help or /join #channel", ErrNotSendable)
	}
	return command{kind: commandSay, target: buffer.Name, text: text}, nil
}

func withoutSecrets(text string) string {
	verb, rest, found := strings.Cut(strings.TrimSpace(text), " ")
	for _, secret := range secretVerbs {
		if found && strings.EqualFold(verb, secret) && strings.TrimSpace(rest) != "" {
			return verb + " " + masked
		}
	}
	return text
}
