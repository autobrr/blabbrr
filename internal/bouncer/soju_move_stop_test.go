package bouncer

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const childDatabase = "BLABBRR__MOVE_TEST_DATABASE"

// TestMoveInAProcess is blabbrr as a process of its own, for the tests that stop it.
func TestMoveInAProcess(t *testing.T) {
	path := os.Getenv(childDatabase)
	if path == "" {
		t.Skip("other tests start this one")
	}
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGTERM)
	reader := startReader(t, path)
	var request MoveRequest
	if err := json.UnmarshalRead(os.Stdin, &request); err != nil {
		t.Fatal(err)
	}
	reader.hearsLive(t, request.Network)
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	go func() {
		if _, err := reader.chat.StartMove(t.Context(), request); err != nil {
			_, _ = fmt.Fprintln(os.Stdout, "error", err)
		}
	}()
	for {
		select {
		case <-stopped:
			reader.stop()
			return
		case event := <-reader.events.Events():
			if changed, ok := event.(domain.SojuMoveChanged); ok {
				_, _ = fmt.Fprintln(os.Stdout, "state", changed.Move.State, changed.Move.Reason)
			}
		}
	}
}

type stopPoint struct {
	name string
	// soju and direct match what passes on the two connections at the moment of the stop.
	soju, direct func(out bool, text string) bool
	state        domain.SojuMoveState
	fails        bool
	// talks lets people talk on the direct connection before the stop.
	talks bool
	// quiets ends the talk during the last look and lets the move go on once
	// blabbrr has read all of it. So nothing is on its way at the stop.
	quiets bool
	// late is said on the direct connection once the move is saved. blabbrr
	// stops as soon as it has read that, like on any direct network.
	late string
}

func carries(out bool, part string) func(bool, string) bool {
	return func(went bool, text string) bool { return went == out && strings.Contains(text, part) }
}

// once lets the first matching text pass, because the checks before the move send the same.
func once(match func(bool, string) bool) func(bool, string) bool {
	seen := false
	return func(out bool, text string) bool {
		if !match(out, text) {
			return false
		}
		first := !seen
		seen = true
		return !first
	}
}

// lastLook matches the first question about chats after soju was asked to pause.
func lastLook() func(bool, string) bool {
	paused := false
	return func(out bool, text string) bool {
		paused = paused || carries(true, "-enabled false")(out, text)
		return paused && carries(true, "CHATHISTORY TARGETS")(out, text)
	}
}

func stopPoints() []stopPoint {
	return []stopPoint{
		{name: "waiting is saved", state: domain.MoveWaiting},
		{name: "checking is saved", state: domain.MoveChecking},
		{name: "soju did not get the pause yet", soju: carries(true, "-enabled false")},
		{name: "soju paused and blabbrr did not hear it", soju: carries(false, "updated network")},
		{name: "fetching is saved", state: domain.MoveFetching},
		{name: "the direct connection opens", direct: once(carries(true, "NICK "))},
		{name: "the direct connection joins", direct: carries(true, "JOIN ")},
		{name: "the direct connection has joined", direct: carries(false, " 366 ")},
		{name: "the last look has begun", soju: lastLook(), talks: true},
		{name: "moved is saved", state: domain.MoveMoved, quiets: true},
		{name: "a message arrives after moved is saved", state: domain.MoveMoved, quiets: true, late: "on its way"},
		{name: "returning is saved", state: domain.MoveReturning, fails: true},
		{name: "soju did not get the resume yet", soju: carries(true, "-enabled true"), fails: true},
		{name: "soju resumed and blabbrr did not hear it", soju: once(carries(false, "updated network")), fails: true},
		{name: "failed is saved", state: domain.MoveFailed, fails: true},
	}
}

func TestAStopBetweenAnyTwoStepsEndsOnOneSide(t *testing.T) {
	t.Parallel()
	stores := [][2]string{{"v0.8.2", "db"}, {"v0.11.1", "fs"}, {"v0.8.2", "fs"}, {"v0.11.1", "db"}}
	turn := 0
	for _, how := range []os.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		for i := range stopPoints() {
			soju, point := stores[turn%len(stores)], stopPoints()[i]
			turn++
			t.Run(fmt.Sprintf("%v %s %s %s", how, point.name, soju[0], soju[1]), func(t *testing.T) {
				t.Parallel()
				stopDuringMove(t, soju[0], soju[1], point, how)
			})
		}
	}
}

func stopDuringMove(t *testing.T, version, store string, point stopPoint, how os.Signal) {
	rig := startRig(t, version, store, simnet.Options{}, backlogtest.SojuTalk{})
	stopTalking := rig.talk.start(t)
	direct := listenBetween(t, rig.server.Addr())
	path := filepath.Join(t.TempDir(), "chat.db")
	reader := startReader(t, path)
	network := reader.importSim(t, rig.wire.address, false)
	reader.hearsLive(t, network)
	waitForRoom(t, reader.chat, network, "zephyr")
	request := reader.request(t, network)
	request.Address = direct.address
	rig.talk.sayEverywhere("blabbrr is here")
	for _, name := range []string{"#lounge", "zephyr"} {
		waitForLine(t, reader.chat, network, name, "blabbrr is here")
	}
	rest(t.Context(), 50*time.Millisecond)
	reader.hearsLive(t, network)
	resumeTalk := rig.talk.pause()
	defer resumeTalk()
	reader.stop()

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMoveInAProcess$", "-test.v") //nolint:gosec // G204: this test binary
	child.Env = append(os.Environ(), childDatabase+"="+path)
	child.Stderr = os.Stderr
	asked, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	told, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	halt := sync.OnceFunc(func() { _ = child.Process.Signal(how) })
	stopAt := func(match func(bool, string) bool) func(bool, string) bool {
		if match == nil {
			return func(bool, string) bool { return true }
		}
		return func(out bool, text string) bool {
			if !match(out, text) {
				return true
			}
			if point.talks {
				rest(t.Context(), 300*time.Millisecond)
			}
			halt()
			<-ended
			return false
		}
	}
	watched, looks := stopAt(point.soju), lastLook()
	var quieting guard.Mutex
	talksAgain := func() {}
	quiet := sync.OnceFunc(func() {
		talksAgain = rig.talk.pause()
		rig.server.Say("zeph", "#lounge", "before the last look")
		rig.talk.said = append(rig.talk.said, "zeph before the last look")
		for read := false; !read && rest(t.Context(), time.Millisecond); {
			read = slices.Contains(rig.server.Received(), "zeph before the last look")
		}
	})
	rig.wire.watch(func(out bool, text string) bool {
		quieting.Lock()
		if point.quiets && looks(out, text) {
			quiet()
		}
		quieting.Unlock()
		return watched(out, text)
	})
	var opened int
	refuse := func(out bool, text string) bool {
		if carries(true, "NICK ")(out, text) {
			opened++
		}
		return opened < 2
	}
	passing := stopAt(point.direct)
	if point.fails {
		passing = refuse
	}
	var joined atomic.Int64
	var late atomic.Bool
	direct.watch(func(out bool, text string) bool {
		if late.Load() && carries(true, "PONG")(out, text) {
			halt()
			<-ended
			return true
		}
		if !passing(out, text) {
			return false
		}
		if carries(false, " 366 ")(out, text) {
			joined.CompareAndSwap(0, int64(rig.talk.length()))
		}
		return true
	})
	var states []string
	reading := make(chan struct{})
	go func() {
		defer close(reading)
		for lines := bufio.NewScanner(told); lines.Scan(); {
			kind, text, _ := strings.Cut(lines.Text(), " ")
			if kind == "ready" {
				resumeTalk()
			}
			if kind == "state" || kind == "error" {
				states = append(states, text)
			}
			if state, _, _ := strings.Cut(text, " "); kind == "state" && point.state != "" && domain.SojuMoveState(state) == point.state {
				if point.late != "" {
					late.Store(true)
					rig.server.Say("zeph", "#lounge", point.late)
					continue
				}
				halt()
			}
		}
	}()
	if err := json.MarshalWrite(asked, request); err != nil {
		t.Fatal(err)
	}
	_ = asked.Close()
	expired := time.AfterFunc(2*movePatience+2*sojuWaits, func() { _ = child.Process.Signal(syscall.SIGQUIT) })
	<-reading
	resumeTalk()
	_ = child.Wait()
	close(ended)
	quieting.Lock()
	talksAgain()
	quieting.Unlock()
	if !expired.Stop() {
		t.Fatalf("the move never came to %q or blabbrr did not stop there: %q", point.name, states)
	}
	if joined := int(joined.Load()); joined > 0 {
		rig.between = rig.heardSince(joined)
	}
	rig.wire.watch(nil)
	if !point.fails {
		direct.watch(nil)
	}

	reader = startReader(t, path)
	if _, err := reader.chat.reader.SojuMove(t.Context(), network); err != nil {
		t.Fatalf("no move is saved after %q: %v", states, err)
	}
	own := personalMessage{room: "#lounge", text: "typed after the stop", tag: "after-the-stop"}
	sending := make(chan error, 1)
	sayBehind(t, reader.chat, network, own, sending)
	move := waitForMove(t, reader.chat, network, nil)
	want := domain.MoveMoved
	if point.fails {
		want = domain.MoveFailed
	}
	if move.State != want || move.State == domain.MoveFailed && (move.Reason == "" || move.Paused) {
		t.Fatalf("the move ended as %+v after %q", move, states)
	}
	if err := <-sending; err != nil {
		t.Errorf("the message that waited failed: %v", err)
	}
	stopTalking()
	reader.hearsLive(t, network)
	rest(t.Context(), talkPace)
	waitForMembers(t, rig.server, "#lounge", "silt")
	rig.talk.sayEverywhere("the end")
	for _, name := range rig.rooms {
		waitForLine(t, reader.chat, network, name, "the end")
	}
	if paused := rig.paused(t); paused == point.fails {
		t.Errorf("soju has the network paused: %v, and the move is %s", paused, move.State)
	}
	settings, err := reader.chat.NetworkSettings(t.Context(), network)
	if err != nil {
		t.Fatal(err)
	}
	if straight := settings.Address == direct.address; straight == point.fails {
		t.Errorf("blabbrr connects to %s after the move %s", settings.Address, move.State)
	}
	if record, err := reader.chat.store.SojuMovePlan(t.Context(), network); err == nil {
		t.Errorf("the login is still saved for %s", record.Config.Address)
	}
	mostTwice := 0
	switch {
	case store == "fs" && point.state == domain.MoveWaiting:
		// Equal messages from one second can swap places when blabbrr comes back before the old ones are here.
		// What arrived both ways before them then shows twice, see ADR 0012.
		mostTwice = 100
	case how == syscall.SIGKILL:
		// soju repeats what was saved but not confirmed, which is a few milliseconds of talk.
		mostTwice = 5
	}
	rig.checkMoved(t, reader.chat, network, []personalMessage{own}, mostTwice)
	if !point.fails {
		rig.checkOrder(t, reader.chat, network)
	}
	if point.late == "" {
		return
	}
	room, err := reader.chat.reader.BufferNamed(t.Context(), network, "#lounge")
	if err != nil {
		t.Fatal(err)
	}
	texts := textsOf(wholeRoom(t, reader.chat, room.ID))
	times := len(texts) - len(slices.DeleteFunc(slices.Clone(texts), func(text string) bool { return text == point.late }))
	if times > 1 || how == syscall.SIGTERM && times != 1 {
		t.Errorf("the message that was on its way at the stop is saved %d times", times)
	}
}

func (r *sojuRig) paused(t *testing.T) bool {
	t.Helper()
	answers := func() []string {
		r.follower.mu.Lock()
		defer r.follower.mu.Unlock()
		return slices.DeleteFunc(slices.Clone(r.follower.heard), func(line string) bool { return !strings.HasPrefix(line, "BouncerServ sim ") })
	}
	before := len(answers())
	r.follower.send("PRIVMSG BouncerServ :network status")
	for expired, tick := time.After(sojuWaits), time.Tick(20*time.Millisecond); ; {
		if now := answers(); len(now) > before {
			return strings.Contains(now[len(now)-1], "[disabled")
		}
		select {
		case <-tick:
		case <-expired:
			t.Fatal("BouncerServ did not answer")
		}
	}
}
