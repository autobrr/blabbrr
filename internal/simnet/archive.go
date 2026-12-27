package simnet

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	historyCap   = "draft/chathistory"
	metadataCap  = "draft/metadata-2"
	archiveStamp = "2006-01-02T15:04:05.000Z"
	archivePage  = 1000
	daysWithout  = 100
)

// extraClients name the short connections that blabbrr opens beside live chat.
var extraClients = []string{"@blabbrr-history", "@blabbrr-move"}

// Archive is what soju saved for one network. TextLogs answers the way its
// text log store does. Live adds what is said from now on, and keeps the
// extra connections of the same person out of the chats. Kept hears about each
// message as it is stored.
type Archive struct {
	Live     bool
	Kept     func(chat string, said Archived)
	Blocked  []string
	Chats    map[string][]Archived
	Detached []string
	TextLogs bool
	// AddsYou puts your address on your own lines from text logs, as soju did
	// before 0.6.0.
	AddsYou bool
	// Turned moves the messages of one moment by this many places when they are
	// asked for backward, as PostgreSQL can.
	Turned  int
	Page    int
	Asked   func(request []string)
	Refuses func(request []string) string
}

type Archived struct {
	At      time.Time
	Nick    string
	Target  string
	Command string
	Text    string
	MsgID   string
}

func (s *Server) chatHistoryLocked(c *client, params []string) {
	bound, _ := s.boundLocked(c)
	archive := bound.Archive
	if archive == nil || !c.registered || len(params) < 4 {
		s.numericLocked(c, "421", "CHATHISTORY", "Unknown command")
		return
	}
	if archive.Asked != nil {
		archive.Asked(params)
	}
	if archive.Refuses != nil {
		if reason := archive.Refuses(params); reason != "" {
			s.sendLocked(c, "", "FAIL", "CHATHISTORY", "MESSAGE_ERROR", params[0], reason)
			return
		}
	}
	bounds := params[len(params)-3:]
	from, to := archiveBound(bounds[0]), archiveBound(bounds[1])
	limit, err := strconv.Atoi(bounds[2])
	if err != nil || limit < 1 || limit > cmp.Or(archive.Page, archivePage) {
		s.sendLocked(c, "", "FAIL", "CHATHISTORY", "INVALID_PARAMS", params[0], "Invalid limit")
		return
	}
	if s.holding {
		s.held = append(s.held, func() { s.answerHistoryLocked(c, archive, params, from, to, limit) })
		return
	}
	if s.holdingArchive {
		s.heldArchive = append(s.heldArchive, func() { s.answerHistoryLocked(c, archive, params, from, to, limit) })
		return
	}
	s.answerHistoryLocked(c, archive, params, from, to, limit)
}

// HoldArchive keeps back what soju answers about old messages until
// ReleaseArchive.
func (s *Server) HoldArchive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingArchive = true
}

func (s *Server) ReleaseArchive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingArchive = false
	for _, answer := range s.heldArchive {
		answer()
	}
	s.heldArchive = nil
}

// Keep stores a message that live chat never gets.
func (s *Server) Keep(chat string, said Archived) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if archive := s.liveArchiveLocked(); archive != nil {
		archive.keep(domain.Fold(chat), said)
	}
}

// Straggle stores what soju still reads from its old connection after it said
// that the network is off, and sends it to nobody. It does nothing while the
// network is on.
func (s *Server) Straggle(nick, target, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nobodyHearsLocked() {
		s.archiveLocked(s.stampLocked(nil), nick, "PRIVMSG", target, text)
	}
}

func (a *Archive) stored(chat string) string {
	if a.TextLogs {
		return strings.NewReplacer("/", "-", `\`, "-").Replace(chat)
	}
	return chat
}

func (a *Archive) keep(chat string, said Archived) {
	if a.Chats == nil {
		a.Chats = make(map[string][]Archived)
	}
	chat = a.stored(chat)
	a.Chats[chat] = append(a.Chats[chat], said)
	if a.Kept != nil {
		a.Kept(chat, said)
	}
}

// Detach keeps what is said in a channel out of live chat from now on.
func (s *Server) Detach(channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if archive := s.liveArchiveLocked(); archive != nil {
		archive.Detached = append(archive.Detached, domain.Fold(channel))
	}
}

func (s *Server) SetOutdated(outdated bool) {
	s.mu.Lock()
	s.options.Outdated = outdated
	s.mu.Unlock()
	s.DropConnections()
}

func (s *Server) historySupportLocked(c *client) []string {
	limit := func(page int) string { return "CHATHISTORY=" + strconv.Itoa(page) }
	if s.options.Outdated {
		return []string{limit(archivePage)}
	}
	if bound, _ := s.boundLocked(c); bound.Archive != nil {
		return []string{limit(cmp.Or(bound.Archive.Page, archivePage)), "MSGREFTYPES=timestamp"}
	}
	return nil
}

// ShiftClock moves the clock that messages are stamped with.
func (s *Server) ShiftClock(by time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shift += by
}

// livesLocked tells live chat from a connection that only asks something.
func (s *Server) livesLocked(c *client) bool {
	_, bound := s.boundLocked(c)
	return bound && !slices.ContainsFunc(extraClients, func(name string) bool { return strings.HasSuffix(c.account, name) })
}

func (s *Server) liveArchiveLocked() *Archive {
	for _, upstream := range s.options.Upstreams {
		if upstream.Archive != nil && upstream.Archive.Live {
			return upstream.Archive
		}
	}
	return nil
}

// archiveLocked keeps a message that live chat also gets, and reports whether
// it stops there because its author is blocked or its channel detached.
func (s *Server) archiveLocked(said stamp, nick, command, target, text string) (stays bool) {
	archive := s.liveArchiveLocked()
	if archive == nil || strings.EqualFold(target, "NickServ") {
		return false
	}
	at, err := time.Parse(archiveStamp, said.at)
	if err != nil {
		return false
	}
	chat := domain.Fold(target)
	if name := channelOf(target); domain.IsChannelName(name) {
		chat = domain.Fold(name)
	}
	own := slices.ContainsFunc(s.options.Upstreams, func(u Upstream) bool { return u.Archive == archive && domain.Fold(u.Nick) == chat })
	if own {
		chat = domain.Fold(nick)
	}
	archive.keep(chat, Archived{At: at, Nick: nick, Target: target, Command: command, Text: text, MsgID: said.msgid})
	blocked := slices.ContainsFunc(archive.Blocked, func(blocked string) bool { return domain.Fold(blocked) == domain.Fold(nick) })
	return blocked || slices.Contains(archive.Detached, chat)
}

func (s *Server) metadataLocked(c *client) {
	if live := s.liveArchiveLocked(); live != nil {
		for _, nick := range live.Blocked {
			s.sendLocked(c, "", "METADATA", nick, "soju.im/blocked", "*", "1")
		}
	}
	s.numericLocked(c, "770", "soju.im/blocked")
}

func (s *Server) answerHistoryLocked(c *client, archive *Archive, params []string, from, to time.Time, limit int) {
	if _, connected := s.clients[c]; !connected {
		return
	}
	batch := "sim" + strconv.FormatUint(s.msgids.Add(1), 36)
	if params[0] == "TARGETS" {
		s.taggedLocked(c, nil, "BATCH", "+"+batch, "draft/chathistory-targets")
		for _, target := range archive.targets(from, to, limit) {
			s.taggedLocked(c, map[string]string{"batch": batch}, "CHATHISTORY", "TARGETS", target.Nick, target.At.UTC().Format(archiveStamp))
		}
		s.taggedLocked(c, nil, "BATCH", "-"+batch)
		return
	}
	s.taggedLocked(c, nil, "BATCH", "+"+batch, "chathistory", params[1])
	for _, line := range archive.between(params[1], from, to, limit) {
		tags := map[string]string{"batch": batch, "time": line.At.UTC().Format(archiveStamp)}
		if line.MsgID != "" {
			tags["msgid"] = line.MsgID
		}
		to := params[1]
		if !archive.TextLogs {
			to = cmp.Or(line.Target, to)
		}
		if domain.Fold(line.Nick) == domain.Fold(to) {
			to = c.nick
		}
		source := line.Nick
		if !archive.TextLogs || archive.AddsYou && domain.Fold(line.Nick) == domain.Fold(c.nick) {
			source = sourceOf(line.Nick)
		}
		message := ircmsg.MakeMessage(tags, source, cmp.Or(line.Command, "PRIVMSG"), to, line.Text)
		if raw, err := message.Line(); err == nil {
			s.rawLocked(c, strings.TrimRight(raw, "\r\n"))
		}
	}
	s.taggedLocked(c, nil, "BATCH", "-"+batch)
}

func archiveBound(bound string) time.Time {
	at, _ := time.Parse(archiveStamp, strings.TrimPrefix(bound, "timestamp="))
	return at
}

func (a *Archive) targets(from, to time.Time, limit int) []Archived {
	forward := from.Before(to)
	if !forward {
		from, to = to, from
	}
	var targets []Archived
	for name, lines := range a.Chats {
		if !a.TextLogs {
			lines = slices.DeleteFunc(slices.Clone(lines), Archived.joins)
		}
		if len(lines) == 0 {
			continue
		}
		latest := a.kept(slices.MaxFunc(lines, func(x, y Archived) int { return x.At.Compare(y.At) }).At)
		if latest.After(from) && latest.Before(to) {
			targets = append(targets, Archived{Nick: name, At: latest})
		}
	}
	slices.SortFunc(targets, func(x, y Archived) int { return cmp.Or(x.At.Compare(y.At), cmp.Compare(x.Nick, y.Nick)) })
	if !forward {
		slices.Reverse(targets)
	}
	targets = targets[:min(limit, len(targets))]
	return slices.DeleteFunc(targets, func(t Archived) bool { return slices.Contains(a.Detached, t.Nick) })
}

func (a *Archive) turn(lines []Archived) {
	if a.Turned == 0 {
		return
	}
	for len(lines) > 0 {
		end := slices.IndexFunc(lines, func(l Archived) bool { return !l.At.Equal(lines[0].At) })
		if end < 0 {
			end = len(lines)
		}
		by := a.Turned % end
		copy(lines, slices.Concat(lines[by:end], lines[:by]))
		lines = lines[end:]
	}
}

func (l Archived) joins() bool { return l.Command == "JOIN" }

func (a *Archive) kept(at time.Time) time.Time {
	if a.TextLogs {
		return at.Truncate(time.Second)
	}
	return at
}

func (a *Archive) between(chat string, from, to time.Time, limit int) []Archived {
	forward := from.Before(to)
	if !forward {
		from, to = to, from
	}
	lines := slices.DeleteFunc(slices.Clone(a.Chats[a.stored(chat)]), Archived.joins)
	for i := range lines {
		lines[i].At = a.kept(lines[i].At)
		if a.TextLogs {
			lines[i].MsgID = ""
		}
	}
	day := func(at time.Time) time.Time { return at.UTC().Truncate(24 * time.Hour) }
	if a.TextLogs {
		slices.SortStableFunc(lines, func(x, y Archived) int { return day(x.At).Compare(day(y.At)) })
	} else {
		slices.SortStableFunc(lines, func(x, y Archived) int { return x.At.Compare(y.At) })
	}
	lines = slices.DeleteFunc(lines, func(line Archived) bool {
		midnight := a.TextLogs && forward && line.At.Equal(day(line.At)) && day(line.At).After(day(from))
		return midnight || !line.At.After(from) || !line.At.Before(to)
	})
	if !forward {
		a.turn(lines)
		slices.Reverse(lines)
	}
	if a.TextLogs {
		last := day(from).Add(-24 * time.Hour)
		if !forward {
			last = day(to).Add(24 * time.Hour)
		}
		for i, line := range lines {
			if gap := day(line.At).Sub(last).Abs(); gap > daysWithout*24*time.Hour {
				lines = lines[:i]
				break
			}
			last = day(line.At)
		}
	}
	lines = lines[:min(limit, len(lines))]
	if !forward {
		slices.Reverse(lines)
	}
	return lines
}

// OldChats is what the demo's soju saved: a busy channel, a channel that was
// detached and a private chat.
func OldChats(nick string) *Archive {
	corpus := NewCorpus(344)
	now := time.Now().UTC().Truncate(time.Minute)
	talk := func(name string, count int, every time.Duration, next func(int) (from, text string)) []Archived {
		lines := make([]Archived, 0, count)
		for i := range count {
			from, text := next(i)
			lines = append(lines, Archived{At: now.Add(-time.Duration(count-i) * every), Nick: from, Text: text, MsgID: name + "-" + strconv.Itoa(i)})
		}
		return lines
	}
	busy := func(i int) (from, text string) {
		if i == 0 {
			return "mira", "The very first line in here"
		}
		if i%60 == 59 {
			return "mira", nick + ": did you see this?"
		}
		said := corpus.Next(nick)
		return said.Nick, said.Text
	}
	private := func(i int) (from, text string) {
		if i%2 == 1 {
			return nick, "On my way, five minutes"
		}
		return "wren", "Are you coming to the harbour?"
	}
	return &Archive{Detached: []string{"#berth"}, Chats: map[string][]Archived{
		"#workshop": talk("workshop", 420, 97*time.Minute, busy),
		"#berth":    talk("berth", 40, 5*time.Hour, busy),
		"wren":      talk("wren", 12, 3*time.Hour, private),
	}}
}
