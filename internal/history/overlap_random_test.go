package history

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	aDay         = 24 * 60 * 60 * 1000
	serverNotice = -1
)

type simLine struct {
	nth   int
	at    domain.UnixMilli
	words int
	msgid string
}

type shownLine struct {
	words int
	at    domain.UnixMilli
}

type missedLine struct {
	words  int
	second domain.UnixMilli
}

type simEvent struct {
	saved []simLine
	page  []simLine
}

type simTrouble struct {
	clockSteps, blocked, dropped, unstored, noBarrier bool
}

func (s simTrouble) doubles() bool { return s != simTrouble{} && s != simTrouble{unstored: true} }

type simSoju struct {
	random           *rand.Rand
	trouble          simTrouble
	textLogs, msgids bool
	gap, vocabulary  int
	now, clock       int
	log              []simLine
	said             int
	unique           map[string]bool
	live             map[int]bool
	missed           map[missedLine]bool
	online, up       bool
	delivered        int
	events           []simEvent
	requests, mark   int
}

func newSimSoju(random *rand.Rand, trouble simTrouble) *simSoju {
	return &simSoju{
		random: random, trouble: trouble, textLogs: random.IntN(2) == 0, msgids: random.IntN(2) == 0,
		gap: []int{5, 60, 400, 1500}[random.IntN(4)], vocabulary: 1 + random.IntN(4),
		now: 20_000*aDay - random.IntN(8000), unique: make(map[string]bool), live: make(map[int]bool), missed: make(map[missedLine]bool),
	}
}

func (s *simSoju) chance(oneIn int) bool { return s.random.IntN(oneIn) == 0 }

func (s *simSoju) speak() {
	s.now += 1 + s.random.IntN(s.gap)
	if s.trouble.clockSteps && s.chance(12) {
		s.clock += (1 + s.random.IntN(4000)) * []int{-1, 1}[s.random.IntN(2)]
	}
	if s.up && s.chance(5) {
		for range 1 + s.random.IntN([]int{2, 20}[s.random.IntN(2)]) {
			s.save(simLine{nth: serverNotice, at: domain.UnixMilli(s.now + s.clock), words: serverNotice})
		}
	}
	if s.trouble.dropped && s.online && s.chance(10) {
		s.up = !s.up
		if s.up {
			s.sendAgain()
		}
	}
	line := simLine{nth: s.said, at: domain.UnixMilli(s.now + s.clock), words: s.random.IntN(s.vocabulary)}
	blocked := s.trouble.blocked && s.chance(8)
	if blocked {
		line.words += 100
	}
	for s.unique[fmt.Sprint(line.at, line.words)] {
		line.at++
	}
	s.unique[fmt.Sprint(line.at, line.words)] = true
	if s.msgids {
		line.msgid = strconv.Itoa(line.nth)
	}
	s.said++
	unstored := s.trouble.unstored && s.online && s.chance(8)
	if unstored {
		s.missed[missedLine{line.words, wholeSecond(line.at)}] = true
	}
	if !unstored {
		s.log = append(s.log, s.stored(line))
	}
	if s.up && !blocked {
		s.save(line)
		if !unstored {
			s.delivered = len(s.log)
		}
	}
}

func (s *simSoju) stored(line simLine) simLine {
	if s.textLogs {
		line.at, line.msgid = wholeSecond(line.at), ""
	}
	return line
}

func (s *simSoju) save(line simLine) {
	s.live[line.nth] = true
	if s.textLogs {
		line.at = wholeSecond(line.at)
	}
	s.events = append(s.events, simEvent{saved: []simLine{line}})
}

func (s *simSoju) sendAgain() {
	missed := slices.Clone(s.log[max(0, s.delivered-s.random.IntN(3)):])
	if !s.textLogs {
		sortByTime(missed)
	}
	for _, line := range missed {
		if line.words < 100 {
			s.save(line)
		}
	}
	s.delivered = len(s.log)
}

func sortByTime(lines []simLine) {
	slices.SortStableFunc(lines, func(a, b simLine) int { return int(a.at - b.at) })
}

func (s *simSoju) talk(most int) {
	for range s.random.IntN(most + 1) {
		s.speak()
	}
}

func (s *simSoju) after(since domain.UnixMilli) []simLine {
	log := slices.Clone(s.log)
	firstDay := (since - 1) / aDay
	if s.textLogs {
		slices.SortStableFunc(log, func(a, b simLine) int { return int(a.at/aDay - b.at/aDay) })
	} else {
		sortByTime(log)
	}
	return slices.DeleteFunc(log, func(line simLine) bool {
		day := line.at / aDay
		return line.at < since || s.textLogs && day > firstDay && line.at == day*aDay
	})
}

func (s *simSoju) fetch() {
	const forever = 1 << 50
	since, end := domain.UnixMilli(1), domain.UnixMilli(forever)
	limit, taken, short := []int{3, 7, 1000}[s.random.IntN(3)], 0, 0
	quiet, busy := s.chance(3), s.chance(6)
	chat := func(most int) {
		switch {
		case busy:
			s.speak()
		case s.requests > 15 || quiet && !s.chance(4):
		default:
			s.talk(most)
		}
	}
	for finished := false; !finished; {
		s.requests++
		s.now += 20 + s.random.IntN(40)
		newest, atNewest, skip := since, taken, taken
		var page []simLine
		for _, line := range s.after(since) {
			if line.at == since && skip > 0 {
				skip--
				continue
			}
			if line.at >= end {
				continue
			}
			if line.at > newest {
				newest, atNewest = line.at, 0
			}
			if line.at == newest {
				atNewest++
			}
			if page = append(page, line); len(page) == limit {
				break
			}
		}
		answered := len(s.events)
		chat(2)
		if s.chance(6) {
			continue
		}
		event := simEvent{page: page}
		if s.trouble.noBarrier && s.chance(2) {
			s.events = slices.Insert(s.events, max(s.mark, answered-s.random.IntN(4)), event)
		} else {
			s.events = append(s.events, event)
		}
		s.mark = len(s.events)
		if len(page) < limit {
			short++
		}
		if short == 2 && end == forever {
			end = wholeSecond(max(newest, domain.UnixMilli(s.now+s.clock))) + 2000
			limit = 1000
		}
		since, taken = newest, atNewest
		chat(2)
		finished = len(page) == 0
	}
}

func (s *simSoju) run() []simEvent {
	s.talk(8)
	s.online, s.up, s.delivered = true, true, len(s.log)
	s.talk(5)
	s.fetch()
	s.talk(4)
	if !s.up {
		s.up = true
		s.sendAgain()
	}
	return s.events
}

func (line simLine) sighting() sighting {
	seen := sighting{at: line.at, said: uint64(line.words + 2)}
	if line.msgid != "" {
		nth, _ := strconv.ParseUint(line.msgid, 10, 64)
		seen.msgid = nth + 1
	}
	return seen
}

func leftOut(t *testing.T, events []simEvent) (fetched []simLine, dropped []bool) {
	t.Helper()
	var live []liveLine
	var staged []fetchedLine
	var newest domain.UnixMilli
	for _, event := range events {
		for _, line := range event.saved {
			live = append(live, liveLine{sighting: line.sighting(), id: domain.MessageID(len(live) + 1)})
		}
		for _, line := range event.page {
			newest = max(newest, line.at)
			staged = append(staged, fetchedLine{sighting: line.sighting(), id: int64(len(staged) + 1), newest: newest, liveHead: domain.MessageID(len(live))})
			fetched = append(fetched, line)
		}
	}
	dropped = make([]bool, len(fetched))
	if len(live) == 0 {
		return fetched, dropped
	}
	found, err := newLiveChat(live).leaveOut(func(yield func(fetchedLine, error) bool) {
		for _, line := range slices.Backward(staged) {
			if !yield(line, nil) {
				return
			}
		}
	}, slices.ContainsFunc(staged, func(line fetchedLine) bool { return line.at%1000 != 0 }))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range staged {
		dropped[i] = found.cut != 0 && line.id >= found.cut || slices.Contains(found.saved, line.id)
	}
	return fetched, dropped
}

func TestNoFetchedMessageIsLost(t *testing.T) {
	const chats = 60_000
	for name, trouble := range map[string]simTrouble{
		"nothing unusual":                  {},
		"the clock steps":                  {clockSteps: true},
		"someone is blocked":               {blocked: true},
		"the connection drops":             {dropped: true},
		"live lines are saved too late":    {noBarrier: true},
		"soju fails to store some":         {unstored: true},
		"all of it except unstored lines":  {clockSteps: true, blocked: true, dropped: true, noBarrier: true},
		"steps while the connection drops": {clockSteps: true, dropped: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(3, 44))
			lines, shared, lost, replaced, doubled, doubledChats, requests := 0, 0, 0, 0, 0, 0, 0
			for chat := range chats {
				soju := newSimSoju(random, trouble)
				events := soju.run()
				fetched, dropped := leftOut(t, events)
				said, shown := make(map[shownLine]map[int]bool), make(map[shownLine]int)
				show := func(line simLine, visible bool) {
					looks := shownLine{line.words, line.at}
					if said[looks] == nil {
						said[looks] = make(map[int]bool)
					}
					said[looks][line.nth] = true
					if visible {
						shown[looks]++
					}
				}
				for _, event := range events {
					for _, line := range event.saved {
						show(line, true)
					}
				}
				before := doubled
				for i, line := range fetched {
					show(line, !dropped[i])
					if soju.live[line.nth] {
						shared++
						if !dropped[i] {
							doubled++
						}
					} else if dropped[i] {
						replaced++
						if !trouble.unstored && !trouble.dropped {
							t.Fatalf("chat %d left out %+v, which live chat never had\n%+v", chat, line, events)
						}
					}
				}
				for looks, messages := range said {
					if missing := len(messages) - shown[looks]; looks.words != serverNotice && missing > 0 {
						lost += missing
						if !trouble.unstored || !soju.missed[missedLine{looks.words, wholeSecond(looks.at)}] {
							t.Fatalf("chat %d lost %d of %+v in %+v\nleft out %v\n%+v", chat, missing, looks, fetched, dropped, events)
						}
					}
				}
				lines += len(fetched)
				requests = max(requests, soju.requests)
				if doubled > before {
					doubledChats++
				}
				if doubled > before && !trouble.doubles() {
					t.Fatalf("chat %d doubled a line of %+v\nleft out %v\n%+v", chat, fetched, dropped, events)
				}
			}
			t.Logf("%d chats, %d fetched lines, %d of them also live, %d lost, %d replaced by an equal line, %d doubled in %d chats, at most %d requests", chats, lines, shared, lost, replaced, doubled, doubledChats, requests)
			if shared < chats || doubled > shared {
				t.Fatalf("only %d of %d fetched lines were also live", shared, lines)
			}
		})
	}
}
