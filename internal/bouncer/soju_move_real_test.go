package bouncer

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const movePatience = 4 * time.Second

// directUser is the username that only the direct connections of blabbrr have.
const directUser = "direct"

type sojuRig struct {
	server   *simnet.Server
	soju     *backlogtest.Soju
	wire     *sojuWire
	follower *sojuFollower
	talk     *liveTalk
	rooms    []string
	echoes   bool
	// keepsNothing is set for a soju without a message store.
	keepsNothing bool
	// between is set when blabbrr was interrupted twice.
	between connected
	mu      guard.Mutex
	heard   []simnet.Heard
}

// connected is the talk that blabbrr heard on a direct connection between two
// interruptions, from the line after it joined to the last one it confirmed.
type connected struct{ joined, last int }

// checkGaps allows missing lines only next to an interruption.
func (c connected) checkGaps(t *testing.T, missing []int) {
	t.Helper()
	if len(missing) == 0 {
		return
	}
	near := func(lines []int, from, to int) {
		t.Helper()
		if len(lines) > 0 && to-from >= 2*len(lines)+20 {
			t.Errorf("%d messages are missing between %d and %d, not only the ones said while nobody was connected", len(lines), from, to)
		}
	}
	if c.last <= c.joined {
		near(missing, missing[0], missing[len(missing)-1])
		return
	}
	joined, _ := slices.BinarySearch(missing, c.joined)
	stopped, _ := slices.BinarySearch(missing, c.last+1)
	if heard := missing[joined:stopped]; len(heard) > 0 {
		t.Errorf("the messages %v are missing, and blabbrr was connected from %d to %d", heard, c.joined, c.last)
	}
	near(missing[:joined], missing[0], c.joined)
	near(missing[stopped:], c.last, missing[len(missing)-1])
}

// heardSince must run between two interruptions, before blabbrr connects again.
func (r *sojuRig) heardSince(joined int) connected {
	received := r.server.Received()
	r.talk.mu.Lock()
	defer r.talk.mu.Unlock()
	heard := connected{joined: joined}
	for i, line := range r.talk.said[joined:] {
		if !strings.HasSuffix(line, " ok") && slices.Contains(received, line) {
			heard.last = joined + i
		}
	}
	return heard
}

func startRig(t *testing.T, version, store string, options simnet.Options, talk backlogtest.SojuTalk) *sojuRig {
	t.Helper()
	options.ReceiptsOf = directUser
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	rig := &sojuRig{server: server, rooms: []string{"#lounge", "zephyr"}, echoes: len(options.Lacks) == 0}
	server.OnHeard(func(line simnet.Heard) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.heard = append(rig.heard, line)
	})
	for _, nick := range []string{"zeph", "elm", "zephyr"} {
		server.Join(nick, "#lounge")
	}
	rig.soju = backlogtest.StartSoju(t, version, store, server.Addr(), talk)
	rig.wire = listenBetween(t, rig.soju.Address)
	rig.follower = follow(t, rig.soju.Address)
	rig.talk = &liveTalk{server: server, follower: rig.follower}
	return rig
}

func (r *sojuRig) timesHeard(text string) (times int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, line := range r.heard {
		if line.Text == text {
			times++
		}
	}
	return times
}

func (r *sojuReader) importSim(t *testing.T, address string, old bool) domain.NetworkID {
	t.Helper()
	imported, err := r.chat.ImportSoju(t.Context(), SojuLogin{Address: address, Username: "silt", Password: "disposable"}, []string{"sim"}, old)
	if err != nil {
		t.Fatal(err)
	}
	return imported[0].ID
}

func (r *sojuReader) request(t *testing.T, network domain.NetworkID) MoveRequest {
	t.Helper()
	plan, err := r.chat.PlanMove(t.Context(), network)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Complete {
		t.Fatalf("soju did not tell everything: %+v", plan)
	}
	request := MoveRequest{Network: network, Address: plan.Address, TLS: plan.TLS, Nick: plan.Nick, Username: directUser, Realname: plan.Realname, OldMessages: true}
	for _, room := range plan.Channels {
		if room.Join {
			request.Channels = append(request.Channels, MoveChannel{Name: room.Name})
		}
	}
	return request
}

func waitForMove(t *testing.T, chat *Bouncer, network domain.NetworkID, seen func(domain.SojuMove)) domain.SojuMove {
	t.Helper()
	var last domain.SojuMove
	for expired, tick := time.After(4*sojuWaits), time.Tick(5*time.Millisecond); ; {
		record, err := chat.reader.SojuMove(t.Context(), network)
		if err != nil {
			t.Fatal(err)
		}
		if record.State != last.State && seen != nil {
			seen(record.SojuMove)
		}
		if last = record.SojuMove; !last.State.Active() {
			return last
		}
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("the move is still %+v", last)
		}
	}
}

type personalMessage struct{ room, text, tag string }

// saySame sends one message until the server accepts it, the way the clients do.
func saySame(ctx context.Context, chat *Bouncer, network domain.NetworkID, message personalMessage) error {
	for {
		room, err := chat.reader.BufferNamed(ctx, network, message.room)
		if err != nil {
			return err
		}
		_, err = chat.Send(ctx, SendRequest{Buffer: room.ID, Text: message.text, ClientTag: message.tag})
		if err == nil || !errors.Is(err, ErrOffline) && !errors.Is(err, context.DeadlineExceeded) || !rest(ctx, 50*time.Millisecond) {
			return err
		}
	}
}

func sayBehind(t *testing.T, chat *Bouncer, network domain.NetworkID, message personalMessage, answer chan<- error) {
	go func() {
		err := saySame(t.Context(), chat, network, message)
		select {
		case answer <- err:
		case <-t.Context().Done():
		}
	}()
}

// awaitOwn waits until the server has heard what blabbrr said and blabbrr has
// its answer. soju can hold a message back for longer than a send waits.
func (r *sojuRig) awaitOwn(t *testing.T, chat *Bouncer, network domain.NetworkID, own []personalMessage) {
	t.Helper()
	open := func() bool {
		for _, message := range own {
			if r.timesHeard(message.text) == 0 {
				return true
			}
			room, err := chat.reader.BufferNamed(t.Context(), network, message.room)
			if err != nil {
				t.Fatal(err)
			}
			if r.echoes && slices.ContainsFunc(wholeRoom(t, chat, room.ID), func(saved domain.Message) bool { return saved.Unconfirmed }) {
				return true
			}
		}
		return false
	}
	for expired, tick := time.After(sojuWaits), time.Tick(50*time.Millisecond); open(); {
		select {
		case <-tick:
		case <-expired:
			return
		}
	}
}

func (r *sojuRig) checkMoved(t *testing.T, chat *Bouncer, network domain.NetworkID, own []personalMessage, mostTwice int) {
	t.Helper()
	r.awaitOwn(t, chat, network, own)
	twice := 0
	saved := make(map[string]int)
	places := make(map[string][]string)
	for _, name := range r.rooms {
		room, err := chat.reader.BufferNamed(t.Context(), network, name)
		if err != nil {
			t.Fatal(err)
		}
		said := wholeRoom(t, chat, room.ID)
		counted := make(map[string]int)
		for _, message := range said {
			counted[spoken{Nick: message.Nick, Text: message.Text, Kind: message.Kind}.String()]++
			saved[message.Nick+" "+message.Text]++
			places[message.Nick+" "+message.Text] = append(places[message.Nick+" "+message.Text], fmt.Sprintf("%s %d at %s", name, message.ID, time.UnixMilli(int64(message.Time)).UTC().Format(time.StampMilli)))
			if message.Unconfirmed && r.echoes {
				t.Errorf("%s still has the unconfirmed message %q", name, message.Text)
			}
		}
		if r.keepsNothing {
			continue
		}
		for _, line := range r.soju.Said(t, name) {
			counted[line.String()]--
		}
		for line, more := range counted {
			if more < 0 {
				t.Errorf("%s lost %q %d times", name, line, -more)
			}
		}
	}
	received := make(map[string]bool)
	for _, line := range r.server.Received() {
		received[line] = true
	}
	r.talk.mu.Lock()
	var missing []int
	once := make(map[string]int)
	for _, line := range r.talk.said {
		once[line]++
	}
	for i, line := range r.talk.said {
		if saved[line] == 0 {
			if missing = append(missing, i); received[line] {
				t.Errorf("%q was received and lost", line)
			}
		} else if saved[line] > once[line] && !strings.HasSuffix(line, " ok") {
			if twice++; twice > mostTwice {
				t.Logf("%q shows as %q", line, places[line])
			}
		}
	}
	r.talk.mu.Unlock()
	r.between.checkGaps(t, missing)
	for _, message := range own {
		if times := r.timesHeard(message.text); times != 1 {
			t.Errorf("the IRC server heard %q %d times", message.text, times)
		}
		if times := saved["silt "+message.text]; times != 1 && (times == 0 || times > 1+mostTwice) {
			t.Errorf("%q is saved %d times", message.text, times)
		}
	}
	if twice > mostTwice {
		t.Errorf("%d messages show twice, and at most %d may", twice, mostTwice)
	}
	t.Logf("%d messages, %d said while nobody was connected, %d twice", len(r.talk.said), len(missing), twice)
}

// checkOrder expects what others said only on the direct connection below
// everything that they said while soju had the network.
func (r *sojuRig) checkOrder(t *testing.T, chat *Bouncer, network domain.NetworkID) {
	t.Helper()
	for _, name := range []string{"#lounge", "zephyr"} {
		inSoju := make(map[string]bool)
		for _, line := range r.soju.Said(t, name) {
			inSoju[line.String()] = true
		}
		room, err := chat.reader.BufferNamed(t.Context(), network, name)
		if err != nil {
			t.Fatal(err)
		}
		direct := ""
		for _, message := range wholeRoom(t, chat, room.ID) {
			line := spoken{Nick: message.Nick, Text: message.Text, Kind: message.Kind}.String()
			switch {
			case !strings.HasPrefix(message.Text, "live "):
			case !inSoju[line]:
				direct = line
			case direct != "":
				t.Errorf("%s shows %q from soju below %q from the direct connection", name, line, direct)
				return
			}
		}
	}
}

func TestANetworkMovesOffSojuWithoutLosingAMessage(t *testing.T) {
	t.Parallel()
	for _, soju := range []struct{ version, store string }{{"v0.8.2", "db"}, {"v0.8.2", "fs"}, {"v0.11.1", "db"}, {"v0.11.1", "fs"}, {"v0.5.2", "fs"}} {
		// CI installs only the versions that native/with-soju.sh names.
		if _, err := os.Stat(filepath.Join(os.Getenv("BLABBRR__SOJU"), soju.version)); soju.version == "v0.5.2" && err != nil { //nolint:gosec // G703: the folder that native/with-soju.sh makes
			continue
		}
		for _, ids := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s %s message IDs %v", soju.version, soju.store, ids), func(t *testing.T) {
				t.Parallel()
				options := simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#locked", Key: "sesame"}, {Name: "#quiet"}}}
				if !ids {
					options.Lacks = []string{"message-tags", "labeled-response", "echo-message"}
				}
				moveWhileEveryoneTalks(t, soju.version, soju.store, options)
			})
		}
	}
}

func moveWhileEveryoneTalks(t *testing.T, version, store string, options simnet.Options) {
	unit := time.Millisecond
	if store == "fs" {
		unit = time.Second
	}
	began := time.Now().Add(-60 * 24 * time.Hour).UTC().Truncate(time.Second)
	rig := startRig(t, version, store, options, backlogtest.SojuTalk{Detached: []string{"#quiet"}, Chats: map[string][]spoken{
		"#lounge": oldTalk("#lounge", "zeph", 1200, began, 1500*time.Second, unit), "zephyr": oldTalk("zephyr", "zephyr", 100, began, 5000*time.Second, unit),
	}})
	rig.follower.send("JOIN #locked sesame")
	rig.server.Join("fern", "#quiet")
	stopTalking := rig.talk.start(t)
	if !rest(t.Context(), sojuCalms) {
		t.Fatal("the test ended")
	}
	reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
	network := reader.importSim(t, rig.wire.address, false)
	reader.hearsLive(t, network)
	waitForRoom(t, reader.chat, network, "zephyr")
	request := reader.request(t, network)
	if len(request.Channels) != 2 {
		t.Fatalf("the plan joins %+v", request.Channels)
	}
	if _, err := reader.chat.StartMove(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	rig.follower.send("PRIVMSG elm :from the phone")
	rig.server.Say("fern", "#quiet", "nobody here sees this live")
	var own []personalMessage
	sending := make(chan error, 16)
	var held []domain.SojuMoveState
	move := waitForMove(t, reader.chat, network, func(move domain.SojuMove) {
		held = append(held, move.State)
		message := personalMessage{room: "#lounge", text: "said while " + string(move.State) + " " + strconv.Itoa(len(own)), tag: rand.Text()}
		own = append(own, message)
		sayBehind(t, reader.chat, network, message, sending)
	})
	if move.State != domain.MoveMoved || len(move.Channels) != 0 || !move.Paused {
		t.Fatalf("the move ended as %+v after %v", move, held)
	}
	for range own {
		if err := <-sending; err != nil {
			t.Error(err)
		}
	}
	rig.follower.send("PRIVMSG elm :soju has it paused")
	stopTalking()
	rest(t.Context(), talkPace)
	rig.talk.sayEverywhere("the end")
	for _, name := range []string{"#lounge", "zephyr"} {
		waitForLine(t, reader.chat, network, name, "the end")
	}
	rig.rooms = append(rig.rooms, "elm")
	// ADR 0012 says when messages can show twice.
	mostTwice := 0
	switch {
	case version == "v0.5.2":
		// Its text logs have whole seconds and its live messages have milliseconds.
		mostTwice = 300
	case slices.Contains(options.Lacks, "echo-message"):
		// soju stamps your own messages and the server stamps the others, so soju can keep them in another order.
		mostTwice = 100
	}
	rig.checkMoved(t, reader.chat, network, own, mostTwice)
	rig.checkOrder(t, reader.chat, network)
	quiet, err := reader.chat.reader.BufferNamed(t.Context(), network, "#quiet")
	if err != nil || !quiet.Closed || quiet.Unread != 0 {
		t.Errorf("the detached channel is %+v: %v", quiet, err)
	} else if said := textsOf(wholeRoom(t, reader.chat, quiet.ID)); !slices.Contains(said, "nobody here sees this live") {
		t.Errorf("the detached channel only has %q", said)
	}
	if members := rig.server.Members("#locked"); !slices.Contains(members, "silt") {
		t.Errorf("blabbrr is not in the channel with a key: %v", members)
	}
	rig.follower.mu.Lock()
	if rig.follower.lost != nil {
		t.Errorf("the other client was disconnected: %v", rig.follower.lost)
	}
	rig.follower.mu.Unlock()
}

func waitForRoom(t *testing.T, chat *Bouncer, network domain.NetworkID, name string) {
	t.Helper()
	for expired, tick := time.After(sojuWaits), time.Tick(20*time.Millisecond); ; {
		if _, err := chat.reader.BufferNamed(t.Context(), network, name); err == nil {
			return
		}
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("%s never appeared", name)
		}
	}
}
