package ircconn

import (
	"maps"
	"slices"
	"strings"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	defaultChanModes = "beI,k,l,imnpst"
	defaultPrefix    = "(ov)@+"
)

// isupport keeps every RPL_ISUPPORT token in the order the server first sent
// it. Unlike ircevent, it follows changes the server sends after sign-in.
type isupport struct {
	order  []string
	values map[string]string
}

func (i *isupport) apply(params []string) {
	if i.values == nil {
		i.values = make(map[string]string)
	}
	for _, token := range params {
		if name, negated := strings.CutPrefix(token, "-"); negated {
			delete(i.values, name)
			i.order = slices.DeleteFunc(i.order, func(each string) bool { return each == name })
			continue
		}
		name, value, _ := strings.Cut(token, "=")
		if name == "" {
			continue
		}
		if _, known := i.values[name]; !known {
			i.order = append(i.order, name)
		}
		i.values[name] = value
	}
}

func (i isupport) tokens() []string {
	tokens := make([]string, 0, len(i.order))
	for _, name := range i.order {
		if value := i.values[name]; value != "" {
			tokens = append(tokens, name+"="+value)
		} else {
			tokens = append(tokens, name)
		}
	}
	return tokens
}

func (i isupport) deniesAllClientTags() bool {
	denied := strings.Split(i.values["CLIENTTAGDENY"], ",")
	return slices.Contains(denied, "*") && !slices.ContainsFunc(denied, func(tag string) bool { return strings.HasPrefix(tag, "-") })
}

func (i isupport) modeKinds() modeKinds {
	chanModes := defaultChanModes
	if value, ok := i.values["CHANMODES"]; ok {
		chanModes = value
	}
	prefix := defaultPrefix
	if value, ok := i.values["PREFIX"]; ok {
		prefix = value
	}
	kinds := strings.SplitN(chanModes, ",", 4)
	for len(kinds) < 4 {
		kinds = append(kinds, "")
	}
	ranks, _, _ := strings.Cut(strings.TrimPrefix(prefix, "("), ")")
	return modeKinds{list: kinds[0], always: kinds[1], whenSet: kinds[2], ranks: ranks}
}

type modeKinds struct {
	list, always, whenSet, ranks string
}

// channelModes holds the modes of each joined channel, keyed by folded name.
// Lists and member ranks live elsewhere, so only settings are kept.
type channelModes map[string]map[byte]string

func (m channelModes) apply(channel string, kinds modeKinds, changes string, args []string, reset bool) channelModes {
	if m == nil {
		m = make(channelModes)
	}
	folded := domain.Fold(channel)
	set := m[folded]
	if set == nil || reset {
		set = make(map[byte]string)
		m[folded] = set
	}
	next := func() string {
		if len(args) == 0 {
			return ""
		}
		arg := args[0]
		args = args[1:]
		return arg
	}
	adding := true
	for index := range len(changes) {
		letter := changes[index]
		switch {
		case letter == '+' || letter == '-':
			adding = letter == '+'
		case strings.IndexByte(kinds.ranks, letter) >= 0, strings.IndexByte(kinds.list, letter) >= 0:
			next()
		case strings.IndexByte(kinds.always, letter) >= 0:
			arg := next()
			if adding {
				set[letter] = arg
			} else {
				delete(set, letter)
			}
		case strings.IndexByte(kinds.whenSet, letter) >= 0:
			if adding {
				set[letter] = next()
			} else {
				delete(set, letter)
			}
		case adding:
			set[letter] = ""
		default:
			delete(set, letter)
		}
	}
	return m
}

func (m channelModes) describe(channel string) (string, []string, bool) {
	set, known := m[domain.Fold(channel)]
	if !known {
		return "", nil, false
	}
	letters := slices.Sorted(maps.Keys(set))
	var args []string
	for _, letter := range letters {
		if arg := set[letter]; arg != "" {
			args = append(args, arg)
		}
	}
	return "+" + string(letters), args, true
}

// ISupport returns the RPL_ISUPPORT tokens of the current connection, as
// NAME or NAME=VALUE, in the order the server first sent them.
func (s *Session) ISupport() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isupport.tokens()
}

type ServerSupport struct {
	Online     bool
	ClientTags bool
	Tokens     []string
}

func (s *Session) ServerSupport() ServerSupport {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.registered {
		return ServerSupport{}
	}
	return ServerSupport{Online: true, ClientTags: s.caps[tagsCap] && !s.isupport.deniesAllClientTags(), Tokens: s.isupport.tokens()}
}

// Capabilities returns the capabilities negotiated on the current connection.
func (s *Session) Capabilities() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for name, enabled := range s.caps {
		if enabled {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// ChannelModes returns the settings of a joined channel the way
// RPL_CHANNELMODEIS gives them, such as "+knt" and the key. They are known
// once the server has answered a MODE query for the channel on this
// connection, and follow every change after that.
func (s *Session) ChannelModes(channel string) (string, []string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.modes.describe(channel)
}

func (s *Session) onVersion(message ircmsg.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	server := domain.Fold(message.Source)
	if !s.registered || server == s.topics.server {
		return
	}
	if s.otherServers == nil {
		s.otherServers = make(map[string]bool)
	}
	s.otherServers[server] = true
}

func (s *Session) onSupport(message ircmsg.Message) {
	if len(message.Params) < 2 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.otherServers[domain.Fold(message.Source)] {
		return
	}
	s.isupport.apply(message.Params[1 : len(message.Params)-1])
}

func (s *Session) onChannelModes(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modes = s.modes.apply(message.Params[1], s.isupport.modeKinds(), message.Params[2], message.Params[3:], true)
}

func (s *Session) changeModes(channel, changes string, args []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, joined := s.modes[domain.Fold(channel)]; joined {
		s.modes = s.modes.apply(channel, s.isupport.modeKinds(), changes, args, false)
	}
}

func (s *Session) forgetModes(channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.modes, domain.Fold(channel))
}

// Channels returns the channels the current connection has joined, sorted.
func (s *Session) Channels() []string {
	return s.roster.Channels()
}
