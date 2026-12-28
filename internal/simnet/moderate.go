package simnet

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	listModes     = "beI"
	flagModes     = "imnpst"
	quietPrefix   = "~q:"
	accountPrefix = "~a:"
	listLimit     = 100
)

var standings = map[byte]int{'q': 5, 'a': 4, 'o': 3, 'h': 2, 'v': 1}

var setterNeeds = map[byte]int{'q': 5, 'a': 5, 'o': 3, 'h': 3, 'v': 2}

func sourceOf(nick string) string {
	if strings.Contains(nick, ".") {
		return nick
	}
	lower := strings.ToLower(nick)
	return nick + "!" + lower + "@" + lower + ".sim"
}

func (ch *channel) standing(nick string) int {
	best := 0
	for _, symbol := range []byte(ch.roles[domain.Fold(nick)]) {
		if index := strings.IndexByte(roleSymbols, symbol); index >= 0 {
			best = max(best, standings[roleModes[index]])
		}
	}
	return best
}

func (ch *channel) setRole(folded string, letter byte, adding bool) bool {
	index := strings.IndexByte(roleModes, letter)
	symbol := roleSymbols[index : index+1]
	before := ch.roles[folded]
	held := strings.ReplaceAll(before, symbol, "")
	if adding {
		held += symbol
	}
	ranked := []byte(held)
	slices.SortFunc(ranked, func(a, b byte) int { return strings.IndexByte(roleSymbols, a) - strings.IndexByte(roleSymbols, b) })
	ch.roles[folded] = string(ranked)
	return ch.roles[folded] != before
}

func (ch *channel) matches(entry, nick, account string) bool {
	if signedIn, byAccount := strings.CutPrefix(strings.ToLower(entry), accountPrefix); byAccount {
		return account != "" && signedIn == strings.ToLower(account)
	}
	matched, err := path.Match(strings.ToLower(entry), strings.ToLower(sourceOf(nick)))
	return err == nil && matched
}

func (ch *channel) banned(nick, account string) bool {
	return slices.ContainsFunc(ch.lists['b'], func(entry string) bool {
		return !strings.HasPrefix(entry, quietPrefix) && ch.matches(entry, nick, account)
	})
}

func (ch *channel) silenced(nick, account string) bool {
	if ch.standing(nick) >= standings['v'] {
		return false
	}
	return ch.flagSet('m') || slices.ContainsFunc(ch.lists['b'], func(entry string) bool {
		return ch.matches(strings.TrimPrefix(entry, quietPrefix), nick, account)
	})
}

func (s *Server) grantAccessLocked(ch *channel, nick string) {
	folded := domain.Fold(nick)
	for _, letter := range []byte(ch.access[folded]) {
		if strings.IndexByte(roleModes, letter) >= 0 && ch.setRole(folded, letter, true) {
			s.broadcastLocked(ch, nil, "ChanServ", "MODE", ch.name, "+"+string(letter), nick)
		}
	}
}

// RequireInvites lets only people with an invite into a channel from now on.
func (s *Server) RequireInvites(channelName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channelLocked(channelName)
	ch.inviteOnly = true
	s.broadcastLocked(ch, nil, "ChanServ", "MODE", ch.name, "+i")
}

func (s *Server) existingLocked(c *client, name string) (*channel, bool) {
	ch, known := s.channels[domain.Fold(name)]
	if !known {
		s.numericLocked(c, "403", name, "No such channel")
		return nil, false
	}
	if _, member := ch.members[domain.Fold(c.nick)]; !member {
		s.numericLocked(c, "442", ch.name, "You're not on that channel")
		return nil, false
	}
	return ch, true
}

func (s *Server) kickLocked(c *client, params []string) {
	if len(params) < 2 {
		s.numericLocked(c, "461", "KICK", "Not enough parameters")
		return
	}
	ch, ok := s.existingLocked(c, params[0])
	if !ok {
		return
	}
	folded := domain.Fold(params[1])
	target, present := ch.members[folded]
	if !present {
		s.numericLocked(c, "441", params[1], ch.name, "They aren't on that channel")
		return
	}
	mine, theirs := ch.standing(c.nick), ch.standing(target)
	if mine < standings['h'] || theirs > mine || theirs >= standings['o'] && mine < standings['o'] {
		s.numericLocked(c, "482", ch.name, "You're not channel operator")
		return
	}
	reason := c.nick
	if len(params) > 2 && params[2] != "" {
		reason = params[2]
	}
	s.broadcastLocked(ch, nil, c.nick, "KICK", ch.name, target, reason)
	delete(ch.members, folded)
	delete(ch.roles, folded)
}

func (s *Server) inviteLocked(c *client, params []string) {
	if len(params) < 2 {
		s.numericLocked(c, "461", "INVITE", "Not enough parameters")
		return
	}
	ch, ok := s.existingLocked(c, params[1])
	if !ok {
		return
	}
	if ch.inviteOnly && ch.standing(c.nick) < standings['h'] {
		s.numericLocked(c, "482", ch.name, "You're not channel operator")
		return
	}
	folded := domain.Fold(params[0])
	recipient := s.clientLocked(params[0])
	if _, ghost := s.ghosts[folded]; recipient == nil && !ghost {
		s.numericLocked(c, "401", params[0], "No such nick/channel")
		return
	}
	if _, member := ch.members[folded]; member {
		s.numericLocked(c, "443", params[0], ch.name, "is already on channel")
		return
	}
	ch.invited[folded] = true
	s.numericLocked(c, "341", params[0], ch.name)
	if recipient != nil {
		s.sendLocked(recipient, c.nick, "INVITE", recipient.nick, ch.name)
	}
	s.inviteNotifyLocked(ch, c.nick, params[0])
}

func (s *Server) modeLocked(c *client, params []string) {
	if !domain.IsChannelName(params[0]) {
		if c.operator && domain.Fold(params[0]) == domain.Fold(c.nick) && len(params) == 2 && params[1] == "-o" {
			c.operator = false
			s.sendLocked(c, "", "MODE", c.nick, "-o")
		}
		return
	}
	ch, ok := s.existingLocked(c, params[0])
	if !ok {
		return
	}
	if len(params) == 1 {
		s.numericLocked(c, "324", append([]string{ch.name}, ch.modes()...)...)
		return
	}
	if letter := strings.TrimPrefix(params[1], "+"); len(params) == 2 && len(letter) == 1 && strings.Contains(listModes, letter) {
		s.listLocked(c, ch, letter[0])
		return
	}
	mine := ch.standing(c.nick)
	arguments := params[2:]
	next := func() (string, bool) {
		if len(arguments) == 0 {
			return "", false
		}
		argument := arguments[0]
		arguments = arguments[1:]
		return argument, true
	}
	var changed strings.Builder
	var changedArguments []string
	adding, sign := true, byte(0)
	note := func(letter byte, argument ...string) {
		if want := map[bool]byte{true: '+', false: '-'}[adding]; sign != want {
			sign = want
			changed.WriteByte(sign)
		}
		changed.WriteByte(letter)
		changedArguments = append(changedArguments, argument...)
	}
	for _, letter := range []byte(params[1]) {
		switch {
		case letter == '+' || letter == '-':
			adding = letter == '+'
		case strings.IndexByte(roleModes, letter) >= 0:
			nick, given := next()
			if !given {
				continue
			}
			if mine < setterNeeds[letter] {
				s.numericLocked(c, "482", ch.name, "You're not channel operator")
				continue
			}
			folded := domain.Fold(nick)
			target, present := ch.members[folded]
			if !present {
				s.numericLocked(c, "441", nick, ch.name, "They aren't on that channel")
				continue
			}
			if ch.setRole(folded, letter, adding) {
				note(letter, target)
			}
		case strings.IndexByte(listModes, letter) >= 0:
			entry, given := next()
			if !given {
				s.listLocked(c, ch, letter)
				continue
			}
			if mine < standings['h'] {
				s.numericLocked(c, "482", ch.name, "You're not channel operator")
				continue
			}
			if s.changeListLocked(c, ch, letter, entry, adding) {
				note(letter, entry)
			}
		case letter == 'k':
			argument, given := next()
			switch {
			case mine < standings['h']:
				s.numericLocked(c, "482", ch.name, "You're not channel operator")
			case adding && given && argument != "" && argument != ch.key:
				ch.key = argument
				note('k', argument)
			case !adding && ch.key != "":
				ch.key = ""
				note('k', "*")
			}
		case letter == 'l':
			argument := ""
			if adding {
				argument, _ = next()
			}
			limit, err := strconv.Atoi(argument)
			switch {
			case mine < standings['h']:
				s.numericLocked(c, "482", ch.name, "You're not channel operator")
			case adding && err == nil && limit > 0 && limit != ch.limit:
				ch.limit = limit
				note('l', strconv.Itoa(limit))
			case !adding && ch.limit > 0:
				ch.limit = 0
				note('l')
			}
		case strings.IndexByte(flagModes, letter) >= 0:
			if mine < standings['h'] {
				s.numericLocked(c, "482", ch.name, "You're not channel operator")
				continue
			}
			if ch.setFlag(letter, adding) {
				note(letter)
			}
		default:
			s.numericLocked(c, "472", string(letter), "is unknown mode char to me")
		}
	}
	if changed.Len() > 0 {
		s.broadcastLocked(ch, nil, c.nick, "MODE", append([]string{ch.name, changed.String()}, changedArguments...)...)
	}
}

func (s *Server) changeListLocked(c *client, ch *channel, letter byte, entry string, adding bool) bool {
	list := ch.lists[letter]
	at := slices.IndexFunc(list, func(each string) bool { return strings.EqualFold(each, entry) })
	switch {
	case adding && at >= 0, !adding && at < 0:
		return false
	case adding && len(list) >= listLimit:
		s.numericLocked(c, "478", ch.name, entry, "Channel list is full")
		return false
	case adding:
		ch.lists[letter] = append(list, entry)
	default:
		ch.lists[letter] = slices.Delete(list, at, at+1)
	}
	return true
}

func (s *Server) listLocked(c *client, ch *channel, letter byte) {
	codes := map[byte][2]string{'b': {"367", "368"}, 'e': {"348", "349"}, 'I': {"346", "347"}}[letter]
	for _, entry := range ch.lists[letter] {
		s.numericLocked(c, codes[0], ch.name, entry, "ChanServ", "0")
	}
	s.numericLocked(c, codes[1], ch.name, "End of channel list")
}

func (ch *channel) modes() []string {
	changes := "+" + ch.flags()
	var arguments []string
	if ch.key != "" {
		changes += "k"
		arguments = append(arguments, ch.key)
	}
	if ch.limit > 0 {
		changes += "l"
		arguments = append(arguments, strconv.Itoa(ch.limit))
	}
	return append([]string{changes}, arguments...)
}

func (ch *channel) flags() string {
	var set []byte
	for _, letter := range []byte(flagModes) {
		if ch.flagSet(letter) {
			set = append(set, letter)
		}
	}
	return string(set)
}

func (ch *channel) flagSet(letter byte) bool {
	switch letter {
	case 'i':
		return ch.inviteOnly
	case 't':
		return ch.topicLocked
	}
	return strings.IndexByte(ch.otherFlags, letter) >= 0
}

func (ch *channel) setFlag(letter byte, adding bool) bool {
	if ch.flagSet(letter) == adding {
		return false
	}
	switch letter {
	case 'i':
		ch.inviteOnly = adding
	case 't':
		ch.topicLocked = adding
	default:
		if adding {
			ch.otherFlags += string(letter)
		} else {
			ch.otherFlags = strings.ReplaceAll(ch.otherFlags, string(letter), "")
		}
	}
	return true
}
