package bouncer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// longestPause leaves a slow machine room. It usually takes a third of a second.
const longestPause = 5 * time.Second

type movingRig struct {
	*sojuRig
	reader  *sojuReader
	network domain.NetworkID
	direct  *sojuWire
	request MoveRequest
	own     []personalMessage
	sending []chan error
	states  []domain.SojuMoveState
	// speaks picks the states in which blabbrr says something. Without it that is every state.
	speaks func(domain.SojuMoveState) bool
}

type during struct {
	state domain.SojuMoveState
	do    func()
}

// move runs one move to its end, and says something in every state on the way.
func (m *movingRig) move(t *testing.T, acts ...during) domain.SojuMove {
	t.Helper()
	if _, err := m.reader.chat.StartMove(t.Context(), m.request); err != nil {
		t.Fatal(err)
	}
	return m.ends(t, acts...)
}

func (m *movingRig) ends(t *testing.T, acts ...during) domain.SojuMove {
	t.Helper()
	m.states = nil
	for expired := time.After(6 * sojuWaits); ; {
		select {
		case event := <-m.reader.events.Events():
			changed, ok := event.(domain.SojuMoveChanged)
			if !ok || changed.Move.Network != m.network {
				continue
			}
			move := changed.Move
			if len(m.states) == 0 || m.states[len(m.states)-1] != move.State {
				m.states = append(m.states, move.State)
				if m.speaks == nil || m.speaks(move.State) {
					m.say(t, "said while "+string(move.State)+" "+rand.Text())
				}
				for _, act := range acts {
					if act.state == move.State {
						act.do()
					}
				}
			}
			if !move.State.Active() {
				return move
			}
		case <-expired:
			t.Fatalf("the move never ended after %v", m.states)
		}
	}
}

func (m *movingRig) say(t *testing.T, text string) {
	message, answer := personalMessage{room: "#lounge", text: text, tag: rand.Text()}, make(chan error, 1)
	m.own, m.sending = append(m.own, message), append(m.sending, answer)
	sayBehind(t, m.reader.chat, m.network, message, answer)
}

func (m *movingRig) checkSide(t *testing.T, move domain.SojuMove, moved, paused bool) {
	t.Helper()
	if state := map[bool]domain.SojuMoveState{true: domain.MoveMoved, false: domain.MoveFailed}[moved]; move.State != state || !moved && move.Reason == "" {
		t.Errorf("the move ended as %+v after %v", move, m.states)
	}
	if move.Paused != paused {
		t.Errorf("the move says paused %v", move.Paused)
	}
	if now := m.paused(t); now != paused {
		t.Errorf("soju has the network paused: %v, after %v", now, m.states)
	}
	settings, err := m.reader.chat.NetworkSettings(t.Context(), m.network)
	if err != nil {
		t.Fatal(err)
	}
	if straight := settings.Address == m.request.Address; straight != moved {
		t.Errorf("blabbrr connects to %s", settings.Address)
	}
	if _, err := m.reader.chat.store.SojuMovePlan(t.Context(), m.network); err == nil {
		t.Error("the login is still saved")
	}
}

func (m *movingRig) neverPaused(t *testing.T) {
	t.Helper()
	if slices.Contains(m.states, domain.MovePausing) {
		t.Errorf("the move paused soju before it stopped: %v", m.states)
	}
}

// finish compares every message once nobody speaks anymore.
func (m *movingRig) finish(t *testing.T, stopTalking func()) {
	t.Helper()
	for i, answer := range m.sending {
		if err := <-answer; err != nil {
			t.Errorf("%q failed: %v", m.own[i].text, err)
		}
	}
	stopTalking()
	rest(t.Context(), talkPace)
	m.talk.sayEverywhere("the end")
	for _, name := range m.rooms {
		waitForLine(t, m.reader.chat, m.network, name, "the end")
	}
	m.checkMoved(t, m.reader.chat, m.network, m.own, 0)
}

func (m *movingRig) reason(t *testing.T, move domain.SojuMove, part string) {
	t.Helper()
	if !strings.Contains(move.Reason, part) {
		t.Errorf("the reason is %q", move.Reason)
	}
}

type moveCase struct {
	name     string
	versions []string
	options  simnet.Options
	settings []string
	timing   MoveTiming
	before   func(t *testing.T, rig *sojuRig)
	run      func(t *testing.T, m *movingRig, stopTalking func())
}

func opens(text string) bool { return strings.Contains(text, "NICK silt\r\n") }

func moveCases() []moveCase {
	secret := simnet.ChannelOptions{Name: "#secret", Access: map[string]string{"silt": "o"}}
	return []moveCase{
		{name: "a wrong password", options: simnet.Options{Accounts: map[string]string{"silt": "right"}}, run: func(t *testing.T, m *movingRig, stopTalking func()) {
			m.request.Account, m.request.AccountPassword = "silt", "wrong"
			move := m.move(t)
			m.reason(t, move, "refused the account name or password")
			m.neverPaused(t)
			m.checkSide(t, move, false, false)
			m.request.AccountPassword = "right"
			m.checkSide(t, m.move(t), true, true)
			m.finish(t, stopTalking)
		}},
		{name: "a server that refuses SASL", run: func(t *testing.T, m *movingRig, _ func()) {
			m.request.Account, m.request.AccountPassword = "silt", "wrong"
			move := m.move(t)
			m.neverPaused(t)
			m.checkSide(t, move, false, false)
		}},
		{name: "an untrusted certificate", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			address, pin := secure(t, m.direct.address)
			m.request.Address, m.request.TLS = address, true
			move := m.move(t)
			if move.Untrusted != pin {
				t.Errorf("the certificate is %q instead of %q", move.Untrusted, pin)
			}
			m.neverPaused(t)
			m.checkSide(t, move, false, false)
			m.request.Pins = []string{pin}
			m.checkSide(t, m.move(t), true, true)
			m.finish(t, stopTalking)
		}},
		{name: "a server that cannot be reached", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			m.direct.watch(func(bool, string) bool { return false })
			move := m.move(t)
			m.reason(t, move, "could not connect to "+m.request.Address)
			m.neverPaused(t)
			m.checkSide(t, move, false, false)
			m.finish(t, stopTalking)
		}},
		{name: "a refused first connection", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			refused := 0
			m.direct.watch(func(out bool, text string) bool {
				if out && opens(text) {
					refused++
					return refused > 1
				}
				return true
			})
			m.checkSide(t, m.move(t), true, true)
			if refused < 2 {
				t.Errorf("the server saw %d connections", refused)
			}
			m.finish(t, stopTalking)
		}},
		{name: "a nick held for a minute", versions: []string{"v0.11.1"}, timing: MoveTiming{Retry: 5 * time.Second, Patience: 3 * time.Minute}, run: func(t *testing.T, m *movingRig, stopTalking func()) {
			var since time.Time
			move := m.move(t, during{domain.MoveFetching, func() {
				since = time.Now()
				m.server.Hold("silt")
				time.AfterFunc(time.Minute, func() { m.server.Quit("silt", "Ping timeout") })
			}})
			if held := time.Since(since); held < time.Minute {
				t.Errorf("the move ended after %v", held)
			}
			m.checkSide(t, move, true, true)
			m.finish(t, stopTalking)
		}},
		{name: "a nick held for good", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			move := m.move(t, during{domain.MoveFetching, func() { m.server.Hold("silt") }},
				during{domain.MoveReturning, func() { m.server.Quit("silt", "Ping timeout") }})
			m.reason(t, move, "still uses the nick silt")
			m.checkSide(t, move, false, false)
			m.finish(t, stopTalking)
		}},
		{name: "soju is away on the way back", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			refuse := func(out bool, text string) bool { return !out || !opens(text) }
			move := m.move(t, during{domain.MoveFetching, func() { m.direct.watch(refuse) }}, during{domain.MoveReturning, func() {
				m.wire.watch(func(bool, string) bool { return false })
				m.wire.drop(true)
				m.wire.drop(false)
				time.AfterFunc(3*time.Second, func() { m.wire.watch(nil) })
			}})
			m.checkSide(t, move, false, false)
			m.finish(t, stopTalking)
		}},
		{name: "a refused resume", versions: []string{"v0.11.1"}, settings: []string{"max-user-networks 1"}, run: func(t *testing.T, m *movingRig, _ func()) {
			refuse := func(out bool, text string) bool { return !out || !opens(text) }
			move := m.move(t, during{domain.MoveFetching, func() {
				m.direct.watch(refuse)
				m.follower.send("PRIVMSG BouncerServ :network create -addr irc+insecure://" + m.server.Addr() + " -name net2 -nick other")
			}})
			m.reason(t, move, "soju did not turn the network on again")
			m.reason(t, move, "network update sim -enabled true")
			m.checkSide(t, move, false, true)
			m.follower.send("PRIVMSG BouncerServ :network delete net2")
			m.follower.send("PRIVMSG BouncerServ :network update sim -enabled true")
			m.checkSide(t, m.ends(t), false, false)
		}},
		{name: "a network that was paused already", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			m.follower.send("PRIVMSG BouncerServ :network update -enabled false")
			for !m.paused(t) {
				rest(t.Context(), 20*time.Millisecond)
			}
			plan, err := m.reader.chat.PlanMove(t.Context(), m.network)
			if err != nil || !plan.Paused || len(plan.Channels) != 1 || !plan.Channels[0].Join {
				t.Errorf("the plan is %+v: %v", plan, err)
			}
			refuse := func(out bool, text string) bool { return !out || !opens(text) }
			m.speaks = func(domain.SojuMoveState) bool { return false }
			move := m.move(t, during{domain.MoveFetching, func() { m.direct.watch(refuse) }})
			m.checkSide(t, move, false, true)
			m.direct.watch(nil)
			m.speaks = func(state domain.SojuMoveState) bool { return state.Holds() || !state.Active() }
			m.checkSide(t, m.move(t), true, true)
			m.finish(t, stopTalking)
		}},
		{name: "an invite-only channel", options: simnet.Options{InviteBot: "Gate", InviteKey: "sesame", Channels: []simnet.ChannelOptions{secret}}, before: joinSecret, run: func(t *testing.T, m *movingRig, stopTalking func()) {
			move := m.move(t)
			m.neverPaused(t)
			m.checkSide(t, move, false, false)
			if len(move.Channels) != 1 || move.Channels[0].Name != "#secret" || move.Channels[0].Needs != domain.NeedsInvite {
				t.Errorf("the refused channels are %+v", move.Channels)
			}
			m.request.InviteCommands = []string{"Gate enter #secret silt sesame"}
			move = m.move(t)
			m.checkSide(t, move, true, true)
			if members := m.server.Members("#secret"); len(move.Channels) != 0 || !slices.Contains(members, "silt") {
				t.Errorf("the channel has %v and the move left out %+v", members, move.Channels)
			}
			m.finish(t, stopTalking)
		}},
		{name: "an invite-only channel that is left behind", options: simnet.Options{Channels: []simnet.ChannelOptions{secret}}, before: joinSecret, run: func(t *testing.T, m *movingRig, stopTalking func()) {
			for i := range m.request.Channels {
				m.request.Channels[i].Without = m.request.Channels[i].Name == "#secret"
			}
			move := m.move(t)
			m.checkSide(t, move, true, true)
			if len(move.Channels) != 1 || move.Channels[0].Name != "#secret" || move.Channels[0].Needs != domain.NeedsInvite {
				t.Errorf("the refused channels are %+v", move.Channels)
			}
			m.finish(t, stopTalking)
		}},
		{name: "a channel that closes during the move", options: simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#secret"}}}, before: func(t *testing.T, rig *sojuRig) {
			rig.follower.send("JOIN #secret")
			waitForMembers(t, rig.server, "#secret", "silt")
		}, run: func(t *testing.T, m *movingRig, stopTalking func()) {
			move := m.move(t, during{domain.MoveFetching, func() { m.server.RequireInvites("#secret") }})
			m.checkSide(t, move, true, true)
			if len(move.Channels) != 1 || move.Channels[0].Name != "#secret" || move.Channels[0].Needs != domain.NeedsInvite {
				t.Errorf("the refused channels are %+v", move.Channels)
			}
			m.finish(t, stopTalking)
		}},
		{name: "old messages that never arrive", run: func(t *testing.T, m *movingRig, stopTalking func()) {
			m.wire.watch(func(out bool, text string) bool { return !out || !strings.Contains(text, "CHATHISTORY ") })
			move := m.move(t)
			m.reason(t, move, "The network did not move because its old messages did not all arrive. ")
			m.neverPaused(t)
			m.checkSide(t, move, false, false)
			m.wire.watch(nil)
			m.request.OldMessages = false
			m.checkSide(t, m.move(t), true, true)
			m.finish(t, stopTalking)
		}},
	}
}

func joinSecret(t *testing.T, rig *sojuRig) {
	rig.follower.send("JOIN #secret")
	waitForMembers(t, rig.server, "#secret", "silt")
	rig.server.RequireInvites("#secret")
}

func TestAMoveThatMeetsTroubleEndsOnOneSide(t *testing.T) {
	t.Parallel()
	stores := []string{"db", "fs"}
	for i, test := range moveCases() {
		versions := test.versions
		if versions == nil {
			versions = []string{"v0.8.2", "v0.11.1"}
		}
		for j, version := range versions {
			store := stores[(i+j)%2]
			t.Run(test.name+" "+version+" "+store, func(t *testing.T) {
				t.Parallel()
				runMoveCase(t, version, store, test)
			})
		}
	}
}

func runMoveCase(t *testing.T, version, store string, test moveCase) {
	rig := startRig(t, version, store, test.options, backlogtest.SojuTalk{Settings: test.settings})
	if test.before != nil {
		test.before(t, rig)
	}
	timing := test.timing
	if timing == (MoveTiming{}) {
		timing = MoveTiming{Retry: 200 * time.Millisecond, Patience: movePatience}
	}
	reader := startReaderWith(t, filepath.Join(t.TempDir(), "chat.db"), Options{Move: timing, SojuPatience: movePatience})
	network := reader.importSim(t, rig.wire.address, false)
	reader.hearsLive(t, network)
	stopTalking := rig.talk.start(t)
	waitForRoom(t, reader.chat, network, "zephyr")
	m := &movingRig{sojuRig: rig, reader: reader, network: network, direct: listenBetween(t, rig.server.Addr()), request: reader.request(t, network)}
	m.request.Address = m.direct.address
	test.run(t, m, stopTalking)
}

func waitForMembers(t *testing.T, server *simnet.Server, channel, nick string) {
	t.Helper()
	for expired, tick := time.After(sojuWaits), time.Tick(20*time.Millisecond); !slices.Contains(server.Members(channel), nick); {
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("%s is not in %s: %v", nick, channel, server.Members(channel))
		}
	}
}

// secure offers an address with TLS under a certificate that nobody trusts.
func secure(t *testing.T, address string) (secured, pin string) {
	t.Helper()
	certificate, err := simnet.Certificate(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := tls.NewListener(plain, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := (&net.Dialer{}).DialContext(context.WithoutCancel(t.Context()), "tcp", address)
			if err != nil {
				_ = client.Close()
				continue
			}
			for _, pair := range [][2]net.Conn{{client, server}, {server, client}} {
				go func() {
					_, _ = io.Copy(pair[0], pair[1])
					_ = pair[0].Close()
				}()
			}
		}
	}()
	return listener.Addr().String(), fmt.Sprintf("%x", sha256.Sum256(certificate.Certificate[0]))
}

func TestFiveNetworksMoveOneAtATimeAndAFailureHoldsUpNobody(t *testing.T) {
	t.Parallel()
	for _, soju := range [][2]string{{"v0.8.2", "fs"}, {"v0.11.1", "db"}} {
		t.Run(soju[0]+" "+soju[1], func(t *testing.T) {
			t.Parallel()
			moveFive(t, soju[0], soju[1])
		})
	}
}

type fiveNetworks struct {
	*sojuRig
	names   []string
	servers []*simnet.Server
	wires   []*sojuWire
	login   SojuLogin
}

func startFive(t *testing.T, version, store string) fiveNetworks {
	t.Helper()
	rig := startRig(t, version, store, simnet.Options{}, backlogtest.SojuTalk{})
	five := fiveNetworks{
		sojuRig: rig, names: []string{"sim", "net2", "net3", "net4", "net5"}, servers: []*simnet.Server{rig.server}, wires: []*sojuWire{listenBetween(t, rig.server.Addr())},
		login: SojuLogin{Address: rig.wire.address, Username: "silt", Password: "disposable"},
	}
	for _, name := range five.names[1:] {
		server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
		if err != nil {
			t.Fatal(err)
		}
		server.Join("zeph", "#"+name)
		five.servers, five.wires = append(five.servers, server), append(five.wires, listenBetween(t, server.Addr()))
		rig.follower.send("PRIVMSG BouncerServ :network create -addr irc+insecure://" + server.Addr() + " -name " + name + " -nick silt")
	}
	return five
}

func moveFive(t *testing.T, version, store string) {
	five := startFive(t, version, store)
	rig, names, servers, wires, login := five.sojuRig, five.names, five.servers, five.wires, five.login
	reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
	for expired := time.After(sojuWaits); ; {
		if offered, err := reader.chat.SojuNetworks(t.Context(), login); err == nil && len(offered) == len(names) {
			break
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-expired:
			t.Fatal("soju never offered all networks")
		}
	}
	imported, err := reader.chat.ImportSoju(t.Context(), login, names, false)
	if err != nil {
		t.Fatal(err)
	}
	room := func(i int) string { return map[bool]string{true: "#lounge", false: "#" + names[i]}[i == 0] }
	place := make(map[domain.NetworkID]int)
	for _, status := range imported {
		i := slices.Index(names, status.Name)
		place[status.ID] = i
		reader.hearsLive(t, status.ID)
		if i > 0 {
			if err := reader.chat.Join(t.Context(), status.ID, room(i), ""); err != nil {
				t.Fatal(err)
			}
		}
		waitForMembers(t, servers[i], room(i), "silt")
	}
	wires[2].watch(func(out bool, text string) bool { return !out || !opens(text) })
	for _, status := range imported {
		request := reader.request(t, status.ID)
		request.Address = wires[place[status.ID]].address
		if len(request.Channels) != 1 {
			t.Fatalf("the plan for %s joins %+v", status.Name, request.Channels)
		}
		if _, err := reader.chat.StartMove(t.Context(), request); err != nil {
			t.Fatal(err)
		}
	}
	ended, busy := make(map[int]domain.SojuMove), domain.NetworkID(0)
	for expired := time.After(8 * sojuWaits); len(ended) < len(names); {
		select {
		case event := <-reader.events.Events():
			changed, ok := event.(domain.SojuMoveChanged)
			if !ok || changed.Move.State == domain.MoveWaiting {
				continue
			}
			move := changed.Move
			if working := move.State.Active() && move.State != domain.MoveReturning; working && busy != 0 && busy != move.Network {
				t.Errorf("%s moves while %s does", names[place[move.Network]], names[place[busy]])
			} else if working {
				busy = move.Network
			} else if busy == move.Network {
				busy = 0
			}
			if !move.State.Active() {
				ended[place[move.Network]] = move
			}
		case <-expired:
			t.Fatalf("only %v ended", ended)
		}
	}
	for id, i := range place {
		want, address := domain.MoveMoved, wires[i].address
		if i == 2 {
			want, address = domain.MoveFailed, rig.wire.address
		}
		settings, err := reader.chat.NetworkSettings(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if ended[i].State != want || settings.Address != address {
			t.Errorf("%s ended as %+v on %s", names[i], ended[i], settings.Address)
		}
		waitForMembers(t, servers[i], room(i), "silt")
		servers[i].Say("zeph", room(i), "the end")
		waitForLine(t, reader.chat, id, room(i), "the end")
	}
}

func TestAMoveWithMoreThanAThousandChats(t *testing.T) {
	t.Parallel()
	for _, test := range []manyChats{
		{version: "v0.11.1", store: "db", chats: 1150, unit: time.Millisecond, old: true},
		{version: "v0.11.1", store: "fs", chats: 1150, unit: time.Second},
		// Importing text logs is slow, and the pause must be short with any number of chats.
		{version: "v0.8.2", store: "fs", chats: 300, unit: time.Second, old: true},
	} {
		t.Run(fmt.Sprintf("%s %s %d chats, old messages %v", test.version, test.store, test.chats, test.old), func(t *testing.T) {
			t.Parallel()
			moveManyChats(t, test)
		})
	}
}

type manyChats struct {
	version, store string
	chats          int
	unit           time.Duration
	old            bool
}

func moveManyChats(t *testing.T, test manyChats) {
	chats, now := make(map[string][]spoken), time.Now().UTC().Truncate(time.Second)
	for i := range test.chats {
		name := fmt.Sprintf("friend%d", i)
		chats[name] = oldTalk(name, name, 3, now.Add(-60*24*time.Hour-time.Duration(i)*24*time.Hour/3), time.Minute, test.unit)
	}
	rig := startRig(t, test.version, test.store, simnet.Options{}, backlogtest.SojuTalk{Chats: chats})
	reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
	network := reader.importSim(t, rig.wire.address, false)
	reader.hearsLive(t, network)
	stopTalking := rig.talk.start(t)
	waitForRoom(t, reader.chat, network, "zephyr")
	m := &movingRig{sojuRig: rig, reader: reader, network: network, direct: listenBetween(t, rig.server.Addr()), request: reader.request(t, network)}
	m.request.Address, m.request.OldMessages = m.direct.address, test.old
	var asked atomic.Int32
	rig.wire.watch(func(out bool, text string) bool {
		if out {
			asked.Add(int32(strings.Count(text, "CHATHISTORY ")))
		}
		return true
	})
	var paused time.Time
	var before int32
	move := m.move(t, during{domain.MoveFetching, func() { paused, before = time.Now(), asked.Load() }})
	took, requests := time.Since(paused), asked.Load()-before
	m.checkSide(t, move, true, true)
	t.Logf("nobody was connected for %v, and blabbrr asked soju for messages %d times meanwhile", took.Round(time.Millisecond), requests)
	if took > longestPause || requests > 30 {
		t.Errorf("the old chats prolonged the pause to %v and %d requests", took, requests)
	}
	m.finish(t, stopTalking)
	for name, want := range chats {
		room, err := reader.chat.reader.BufferNamed(t.Context(), network, name)
		if !test.old {
			if !errors.Is(err, history.ErrNotFound) {
				t.Errorf("%s came along: %v", name, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s is missing: %v", name, err)
		}
		checkRoom(t, name, wholeRoom(t, reader.chat, room.ID), want)
	}
}

func TestASojuThatKeepsNothingCanBeLeft(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v0.6.0", "v0.8.2", "v0.11.1"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			rig := startRig(t, version, "memory", simnet.Options{}, backlogtest.SojuTalk{})
			reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
			network := reader.importSim(t, rig.wire.address, false)
			reader.hearsLive(t, network)
			stopTalking := rig.talk.start(t)
			waitForRoom(t, reader.chat, network, "zephyr")
			m := &movingRig{sojuRig: rig, reader: reader, network: network, direct: listenBetween(t, rig.server.Addr()), request: reader.request(t, network)}
			m.request.Address = m.direct.address
			m.checkSide(t, m.move(t), true, true)
			m.keepsNothing = true
			m.finish(t, stopTalking)
		})
	}
}
