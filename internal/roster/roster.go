package roster

import (
	"cmp"
	"maps"
	"math/bits"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

type Event struct {
	Command string
	Nick    string
	// User is the user name before the @ in the sender's prefix.
	User   string
	Host   string
	Me     string
	Params []string
}

type Seat struct {
	Name   string
	Joined bool
	Me     domain.Role
	Them   Person
}

type Person struct {
	Host    string
	Account string
	Roles   []domain.Role
	Present bool
}

type Roster struct {
	mu       guard.RWMutex
	ranks    []rank
	modes    argModes
	channels map[string]*channel
	filling  map[string]map[string]*member
	asking   map[string]map[string]string
	me       string
}

type rank struct {
	mode   byte
	symbol byte
	role   domain.Role
}

type argModes struct {
	always  string
	whenSet string
}

type channel struct {
	name    string
	members map[string]*member
	// listed is set once the server ends its first member list after the
	// join, so members holds everyone rather than only who joined since.
	listed bool
}

type member struct {
	nick     string
	user     string
	host     string
	account  string
	realname string
	ranks    uint32
}

const (
	defaultPrefix    = "(ov)@+"
	defaultChanmodes = "beI,k,l,imnpst"
	maxRanks         = 32
	whoToken         = "152"
)

func WhoAsk(channel string) []string {
	return []string{channel, "%tcna," + whoToken}
}

func New() *Roster {
	ranks, _ := ranksFrom(defaultPrefix)
	return &Roster{
		ranks:    ranks,
		modes:    argModesFrom(defaultChanmodes),
		channels: make(map[string]*channel),
		filling:  make(map[string]map[string]*member),
		asking:   make(map[string]map[string]string),
	}
}

func (r *Roster) Apply(event Event) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	params := event.Params
	switch event.Command {
	case "005":
		r.support(params)
	case "353":
		if len(params) >= 3 {
			r.names(params[len(params)-2], params[len(params)-1])
		}
	case "366":
		if len(params) >= 2 {
			return r.endNames(params[1])
		}
	case "JOIN":
		if len(params) >= 1 {
			// With extended-join the account and the real name follow the
			// channel.
			joining := member{nick: event.Nick, user: event.User, host: event.Host}
			if len(params) >= 3 {
				joining.account, joining.realname = signedIn(params[1], "*"), params[2]
			}
			return r.join(params[0], joining, isMe(event, event.Nick))
		}
	case "ACCOUNT":
		if len(params) >= 1 {
			return r.signIn(event.Nick, signedIn(params[0], "*"))
		}
	case "354":
		if len(params) >= 5 && params[1] == whoToken {
			r.heardAccount(params[2], params[3], signedIn(params[4], "0"))
		}
	case "315":
		if len(params) >= 2 {
			return r.endWho(params[1])
		}
	case "PART":
		if len(params) >= 1 {
			return r.leave(params[0], event.Nick, isMe(event, event.Nick))
		}
	case "KICK":
		if len(params) >= 2 {
			return r.leave(params[0], params[1], isMe(event, params[1]))
		}
	case "QUIT":
		return r.quit(event.Nick)
	case "NICK":
		if len(params) >= 1 {
			return r.rename(event.Nick, params[0])
		}
	case "MODE":
		if len(params) >= 2 {
			return r.mode(params[0], params[1], params[2:])
		}
	case "CHGHOST":
		if len(params) >= 2 {
			return r.rehost(event.Nick, params[0], params[1])
		}
	case "SETNAME":
		if len(params) >= 1 {
			r.describe(event.Nick, params[0])
		}
	}
	return nil
}

func (r *Roster) Members(name string) []domain.Member {
	r.mu.RLock()
	defer r.mu.RUnlock()
	found := r.channels[domain.Fold(name)]
	if found == nil {
		return []domain.Member{}
	}
	ordered := make([]*member, 0, len(found.members))
	for _, each := range found.members {
		ordered = append(ordered, each)
	}
	slices.SortFunc(ordered, func(a, b *member) int {
		if byRank := r.top(a.ranks) - r.top(b.ranks); byRank != 0 {
			return byRank
		}
		return strings.Compare(strings.ToLower(a.nick), strings.ToLower(b.nick))
	})
	members := make([]domain.Member, len(ordered))
	for index, each := range ordered {
		members[index] = r.memberOf(each)
	}
	return members
}

func (r *Roster) Member(channel, nick string) (domain.Member, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	found := r.channels[domain.Fold(channel)]
	if found == nil {
		return domain.Member{}, false
	}
	each, present := found.members[domain.Fold(nick)]
	if !present {
		return domain.Member{}, false
	}
	return r.memberOf(each), true
}

func (r *Roster) memberOf(each *member) domain.Member {
	return domain.Member{Nick: each.nick, Role: r.roleOf(each.ranks), Host: each.host, Account: each.account, User: each.user, Prefix: r.prefixOf(each.ranks), Realname: each.realname}
}

// Listed reports whether the server has sent the full member list of a
// joined channel since the join.
func (r *Roster) Listed(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	found := r.channels[domain.Fold(name)]
	return found != nil && found.listed
}

// Shared returns the names of the joined channels someone is in, sorted.
func (r *Roster) Shared(nick string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	folded := domain.Fold(nick)
	var names []string
	for key, each := range r.channels {
		_, present := each.members[folded]
		if _, listed := r.filling[key][folded]; present || listed {
			names = append(names, each.name)
		}
	}
	slices.Sort(names)
	return names
}

func (r *Roster) Self() domain.Member {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.known(r.me)
}

// Who returns what the joined channels tell about someone.
func (r *Roster) Who(nick string) domain.Member {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.known(domain.Fold(nick))
}

func (r *Roster) known(folded string) domain.Member {
	var known domain.Member
	for _, key := range slices.Sorted(maps.Keys(r.channels)) {
		each := r.channels[key].members[folded]
		if each == nil {
			continue
		}
		known.Nick = cmp.Or(known.Nick, each.nick)
		known.User, known.Host = cmp.Or(known.User, each.user), cmp.Or(known.Host, each.host)
		known.Account, known.Realname = cmp.Or(known.Account, each.account), cmp.Or(known.Realname, each.realname)
	}
	return known
}

// Channels returns the names of the joined channels, sorted.
func (r *Roster) Channels() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.channels))
	for _, each := range r.channels {
		names = append(names, each.name)
	}
	slices.Sort(names)
	return names
}

func (r *Roster) Role(name, nick string) domain.Role {
	r.mu.RLock()
	defer r.mu.RUnlock()
	found := r.channels[domain.Fold(name)]
	if found == nil {
		return ""
	}
	if each := found.members[domain.Fold(nick)]; each != nil {
		return r.roleOf(each.ranks)
	}
	return ""
}

func (r *Roster) Seat(name, me, them string) Seat {
	r.mu.RLock()
	defer r.mu.RUnlock()
	found := r.channels[domain.Fold(name)]
	if found == nil {
		return Seat{}
	}
	seat := Seat{Name: found.name, Joined: true}
	if mine := found.members[domain.Fold(me)]; mine != nil {
		seat.Me = r.roleOf(mine.ranks)
	}
	if theirs := found.members[domain.Fold(them)]; theirs != nil {
		seat.Them = Person{Host: theirs.host, Account: theirs.account, Roles: r.rolesOf(theirs.ranks), Present: true}
	}
	return seat
}

func (r *Roster) Reset() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.channels))
	for _, each := range r.channels {
		names = append(names, each.name)
	}
	slices.Sort(names)
	clear(r.channels)
	clear(r.filling)
	clear(r.asking)
	r.me = ""
	return names
}

func isMe(event Event, nick string) bool {
	return event.Me != "" && domain.Fold(nick) == domain.Fold(event.Me)
}

func (r *Roster) support(params []string) {
	for _, token := range params {
		key, value, _ := strings.Cut(token, "=")
		switch key {
		case "PREFIX":
			if ranks, ok := ranksFrom(value); ok {
				r.ranks = ranks
			}
		case "CHANMODES":
			r.modes = argModesFrom(value)
		}
	}
}

func (r *Roster) names(name, list string) {
	key := domain.Fold(name)
	fill := r.filling[key]
	if fill == nil {
		fill = make(map[string]*member)
		r.filling[key] = fill
	}
	for token := range strings.FieldsSeq(list) {
		var ranks uint32
		for token != "" {
			index := r.rankOfSymbol(token[0])
			if index < 0 {
				break
			}
			ranks |= 1 << index
			token = token[1:]
		}
		nick, source, _ := strings.Cut(token, "!")
		user, host, _ := strings.Cut(source, "@")
		if nick != "" {
			fill[domain.Fold(nick)] = &member{nick: nick, user: user, host: host, ranks: ranks}
		}
	}
}

func (r *Roster) endNames(name string) []string {
	key := domain.Fold(name)
	fill, filled := r.filling[key]
	delete(r.filling, key)
	found := r.channels[key]
	if found == nil {
		return nil
	}
	if !filled {
		// An empty list still ends the first one.
		if found.listed {
			return nil
		}
		found.listed = true
		return []string{found.name}
	}
	// A names list says nothing of accounts and real names, so they stay.
	for folded, each := range fill {
		if known := found.members[folded]; known != nil {
			each.account, each.realname = known.account, known.realname
		}
	}
	found.members = fill
	found.listed = true
	return []string{found.name}
}

func (r *Roster) join(name string, joining member, me bool) []string {
	key, folded := domain.Fold(name), domain.Fold(joining.nick)
	found := r.channels[key]
	if me {
		r.me = folded
	}
	if found == nil || me {
		found = &channel{name: name, members: make(map[string]*member)}
		r.channels[key] = found
		delete(r.filling, key)
		delete(r.asking, key)
	}
	found.members[folded] = &joining
	if listing := r.filling[key]; listing != nil && listing[folded] == nil {
		listed := joining
		listing[folded] = &listed
	}
	return []string{found.name}
}

func signedIn(account, none string) string {
	if account == none {
		return ""
	}
	return account
}

func (r *Roster) signIn(nick, account string) []string {
	folded := domain.Fold(nick)
	var touched []string
	for _, each := range r.channels {
		if found, present := each.members[folded]; present && found.account != account {
			found.account = account
			touched = append(touched, each.name)
		}
	}
	slices.Sort(touched)
	return touched
}

func (r *Roster) heardAccount(channelName, nick, account string) {
	key := domain.Fold(channelName)
	if r.channels[key] == nil {
		return
	}
	heard := r.asking[key]
	if heard == nil {
		heard = make(map[string]string)
		r.asking[key] = heard
	}
	heard[domain.Fold(nick)] = account
}

func (r *Roster) endWho(channelName string) []string {
	key := domain.Fold(channelName)
	heard, asked := r.asking[key]
	delete(r.asking, key)
	found := r.channels[key]
	if found == nil || !asked {
		return nil
	}
	changed := false
	for folded, account := range heard {
		if each := found.members[folded]; each != nil && each.account != account {
			each.account = account
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return []string{found.name}
}

func (r *Roster) leave(name, nick string, me bool) []string {
	key := domain.Fold(name)
	found := r.channels[key]
	if found == nil {
		return nil
	}
	if me {
		delete(r.channels, key)
		delete(r.filling, key)
		return []string{found.name}
	}
	delete(r.filling[key], domain.Fold(nick))
	if _, present := found.members[domain.Fold(nick)]; !present {
		return nil
	}
	delete(found.members, domain.Fold(nick))
	return []string{found.name}
}

func (r *Roster) quit(nick string) []string {
	folded := domain.Fold(nick)
	var touched []string
	for key, each := range r.channels {
		delete(r.filling[key], folded)
		if _, present := each.members[folded]; present {
			delete(each.members, folded)
			touched = append(touched, each.name)
		}
	}
	slices.Sort(touched)
	return touched
}

func (r *Roster) rename(from, to string) []string {
	folded := domain.Fold(from)
	if r.me == folded {
		r.me = domain.Fold(to)
	}
	var touched []string
	for key, each := range r.channels {
		if listed := r.filling[key][folded]; listed != nil {
			delete(r.filling[key], folded)
			listed.nick = to
			r.filling[key][domain.Fold(to)] = listed
		}
		found, present := each.members[folded]
		if !present {
			continue
		}
		delete(each.members, folded)
		found.nick = to
		each.members[domain.Fold(to)] = found
		touched = append(touched, each.name)
	}
	slices.Sort(touched)
	return touched
}

func (r *Roster) rehost(nick, user, host string) []string {
	folded := domain.Fold(nick)
	var touched []string
	for _, each := range r.channels {
		if found, present := each.members[folded]; present && (found.host != host || found.user != user) {
			found.user, found.host = user, host
			touched = append(touched, each.name)
		}
	}
	slices.Sort(touched)
	return touched
}

// describe keeps a new real name. The member lists the chat view shows do
// not carry it, so no channel counts as changed.
func (r *Roster) describe(nick, realname string) {
	folded := domain.Fold(nick)
	for _, each := range r.channels {
		if found, present := each.members[folded]; present {
			found.realname = realname
		}
	}
}

func (r *Roster) mode(name, changes string, args []string) []string {
	found := r.channels[domain.Fold(name)]
	if found == nil {
		return nil
	}
	adding, changed := true, false
	next := func() (string, bool) {
		if len(args) == 0 {
			return "", false
		}
		arg := args[0]
		args = args[1:]
		return arg, true
	}
	for index := range len(changes) {
		letter := changes[index]
		switch {
		case letter == '+' || letter == '-':
			adding = letter == '+'
		case r.rankOfMode(letter) >= 0:
			nick, ok := next()
			target := found.members[domain.Fold(nick)]
			if !ok || target == nil {
				continue
			}
			bit := uint32(1) << r.rankOfMode(letter)
			if adding {
				target.ranks |= bit
			} else {
				target.ranks &^= bit
			}
			changed = true
		case strings.IndexByte(r.modes.always, letter) >= 0, adding && strings.IndexByte(r.modes.whenSet, letter) >= 0:
			next()
		}
	}
	if !changed {
		return nil
	}
	return []string{found.name}
}

func (r *Roster) rankOfSymbol(symbol byte) int {
	return slices.IndexFunc(r.ranks, func(each rank) bool { return each.symbol == symbol })
}

func (r *Roster) rankOfMode(mode byte) int {
	return slices.IndexFunc(r.ranks, func(each rank) bool { return each.mode == mode })
}

func (r *Roster) top(ranks uint32) int {
	if ranks == 0 {
		return len(r.ranks)
	}
	return bits.TrailingZeros32(ranks)
}

func (r *Roster) rolesOf(ranks uint32) []domain.Role {
	var roles []domain.Role
	for index, each := range r.ranks {
		if ranks&(1<<index) != 0 && !slices.Contains(roles, each.role) {
			roles = append(roles, each.role)
		}
	}
	return roles
}

// prefixOf returns the symbols of every rank held, highest first.
func (r *Roster) prefixOf(ranks uint32) string {
	var symbols []byte
	for index, each := range r.ranks {
		if ranks&(1<<index) != 0 {
			symbols = append(symbols, each.symbol)
		}
	}
	return string(symbols)
}

func (r *Roster) roleOf(ranks uint32) domain.Role {
	if top := r.top(ranks); top < len(r.ranks) {
		return r.ranks[top].role
	}
	return ""
}

func ranksFrom(value string) ([]rank, bool) {
	if value == "" {
		return nil, true
	}
	modes, symbols, ok := strings.Cut(strings.TrimPrefix(value, "("), ")")
	if !ok || !strings.HasPrefix(value, "(") || len(modes) != len(symbols) || len(modes) > maxRanks {
		return nil, false
	}
	ranks := make([]rank, len(modes))
	for index := range len(modes) {
		ranks[index] = rank{mode: modes[index], symbol: symbols[index]}
	}
	op := slices.IndexFunc(ranks, func(each rank) bool { return each.mode == 'o' })
	for index := range ranks {
		ranks[index].role = roleFor(ranks[index], index, op)
	}
	return ranks, true
}

func roleFor(each rank, index, op int) domain.Role {
	known := map[byte]domain.Role{
		'q': domain.RoleOwner, 'a': domain.RoleAdmin, 'o': domain.RoleOp, 'h': domain.RoleHalfop, 'v': domain.RoleVoice,
	}
	if role, ok := known[each.mode]; ok {
		return role
	}
	symbols := map[byte]domain.Role{
		'~': domain.RoleOwner, '&': domain.RoleAdmin, '@': domain.RoleOp, '%': domain.RoleHalfop, '+': domain.RoleVoice,
	}
	if role, ok := symbols[each.symbol]; ok {
		return role
	}
	if op >= 0 && index < op {
		return domain.RoleAdmin
	}
	return domain.RoleVoice
}

func argModesFrom(value string) argModes {
	kinds := strings.SplitN(value, ",", 4)
	for len(kinds) < 4 {
		kinds = append(kinds, "")
	}
	return argModes{always: kinds[0] + kinds[1], whenSet: kinds[2]}
}
