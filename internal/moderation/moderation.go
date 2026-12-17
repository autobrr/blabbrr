package moderation

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	ErrRefused  = errors.New("moderation: refused")
	ErrNoAnswer = errors.New("moderation: no answer")
)

type Kind string

const (
	Kick    Kind = "kick"
	Ban     Kind = "ban"
	Unban   Kind = "unban"
	Quiet   Kind = "quiet"
	Unquiet Kind = "unquiet"
	Op      Kind = "op"
	Deop    Kind = "deop"
	Voice   Kind = "voice"
	Devoice Kind = "devoice"
	Topic   Kind = "topic"
	Invite  Kind = "invite"

	Moderated  Kind = "moderated"
	InviteOnly Kind = "inviteOnly"
	TopicLock  Kind = "topicLock"
	Key        Kind = "key"
	Limit      Kind = "limit"
	Unexempt   Kind = "unexempt"
	Uninvex    Kind = "uninvex"
)

type Reach string

const (
	ReachNick    Reach = "nick"
	ReachHost    Reach = "host"
	ReachAccount Reach = "account"
)

type Action struct {
	Kind   Kind   `json:"kind"`
	Nick   string `json:"nick,omitempty"`
	Mask   string `json:"mask,omitempty"`
	Reach  Reach  `json:"reach,omitempty"`
	Kick   bool   `json:"kick,omitzero"`
	On     bool   `json:"on,omitzero"`
	Reason string `json:"reason,omitempty"`
	Text   string `json:"text,omitempty"`
	Sealed bool   `json:"sealed,omitzero"`
}

type Person struct {
	Host    string
	Account string
	Roles   []domain.Role
	Present bool
}

type Seat struct {
	Channel string
	Joined  bool
	Me      domain.Role
	Them    Person
}

type Server struct {
	ranks     string
	lists     string
	keyed     string
	limited   string
	flags     string
	extPrefix string
	extTypes  string
	extban    bool
	topicLen  int
	keyLen    int
}

func ServerFrom(isupport map[string]string) Server {
	prefix := cmp.Or(isupport["PREFIX"], "(ov)@+")
	ranks, _, _ := strings.Cut(strings.TrimPrefix(prefix, "("), ")")
	groups := append(strings.SplitN(cmp.Or(isupport["CHANMODES"], "beI,k,l,imnpst"), ",", 4), "", "", "")
	extPrefix, extTypes, extban := strings.Cut(isupport["EXTBAN"], ",")
	topicLen, _ := strconv.Atoi(isupport["TOPICLEN"])
	keyLen, _ := strconv.Atoi(isupport["KEYLEN"])
	return Server{
		ranks: ranks, lists: groups[0], keyed: groups[1], limited: groups[2], flags: groups[3],
		extPrefix: extPrefix, extTypes: extTypes, extban: extban, topicLen: topicLen, keyLen: keyLen,
	}
}

var standing = map[domain.Role]int{domain.RoleVoice: 1, domain.RoleHalfop: 2, domain.RoleOp: 3, domain.RoleAdmin: 4, domain.RoleOwner: 5}

type rule struct {
	need  domain.Role
	whom  string
	doing string
}

var rules = map[Kind]rule{
	Kick:       {domain.RoleHalfop, "Say who to kick.", "kick someone"},
	Ban:        {domain.RoleHalfop, "Say who to ban.", "ban someone"},
	Unban:      {domain.RoleHalfop, "Say whose ban to lift.", "lift a ban"},
	Quiet:      {domain.RoleHalfop, "Say who to quiet.", "quiet someone"},
	Unquiet:    {domain.RoleHalfop, "Say whose quiet to lift.", "lift a quiet"},
	Op:         {domain.RoleOp, "Say who should get op.", "give op"},
	Deop:       {domain.RoleOp, "Say who should lose op.", "take op"},
	Voice:      {domain.RoleHalfop, "Say who should get voice.", "give voice"},
	Devoice:    {domain.RoleHalfop, "Say who should lose voice.", "take voice"},
	Topic:      {"", "", "change the topic"},
	Invite:     {"", "Say who to invite.", "invite someone"},
	Moderated:  {domain.RoleHalfop, "", "change who may talk"},
	InviteOnly: {domain.RoleHalfop, "", "change who may join"},
	TopicLock:  {domain.RoleHalfop, "", "lock or unlock the topic"},
	Key:        {domain.RoleHalfop, "", "change the channel key"},
	Limit:      {domain.RoleHalfop, "", "change the user limit"},
	Unexempt:   {domain.RoleHalfop, "Say which exception to lift.", "lift an exception"},
	Uninvex:    {domain.RoleHalfop, "Say which invite exception to lift.", "lift an invite exception"},
}

var order = []Kind{Kick, Ban, Unban, Quiet, Unquiet, Op, Deop, Voice, Devoice, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit, Unexempt, Uninvex}

var listed = []Kind{Ban, Unban, Quiet, Unquiet, Unexempt, Uninvex}

var rankWords = map[domain.Role]string{
	domain.RoleOwner: "an owner", domain.RoleAdmin: "an admin", domain.RoleOp: "an operator", domain.RoleHalfop: "a half-operator", domain.RoleVoice: "voiced",
}

func (s Server) Powers(me domain.Role) []Kind {
	var powers []Kind
	for _, kind := range order {
		if s.supports(kind) && standing[me] >= standing[rules[kind].need] {
			powers = append(powers, kind)
		}
	}
	return powers
}

func (s Server) supports(kind Kind) bool {
	switch kind {
	case Op, Deop:
		return strings.IndexByte(s.ranks, 'o') >= 0
	case Voice, Devoice:
		return strings.IndexByte(s.ranks, 'v') >= 0
	case Quiet, Unquiet:
		_, ok := s.quietMode()
		return ok
	case Moderated, InviteOnly, TopicLock:
		return strings.IndexByte(s.flags, flagOf(kind)) >= 0
	case Key:
		return strings.IndexByte(s.keyed, 'k') >= 0
	case Limit:
		return strings.IndexByte(s.limited, 'l') >= 0
	case Unexempt:
		return strings.IndexByte(s.lists, 'e') >= 0
	case Uninvex:
		return strings.IndexByte(s.lists, 'I') >= 0
	case Kick, Ban, Unban, Topic, Invite:
	}
	return true
}

func flagOf(kind Kind) byte {
	switch kind {
	case Moderated:
		return 'm'
	case InviteOnly:
		return 'i'
	case TopicLock:
		return 't'
	case Kick, Ban, Unban, Quiet, Unquiet, Op, Deop, Voice, Devoice, Topic, Invite, Key, Limit, Unexempt, Uninvex:
	}
	return 0
}

func (s Server) AccountMasks() map[Kind]string {
	prefix, ok := s.accountPrefix()
	if !ok || strings.IndexByte(s.lists, 'b') < 0 {
		return nil
	}
	masks := make(map[Kind]string, 2)
	masks[Ban] = prefix
	if s.quietList() {
		masks[Quiet] = prefix
	}
	return masks
}

func (s Server) accountPrefix() (string, bool) {
	switch {
	case !s.extban:
		return "", false
	case s.extPrefix == "" && strings.IndexByte(s.extTypes, 'R') >= 0:
		return "R:", true
	case strings.IndexByte(s.extTypes, 'a') >= 0:
		return s.extPrefix + "a:", true
	}
	return "", false
}

func (s Server) quietMode() (func(mask string) (byte, string), bool) {
	if strings.IndexByte(s.lists, 'q') >= 0 && strings.IndexByte(s.ranks, 'q') < 0 {
		return func(mask string) (byte, string) { return 'q', mask }, true
	}
	if !s.extban || strings.IndexByte(s.lists, 'b') < 0 {
		return nil, false
	}
	for _, letter := range []byte{'q', 'm'} {
		if strings.IndexByte(s.extTypes, letter) >= 0 {
			return func(mask string) (byte, string) { return 'b', s.extPrefix + string(letter) + ":" + mask }, true
		}
	}
	return nil, false
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, args...))
}

func Sentence(err error) string {
	for _, sentinel := range []error{ErrRefused, ErrNoAnswer} {
		if detail, found := strings.CutPrefix(err.Error(), sentinel.Error()+": "); found && errors.Is(err, sentinel) {
			return detail
		}
	}
	return err.Error()
}

func (s Server) Plan(seat Seat, action Action) ([]Step, error) {
	rule, known := rules[action.Kind]
	switch {
	case action.Kind == "":
		return nil, refuse("Say what to do.")
	case !known:
		return nil, refuse("blabbrr does not know how to %s.", action.Kind)
	}
	if !s.supports(action.Kind) {
		if action.Kind == Quiet || action.Kind == Unquiet {
			return nil, refuse("This server has no way to quiet someone. Ban them instead.")
		}
		return nil, refuse("This server has no way to %s.", rule.doing)
	}
	if !seat.Joined {
		return nil, refuse("You are not in %s.", seat.Channel)
	}
	if standing[seat.Me] < standing[rule.need] {
		return nil, refuse("You need to be at least %s in %s to %s.", rankWords[rule.need], seat.Channel, rule.doing)
	}
	nick := strings.TrimSpace(action.Nick)
	masked := strings.TrimSpace(action.Mask) != "" && slices.Contains(listed, action.Kind)
	if nick == "" && rule.whom != "" && !masked {
		return nil, refuse("%s", rule.whom)
	}
	if strings.ContainsAny(nick, " ,:\r\n\x00") {
		return nil, refuse("%q is not a nick.", nick)
	}
	them := seat.Them
	if them.Present && outranks(them, seat.Me) && slices.Contains([]Kind{Kick, Ban, Quiet, Deop, Devoice}, action.Kind) {
		return nil, refuse("%s outranks you in %s.", nick, seat.Channel)
	}
	switch action.Kind {
	case Kick:
		if !them.Present {
			return nil, refuse("%s is not in %s.", nick, seat.Channel)
		}
		return []Step{kick(seat.Channel, nick, action.Reason)}, nil
	case Ban, Unban, Quiet, Unquiet, Unexempt, Uninvex:
		return s.listSteps(seat, action, nick)
	case Moderated, InviteOnly, TopicLock:
		return []Step{setting(seat.Channel, action.On, flagOf(action.Kind))}, nil
	case Key:
		return s.keySteps(seat.Channel, action)
	case Limit:
		return limitSteps(seat.Channel, action)
	case Op, Deop, Voice, Devoice:
		return s.rankSteps(seat, action.Kind, nick)
	case Topic:
		text := strings.TrimSpace(action.Text)
		if s.topicLen > 0 && utf8.RuneCountInString(text) > s.topicLen {
			return nil, refuse("A topic can be at most %d characters here.", s.topicLen)
		}
		if strings.ContainsAny(text, "\r\n\x00") {
			return nil, refuse("A topic has to be one line.")
		}
		return []Step{{Command: "TOPIC", Params: []string{seat.Channel, text}, channel: seat.Channel, silence: unconfirmed}}, nil
	case Invite:
		if them.Present {
			return nil, refuse("%s is already in %s.", nick, seat.Channel)
		}
		return []Step{{Command: "INVITE", Params: []string{nick, seat.Channel}, channel: seat.Channel, target: nick, silence: unconfirmed}}, nil
	}
	return nil, refuse("blabbrr does not know how to %s.", action.Kind)
}

func kick(channel, nick, reason string) Step {
	params := []string{channel, nick}
	if reason = strings.TrimSpace(reason); reason != "" {
		params = append(params, reason)
	}
	return Step{Command: "KICK", Params: params, channel: channel, target: nick, silence: unconfirmed}
}

func (s Server) listSteps(seat Seat, action Action, nick string) ([]Step, error) {
	mask, err := s.maskFor(action, seat.Them, nick)
	if err != nil {
		return nil, err
	}
	sign := byte('+')
	if slices.Contains([]Kind{Unban, Unquiet, Unexempt, Uninvex}, action.Kind) {
		sign = '-'
	}
	letter, sent := byte('b'), mask
	switch action.Kind {
	case Quiet, Unquiet:
		quiet, _ := s.quietMode()
		letter, sent = quiet(mask)
	case Unexempt:
		letter = 'e'
	case Uninvex:
		letter = 'I'
	case Kick, Ban, Unban, Op, Deop, Voice, Devoice, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit:
	}
	step := mode(seat.Channel, sign, letter, sent)
	step.silence = map[byte]string{'+': "The server did not confirm it. It may be set already.", '-': "The server did not confirm it. There may be nothing to lift."}[sign]
	steps := []Step{step}
	if action.Kind == Ban && action.Kick && seat.Them.Present {
		steps = append(steps, kick(seat.Channel, nick, action.Reason))
	}
	return steps, nil
}

func (s Server) maskFor(action Action, them Person, nick string) (string, error) {
	mask := strings.TrimSpace(action.Mask)
	switch {
	case mask != "":
		if strings.ContainsAny(mask, " \r\n") || strings.HasPrefix(mask, ":") {
			return "", refuse("%q is not a mask.", mask)
		}
	case action.Reach == ReachAccount:
		prefix, ok := s.AccountMasks()[action.Kind]
		switch {
		case !ok && action.Kind == Quiet:
			return "", refuse("This server cannot quiet by account.")
		case !ok:
			return "", refuse("This server cannot ban by account.")
		case them.Account == "":
			return "", refuse("blabbrr does not know which account %s is signed in to.", nick)
		}
		mask = prefix + them.Account
	case action.Reach == ReachHost:
		if them.Host == "" {
			return "", refuse("blabbrr does not know where %s connects from yet. Ban the nick instead.", nick)
		}
		mask = "*!*@" + them.Host
	default:
		mask = nick + "!*@*"
	}
	if strings.Trim(mask, "*?!@.") == "" {
		return "", refuse("%s would match everyone.", mask)
	}
	return mask, nil
}

func mode(channel string, sign, letter byte, arguments ...string) Step {
	step := Step{Command: "MODE", Params: append([]string{channel, string([]byte{sign, letter})}, arguments...), channel: channel, sign: sign, letter: letter, silence: unconfirmed}
	if len(arguments) > 0 {
		step.target = arguments[0]
	}
	return step
}

func setting(channel string, on bool, letter byte, arguments ...string) Step {
	sign := map[bool]byte{true: '+', false: '-'}[on]
	step := mode(channel, sign, letter, arguments...)
	step.silence = map[bool]string{true: "The server did not confirm it. It may be on already.", false: "The server did not confirm it. It may be off already."}[on]
	return step
}

func KeyAfter(action Action) string {
	if !action.On {
		return ""
	}
	return strings.TrimSpace(action.Text)
}

func (s Server) keySteps(channel string, action Action) ([]Step, error) {
	key := strings.TrimSpace(action.Text)
	if !action.On {
		return []Step{setting(channel, false, 'k', cmp.Or(key, "*"))}, nil
	}
	switch {
	case key == "":
		return nil, refuse("Say what the key should be.")
	case strings.ContainsAny(key, " ,\r\n\x00") || strings.HasPrefix(key, ":"):
		return nil, refuse("A key cannot have spaces or commas, or start with a colon.")
	case s.keyLen > 0 && len(key) > s.keyLen:
		return nil, refuse("A key can be at most %d characters here.", s.keyLen)
	}
	return []Step{setting(channel, true, 'k', key)}, nil
}

func limitSteps(channel string, action Action) ([]Step, error) {
	if !action.On {
		return []Step{setting(channel, false, 'l')}, nil
	}
	limit, err := strconv.Atoi(strings.TrimSpace(action.Text))
	if err != nil || limit < 1 {
		return nil, refuse("A user limit has to be a whole number above zero.")
	}
	return []Step{setting(channel, true, 'l', strconv.Itoa(limit))}, nil
}

type rankChange struct {
	sign   byte
	letter byte
	role   domain.Role
}

func rankChangeOf(kind Kind) rankChange {
	switch kind {
	case Op:
		return rankChange{'+', 'o', domain.RoleOp}
	case Deop:
		return rankChange{'-', 'o', domain.RoleOp}
	case Voice:
		return rankChange{'+', 'v', domain.RoleVoice}
	case Devoice:
		return rankChange{'-', 'v', domain.RoleVoice}
	case Kick, Ban, Unban, Quiet, Unquiet, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit, Unexempt, Uninvex:
	}
	return rankChange{}
}

func (s Server) rankSteps(seat Seat, kind Kind, nick string) ([]Step, error) {
	if !seat.Them.Present {
		return nil, refuse("%s is not in %s.", nick, seat.Channel)
	}
	change := rankChangeOf(kind)
	if slices.Contains(seat.Them.Roles, change.role) == (change.sign == '+') {
		return nil, nil
	}
	step := mode(seat.Channel, change.sign, change.letter, nick)
	step.rank = true
	return []Step{step}, nil
}

func outranks(them Person, me domain.Role) bool {
	top := 0
	for _, role := range them.Roles {
		top = max(top, standing[role])
	}
	return top > standing[me]
}
