package bouncer

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// moreMoves sets how many moves of each kind TestRandomMovesLoseNothing makes
// when somebody runs it by hand.
const moreMoves = "BLABBRR__RANDOM_MOVES"

const randomRoom, randomDetached, randomDirect = "#lounge", "#quiet", "direct "

type moveTrouble struct{ steps, jumps, breaks, restarts bool }

type randomLine struct{ chat, nick, text string }

type randomSaid struct {
	randomLine
	at    domain.UnixMilli
	since time.Time
}

type randomCounts struct{ moves, moved, lines, direct, lost, apart, doubled atomic.Int64 }

// randomMove is one move while people talk, clocks step and connections break.
type randomMove struct {
	*awaySoju
	random *rand.Rand
	irc    *simnet.Server
	old    bool
	breaks int
	broken uint64

	mu   guard.Mutex
	kept map[randomLine]int
	// apart counts the messages that soju stamped more than a minute before
	// the newest one that blabbrr has, and that no live connection brought.
	apart  map[randomLine]int
	newest map[string]domain.UnixMilli
	mark   domain.UnixMilli
	// began is when blabbrr first looked, if nobody wants the old messages.
	began  domain.UnixMilli
	missed domain.UnixMilli
	// said has what a broken connection may not have brought, and hidden what
	// was missed in a channel that then detached before the catch-up came.
	said, hidden []randomSaid
	early        bool
	away         bool
	alone        bool
	// direct counts what people said on the direct connection, each with its own words.
	direct, directBreaks int
	// straggles is set while soju stores what it sends to nobody.
	straggles, straggled atomic.Bool
}

func (m *randomMove) chance(oneIn int) bool { return m.random.IntN(oneIn) == 0 }

func (m *randomMove) keeps(chat string, said simnet.Archived) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.early && !m.old {
		return
	}
	line, alone := randomLine{chat, said.Nick, said.Text}, m.alone && chat == randomDetached
	m.kept[line]++
	at := ircconn.Trusted(domain.UnixMilli(said.At.UnixMilli()), time.Now())
	switch {
	case alone:
		if at < max(m.began, m.newest[chat])-60_000 {
			m.apart[line]++
		}
	case m.straggles.Load(), m.away:
		if at < max(m.mark, m.missed)-60_000 {
			m.apart[line]++
		}
		if m.away {
			m.missed = max(m.missed, at)
		}
	default:
		if at < m.mark-60_000 {
			m.said = append(m.said, randomSaid{line, at, time.Now()})
		}
		m.mark = max(m.mark, at)
	}
	if m.away && !alone && chat == randomDetached {
		m.hidden = append(m.hidden, randomSaid{line, at, time.Now()})
	}
	m.newest[chat] = max(m.newest[chat], at)
}

func (m *randomMove) setAway(away bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.away && !away:
		m.mark, m.missed = max(m.mark, m.missed), 0
		if !m.alone {
			m.hidden = nil
		}
	case away && !m.away:
		for _, late := range m.said {
			if time.Since(late.since) < 100*time.Millisecond {
				m.apart[late.randomLine]++
			}
		}
	}
	m.away, m.said = away, nil
}

func (m *randomMove) detach() {
	m.mu.Lock()
	m.alone = true
	m.mu.Unlock()
	m.server.Detach(randomDetached)
}

func (m *randomMove) speak() { speakWith(m.random, m.server.Say) }

// straggle makes soju store messages after it said that the network is off.
func (m *randomMove) straggle(random *rand.Rand) func(string, []string) {
	return func(command string, _ []string) {
		if command != "USER" || !m.server.Paused("sim") || !m.straggled.CompareAndSwap(false, true) {
			return
		}
		m.straggles.Store(true)
		for range random.IntN(3) {
			speakWith(random, m.server.Straggle)
		}
		m.straggles.Store(false)
		if random.IntN(2) == 0 {
			m.server.HoldArchive()
			time.AfterFunc(time.Duration(random.IntN(40))*time.Millisecond, m.server.ReleaseArchive)
		}
	}
}

// speakDirectly talks on the IRC server while the move can still turn back.
func (m *randomMove) speakDirectly(breaks bool) {
	if !slices.Contains(m.irc.Members(randomRoom), "silt") {
		return
	}
	for range m.random.IntN(3) {
		nick, target := "zeph", randomRoom
		if m.chance(3) {
			nick, target = "oak", "silt"
		}
		m.irc.Say(nick, target, randomDirect+strconv.Itoa(m.direct))
		m.direct++
	}
	if breaks && m.directBreaks > 0 && m.chance(8) {
		m.directBreaks--
		m.irc.DropConnections()
	}
}

// compareDirect checks what blabbrr received, which is what it answered the ping after.
func (m *randomMove) compareDirect(t *testing.T, total *randomCounts) {
	t.Helper()
	received := m.irc.Confirmed()
	if _, err := perform(t.Context(), m.b, func(context.Context) (struct{}, error) { return struct{}{}, nil }); err != nil {
		t.Fatal(err)
	}
	saved := make(map[string]int)
	for _, chat := range []string{randomRoom, "oak"} {
		for _, message := range m.room(t, chat) {
			if strings.HasPrefix(message.Text, randomDirect) {
				saved[message.Text]++
			}
		}
	}
	for _, text := range received {
		if total.direct.Add(1); saved[text] == 0 {
			total.lost.Add(1)
			t.Errorf("%q was received directly and lost", text)
		}
	}
	for text, times := range saved {
		if times > 1 {
			t.Errorf("%q was received directly and shows %d times", text, times)
		}
	}
}

func speakWith(random *rand.Rand, say func(nick, target, text string)) {
	people := []string{"zeph", "wren", "oak", "fern", "ivy", "moss"}
	nick, target, text := people[random.IntN(len(people))], randomRoom, strconv.Itoa(random.IntN(4))
	switch random.IntN(8) {
	case 0, 1, 2:
		target = "silt"
	case 3:
		target = randomDetached
	case 4:
		nick = "silt"
	case 5:
		nick, target = "guest"+strconv.Itoa(random.IntN(5)), "silt"
	}
	for range 1 + random.IntN(3) {
		say(nick, target, text)
	}
}

func (m *randomMove) speakLongAgo(now time.Time) {
	for i := range m.random.IntN(40) {
		chat, nick := "oak", "oak"
		if m.chance(2) {
			chat, nick = []string{randomRoom, randomDetached}[m.random.IntN(2)], "wren"
		}
		text := "long ago " + strconv.Itoa(i)
		if m.old && m.chance(2) {
			text = strconv.Itoa(m.random.IntN(4))
		}
		m.server.Keep(chat, simnet.Archived{At: now.Add(-time.Duration(m.random.IntN(40*24*3600)) * time.Second), Nick: nick, Text: text})
	}
}

// signedIn returns the sign-in that is caught up, or 0.
func (m *randomMove) signedIn(t *testing.T) uint64 {
	t.Helper()
	generation, err := perform(t.Context(), m.b, func(context.Context) (uint64, error) {
		running, err := m.b.running(m.id)
		if err != nil || running.catchUp == nil || !running.catchUp.current || running.session == nil || running.session.Generation() != running.catchUp.registration {
			return 0, err
		}
		return running.catchUp.registration, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return generation
}

func (m *randomMove) stir(t *testing.T, trouble moveTrouble) {
	t.Helper()
	m.speak()
	if trouble.steps && m.chance(6) {
		m.server.ShiftClock(time.Duration(m.random.IntN(40_000)-20_000) * time.Millisecond)
	}
	if trouble.jumps && m.chance(12) {
		m.server.ShiftClock(time.Duration(m.random.IntN(4*3600)-2*3600) * time.Second)
	}
	if m.chance(25) {
		m.detach()
	}
	if m.breaks > 0 && (trouble.breaks || trouble.restarts) && m.chance(10) {
		m.breaks--
		m.broken = m.signedIn(t)
		m.setAway(true)
		if trouble.restarts && (!trouble.breaks || m.chance(2)) {
			m.broken = 0
			m.stop()
			for range m.random.IntN(6) {
				m.speak()
			}
			m.start(t)
		} else {
			m.server.DropConnections()
		}
	} else if now := m.signedIn(t); now != 0 && now != m.broken {
		m.setAway(false)
	}
	rest(t.Context(), time.Duration(m.random.IntN(3000))*time.Microsecond)
}

func (m *randomMove) state(t *testing.T) domain.SojuMove {
	t.Helper()
	move, err := m.b.reader.SojuMove(t.Context(), m.id)
	if err != nil {
		t.Fatal(err)
	}
	return move.SojuMove
}

func (m *randomMove) compare(t *testing.T, moved bool, total *randomCounts) {
	t.Helper()
	saved := make(map[randomLine]int)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, missed := range m.hidden {
		if missed.at < m.newest[randomDetached]-60_000 {
			m.apart[missed.randomLine]++
		}
	}
	chats := make(map[string]bool)
	for line := range m.kept {
		chats[line.chat] = true
	}
	for chat := range chats {
		for _, message := range m.room(t, chat) {
			saved[randomLine{chat, message.Nick, message.Text}]++
		}
	}
	for line, times := range m.kept {
		if line.chat == randomDetached && !moved {
			continue
		}
		total.lines.Add(int64(times))
		lost := max(0, times-saved[line])
		apart := min(lost, m.apart[line])
		total.apart.Add(int64(apart))
		if lost -= apart; lost > 0 {
			total.lost.Add(int64(lost))
			t.Errorf("%s lost %q of %s %d times out of %d, %d of them by their time", line.chat, line.text, line.nick, lost, times, apart)
		}
	}
	for line, times := range saved {
		if strings.HasPrefix(line.text, randomDirect) {
			continue
		}
		more := times - m.kept[line]
		switch {
		case more <= 0 || m.kept[line] == 0 && line.chat == randomDetached:
			continue
		case m.kept[line] == 0:
			t.Errorf("%s has %q of %s, which is older than wanted", line.chat, line.text, line.nick)
		case !m.old || !m.archive.TextLogs:
			t.Errorf("%s has %q of %s %d times too often", line.chat, line.text, line.nick, more)
		}
		total.doubled.Add(int64(more))
	}
}

func moveAtRandom(t *testing.T, random *rand.Rand, trouble moveTrouble, total *randomCounts) {
	m := &randomMove{random: random, kept: make(map[randomLine]int), apart: make(map[randomLine]int), newest: make(map[string]domain.UnixMilli), early: true, breaks: 2, directBreaks: 2}
	m.old = m.chance(2)
	followed := m.chance(2)
	archive := &simnet.Archive{Live: true, TextLogs: m.chance(2), Kept: m.keeps}
	m.awaySoju = sojuThatKeeps(t, archive, func(config *domain.NetworkConfig) {
		if followed {
			config.Channels = append(config.Channels, domain.ChannelConfig{Name: randomDetached})
		}
	})
	m.options.Move, m.options.SojuPatience = MoveTiming{Retry: 20 * time.Millisecond, Patience: waitLimit}, waitLimit
	if !followed {
		m.detach()
	}
	var err error
	if m.irc, err = simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Receipts: true, Registration: m.straggle(rand.New(rand.NewPCG(random.Uint64(), 0)))}); err != nil {
		t.Fatal(err)
	}
	if m.chance(4) {
		m.irc.Hold("silt")
		m.options.Move.Patience = 300 * time.Millisecond
	}
	if !m.chance(4) {
		m.speakLongAgo(time.Now())
	}
	m.start(t)
	m.catchesUp(t)
	mark, err := m.b.reader.SojuMark(t.Context(), m.id)
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.early = false
	if !m.old {
		m.began = mark.Chats.Began
	}
	m.mu.Unlock()
	for range m.random.IntN(30) {
		m.stir(t, trouble)
	}
	request := MoveRequest{Network: m.id, Address: m.irc.Addr(), Nick: "silt", Channels: []MoveChannel{{Name: randomRoom}}, OldMessages: m.old}
	if _, err := m.b.StartMove(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	expired := time.After(3 * waitLimit)
	for m.state(t).State.Active() {
		m.stir(t, trouble)
		m.speakDirectly(trouble.breaks)
		select {
		case <-expired:
			t.Fatalf("the move is %+v", m.state(t))
		default:
		}
	}
	ended := m.state(t)
	if moved := ended.State == domain.MoveMoved; moved {
		total.moved.Add(1)
	} else if m.server.Paused("sim") {
		t.Errorf("the move ended as %+v, and soju is paused", ended)
	} else {
		m.catchesUp(t)
		m.server.Say("zeph", randomRoom, "the end")
		holds(t, "everything that was said to arrive", func() bool {
			return slices.Contains(textsOf(m.room(t, randomRoom)), "the end")
		})
	}
	total.moves.Add(1)
	m.compare(t, ended.State == domain.MoveMoved, total)
	m.compareDirect(t, total)
	m.stop()
}

func TestRandomMovesLoseNothing(t *testing.T) {
	t.Parallel()
	moves := 6
	if more, err := strconv.Atoi(os.Getenv(moreMoves)); err == nil {
		moves = more
	} else if !errors.Is(err, strconv.ErrSyntax) {
		t.Fatal(err)
	}
	for name, trouble := range map[string]moveTrouble{
		"nothing unusual":       {},
		"the clock steps":       {steps: true, breaks: true},
		"the clock jumps":       {jumps: true},
		"the connection breaks": {breaks: true},
		"blabbrr restarts":      {restarts: true},
		"all of it":             {steps: true, jumps: true, breaks: true, restarts: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			total := &randomCounts{}
			for move := range moves {
				t.Run(strconv.Itoa(move), func(t *testing.T) {
					moveAtRandom(t, rand.New(rand.NewPCG(uint64(move), 413)), trouble, total)
				})
			}
			t.Log(fmt.Sprint(total.moves.Load(), " moves, ", total.moved.Load(), " off soju, ", total.lines.Load(), " messages, ", total.direct.Load(), " received directly, ", total.lost.Load(), " lost, ", total.apart.Load(), " lost by their time, ", total.doubled.Load(), " twice"))
			if total.moved.Load() == 0 {
				t.Error("no network moved")
			}
		})
	}
}
