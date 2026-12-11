package moderation

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type ListName string

const (
	Bans       ListName = "bans"
	Quiets     ListName = "quiets"
	Exemptions ListName = "exemptions"
	Invexes    ListName = "invexes"
)

type Entry struct {
	Mask string    `json:"mask"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

type List struct {
	Name    ListName `json:"name"`
	Entries []Entry  `json:"entries"`
	Note    string   `json:"note,omitempty"`
}

type Settings struct {
	Moderated  bool   `json:"moderated"`
	InviteOnly bool   `json:"inviteOnly"`
	TopicLock  bool   `json:"topicLock"`
	Key        string `json:"key,omitempty"`
	Limit      int    `json:"limit,omitzero"`
	Lists      []List `json:"lists"`
	Note       string `json:"note,omitempty"`
}

type query struct {
	list   ListName
	letter byte
	entry  string
	end    string
	done   bool
	note   string
}

type Reading struct {
	server   Server
	channel  string
	queries  []*query
	entries  map[ListName][]Entry
	settings Settings
}

const (
	modesUnread = "The server did not say how the channel is set."
	listUnread  = "The server did not send this list in time."
)

func (s Server) Read(seat Seat) (*Reading, error) {
	if !seat.Joined {
		return nil, refuse("You are not in %s.", seat.Channel)
	}
	channel := seat.Channel
	reading := &Reading{server: s, channel: channel, entries: make(map[ListName][]Entry)}
	reading.queries = append(reading.queries, &query{end: "324"})
	asked := []*query{
		{list: Bans, letter: 'b', entry: "367", end: "368"},
		{list: Quiets, letter: 'q', entry: "728", end: "729"},
		{list: Exemptions, letter: 'e', entry: "348", end: "349"},
		{list: Invexes, letter: 'I', entry: "346", end: "347"},
	}
	for _, each := range asked {
		if each.list == Quiets && !s.quietList() || strings.IndexByte(s.lists, each.letter) < 0 {
			continue
		}
		reading.queries = append(reading.queries, each)
	}
	return reading, nil
}

func (s Server) quietList() bool {
	return strings.IndexByte(s.lists, 'q') >= 0 && strings.IndexByte(s.ranks, 'q') < 0
}

func (r *Reading) Asks() []Step {
	asks := make([]Step, 0, len(r.queries))
	for _, each := range r.queries {
		params := []string{r.channel}
		if each.letter != 0 {
			params = append(params, "+"+string(each.letter))
		}
		asks = append(asks, Step{Command: "MODE", Params: params, channel: r.channel})
	}
	return asks
}

func (r *Reading) Done() bool {
	return !slices.ContainsFunc(r.queries, func(each *query) bool { return !each.done })
}

func (r *Reading) Take(reply Reply) bool {
	if _, err := strconv.Atoi(reply.Command); err != nil || len(reply.Params) < 2 {
		return false
	}
	params := reply.Params[1:]
	for _, each := range r.queries {
		if each.done || domain.Fold(params[0]) != domain.Fold(r.channel) {
			continue
		}
		switch reply.Command {
		case each.entry:
			r.collect(each, params[1:])
			return true
		case each.end:
			each.done = true
			if each.letter == 0 {
				r.modes(params[1:])
			}
			return true
		}
	}
	return r.refused(reply.Command, params)
}

func (r *Reading) collect(each *query, params []string) {
	if each.list == Quiets && len(params) > 0 && params[0] == "q" {
		params = params[1:]
	}
	if len(params) == 0 {
		return
	}
	entry := Entry{Mask: params[0]}
	if len(params) > 1 {
		entry.By, _, _ = strings.Cut(params[1], "!")
	}
	if len(params) > 2 {
		if seconds, err := strconv.ParseInt(params[2], 10, 64); err == nil && seconds > 0 {
			entry.At = time.Unix(seconds, 0).UTC()
		}
	}
	r.entries[each.list] = append(r.entries[each.list], entry)
}

func (r *Reading) modes(params []string) {
	if len(params) == 0 {
		return
	}
	arguments := params[1:]
	for _, letter := range []byte(strings.TrimPrefix(params[0], "+")) {
		argument := ""
		if strings.IndexByte(r.server.keyed+r.server.limited, letter) >= 0 && len(arguments) > 0 {
			argument, arguments = arguments[0], arguments[1:]
		}
		switch letter {
		case 'm':
			r.settings.Moderated = true
		case 'i':
			r.settings.InviteOnly = true
		case 't':
			r.settings.TopicLock = true
		case 'k':
			r.settings.Key = argument
		case 'l':
			r.settings.Limit, _ = strconv.Atoi(argument)
		}
	}
}

var refusals = map[string]bool{"403": true, "442": true, "472": true, "481": true, "482": true}

func (r *Reading) refused(code string, params []string) bool {
	if !refusals[code] || len(params) < 2 {
		return false
	}
	at := slices.IndexFunc(r.queries, func(each *query) bool {
		if each.done {
			return false
		}
		if code == "472" {
			return each.letter != 0 && params[0] == string(each.letter)
		}
		return domain.Fold(params[0]) == domain.Fold(r.channel)
	})
	if at < 0 {
		return false
	}
	each := r.queries[at]
	each.done = true
	each.note = r.unseen(code)
	return true
}

func (r *Reading) unseen(code string) string {
	switch code {
	case "482":
		return "Only channel operators can see this here."
	case "472":
		return "This server does not keep this list."
	case "442":
		return "You are not in " + r.channel + "."
	case "403":
		return r.channel + " does not exist."
	}
	return "Only a server operator can see this."
}

func (r *Reading) Settings() Settings {
	settings := r.settings
	settings.Lists = []List{}
	bans, quiets := r.entries[Bans], r.entries[Quiets]
	if prefix, folded := r.server.quietPrefix(); folded {
		bans = nil
		for _, entry := range r.entries[Bans] {
			if inner, quiet := strings.CutPrefix(entry.Mask, prefix); quiet {
				entry.Mask = inner
				quiets = append(quiets, entry)
				continue
			}
			bans = append(bans, entry)
		}
	}
	found := map[ListName][]Entry{Bans: bans, Quiets: quiets, Exemptions: r.entries[Exemptions], Invexes: r.entries[Invexes]}
	for _, each := range r.queries {
		if each.letter == 0 {
			if !each.done {
				settings.Note = modesUnread
			}
			continue
		}
		settings.Lists = append(settings.Lists, r.listOf(each, found[each.list]))
		if each.list == Bans {
			if _, folded := r.server.quietPrefix(); folded {
				quiet := r.listOf(each, found[Quiets])
				quiet.Name = Quiets
				settings.Lists = append(settings.Lists, quiet)
			}
		}
	}
	return settings
}

func (r *Reading) listOf(each *query, entries []Entry) List {
	list := List{Name: each.list, Entries: slices.Clip(entries), Note: each.note}
	if list.Entries == nil {
		list.Entries = []Entry{}
	}
	if !each.done {
		list.Note = listUnread
	}
	return list
}

func (s Server) quietPrefix() (string, bool) {
	if s.quietList() {
		return "", false
	}
	quiet, ok := s.quietMode()
	if !ok {
		return "", false
	}
	_, sent := quiet("")
	return sent, true
}
