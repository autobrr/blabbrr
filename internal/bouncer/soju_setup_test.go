package bouncer

import (
	"encoding/json/v2"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func behindSoju(t *testing.T, name string, irc *simnet.Server, channels ...string) simnet.Upstream {
	t.Helper()
	host, port, err := net.SplitHostPort(irc.Addr())
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return simnet.Upstream{Name: name, Host: host, Port: number, Nick: "silt", State: "connected", Channels: channels, Archive: &simnet.Archive{}}
}

func listen(t *testing.T, options simnet.Options) *simnet.Server {
	t.Helper()
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func startSetup(t *testing.T, upstreams ...simnet.Upstream) (chat, *simnet.Server, SojuLogin) {
	t.Helper()
	soju := listen(t, simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Upstreams: upstreams})
	return startChatWith(t, simnet.Options{}, quickMoves(waitLimit)), soju, SojuLogin{Address: soju.Addr(), Username: "silt", Password: "hunter2"}
}

func choose(offer SojuOffer) SojuChoice {
	choice := SojuChoice{Soju: offer.Soju, MoveRequest: MoveRequest{
		Network: offer.Network, Address: offer.Address, TLS: offer.TLS, Nick: offer.Nick, Username: offer.Username, Realname: offer.Realname,
		OldMessages: offer.History == SojuHistoryAvailable,
	}}
	for _, room := range offer.Channels {
		if room.Join {
			choice.Channels = append(choice.Channels, MoveChannel{Name: room.Name})
		}
	}
	return choice
}

func (c chat) endsMoving(t *testing.T, count int) map[domain.NetworkID]domain.SojuMove {
	t.Helper()
	ended := make(map[domain.NetworkID]domain.SojuMove)
	for len(ended) < count {
		move := c.waitFor(t, "a move to end", func(event domain.Event) bool {
			changed, ok := event.(domain.SojuMoveChanged)
			return ok && !changed.Move.State.Active()
		}).(domain.SojuMoveChanged).Move
		ended[move.Network] = move
	}
	return ended
}

func TestThePreviewOfSojuTellsWhatEachNetworkNeedsAndChangesNothing(t *testing.T) {
	irc := listen(t, simnet.Options{})
	fresh := behindSoju(t, "Fresh", irc, "#lounge [joined]", "#locked [joined]", "#vault [joined]", "#left [parted]")
	fresh.Account, fresh.Modes = "wanderer", map[string]string{"#lounge": "+nt", "#locked": "+ntk sesame", "#vault": "+i"}
	silent := behindSoju(t, "Silent", irc)
	silent.HidesChannels = func() bool { return true }
	c, soju, login := startSetup(t, fresh, silent, behindSoju(t, "Added", irc), behindSoju(t, "Elsewhere", irc), behindSoju(t, "Moved", irc))
	for _, config := range []domain.NetworkConfig{
		{Name: "first", Address: soju.Addr(), Nick: "silt", Account: "silt/Added@one", Disabled: true},
		{Name: "second", Address: soju.Addr(), Nick: "silt", Account: "silt/added@two", Disabled: true},
		{Name: "other way", Address: "soju.test:6697", Nick: "silt", Account: "silt/Elsewhere@one", Disabled: true},
		{Name: "direct", Address: irc.Addr(), Nick: "silt", FromSoju: sojuOrigin(login, "5"), Disabled: true},
	} {
		config.Secrets.AccountPassword = "hunter2"
		if _, err := c.bouncer.AddNetwork(t.Context(), config); err != nil {
			t.Fatal(err)
		}
	}
	before, err := c.bouncer.store.Networks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	login.Address = " " + login.Address
	offers, err := c.bouncer.PreviewSoju(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	type offered struct {
		name, through string
		added, direct bool
		history       SojuHistory
		complete      bool
		channels      int
	}
	got := make([]offered, 0, len(offers))
	for _, offer := range offers {
		got = append(got, offered{offer.Name, offer.Through, offer.Network != 0, offer.Direct, offer.History, offer.Complete, len(offer.Channels)})
	}
	want := []offered{
		{"first", "", true, false, SojuHistoryAvailable, false, 0},
		{"second", "", true, false, SojuHistoryAvailable, false, 0},
		{"other way", "soju.test:6697", true, false, "", false, 0},
		{"Fresh", "", false, false, SojuHistoryAvailable, true, 4},
		{"direct", "", true, true, "", false, 0},
		{"Silent", "", false, false, SojuHistoryAvailable, false, 0},
	}
	if !slices.Equal(got, want) {
		t.Errorf("the preview offers\n%+v, want\n%+v", got, want)
	}
	seen := offers[3]
	if seen.Login != "password" || seen.Account != "wanderer" || seen.Address != irc.Addr() || seen.Channels[1].Key != "known" || !seen.Channels[2].InviteOnly || seen.Channels[3].Join {
		t.Errorf("the new network is offered as %+v", seen)
	}
	if text, err := json.Marshal(offers); err != nil || strings.Contains(string(text), "sesame") || strings.Contains(string(text), "hunter2") {
		t.Errorf("the preview tells a secret: %s, %v", text, err)
	}
	after, err := c.bouncer.store.Networks(t.Context())
	if err != nil || len(after) != len(before) {
		t.Errorf("the preview left %d networks instead of %d: %v", len(after), len(before), err)
	}
	if moves, err := c.bouncer.reader.SojuMoves(t.Context()); err != nil || len(moves) != 0 || soju.Paused("Fresh") {
		t.Errorf("the preview began %+v: %v", moves, err)
	}
}

func TestThePreviewKeepsWhatSojuSaidBeforeItWentAway(t *testing.T) {
	for _, test := range []struct {
		until           string
		login, account  string
		channels, joins int
	}{
		{"sasl status", "", "", 0, 0},
		{"MODE #", "password", "wanderer", 3, 2},
	} {
		t.Run(test.until, func(t *testing.T) {
			upstream := behindSoju(t, "Fresh", listen(t, simnet.Options{}), "#lounge [joined]", "#locked [joined]", "#left [parted]")
			upstream.Account, upstream.Archive = "wanderer", nil
			upstream.Modes = map[string]string{"#lounge": "+nt", "#locked": "+ntk sesame"}
			c, soju, login := startSetup(t, upstream)
			control, err := ircconn.OpenSojuControl(t.Context(), ircconn.HistoryLogin{Address: soju.Addr(), Password: login.Password, Nick: "silt", Network: "Fresh", Account: "silt/Fresh@test"})
			if err != nil {
				t.Fatal(err)
			}
			defer control.Close()
			if err := control.Pause(t.Context()); err != nil {
				t.Fatal(err)
			}
			wire := listenBetween(t, soju.Addr())
			wire.watch(func(out bool, text string) bool { return !out || !strings.Contains(text, test.until) })
			login.Address = wire.address
			offers, err := c.bouncer.PreviewSoju(t.Context(), login)
			if err != nil || len(offers) != 1 {
				t.Fatalf("the preview offers %+v: %v", offers, err)
			}
			offer := offers[0]
			if offer.Login != test.login || offer.Account != test.account || !offer.Paused || offer.History != SojuHistoryMemory || offer.Complete {
				t.Errorf("the preview offers %+v", offer)
			}
			joins := 0
			for _, room := range offer.Channels {
				if room.Checked || room.Key != "none" || room.InviteOnly {
					t.Errorf("the preview claims to know how people get into %+v", room)
				}
				if room.Join {
					joins++
				}
			}
			if len(offer.Channels) != test.channels || joins != test.joins {
				t.Errorf("the preview offers the channels %+v", offer.Channels)
			}
		})
	}
}

func TestThePreviewKnowsThatSojuKeepsNoMessages(t *testing.T) {
	forgetful := behindSoju(t, "Forgetful", listen(t, simnet.Options{}), "#lounge [joined]")
	forgetful.Archive = nil
	c, _, login := startSetup(t, forgetful)
	if offers, err := c.bouncer.PreviewSoju(t.Context(), login); err != nil || len(offers) != 1 || offers[0].History != SojuHistoryMemory {
		t.Errorf("the preview offers %+v: %v", offers, err)
	}
}

func TestOneRequestAddsNetworksAndMovesThemAll(t *testing.T) {
	first, second := listen(t, simnet.Options{}), listen(t, simnet.Options{})
	c, soju, login := startSetup(t, behindSoju(t, "Fresh", first, "#lounge [joined]", "#noise [joined]"), behindSoju(t, "Added", second, "#lounge [joined]"))
	if _, err := c.bouncer.ImportSoju(t.Context(), login, []string{"Added"}, false); err != nil {
		t.Fatal(err)
	}
	offers, err := c.bouncer.PreviewSoju(t.Context(), login)
	if err != nil || len(offers) != 2 {
		t.Fatalf("the preview offers %+v: %v", offers, err)
	}
	choices := []SojuChoice{choose(offers[0]), choose(offers[1])}
	choices[1].Channels = choices[1].Channels[:1]
	queued, err := c.bouncer.MoveFromSoju(t.Context(), login, choices)
	if err != nil || len(queued) != 2 || queued[0].Network != offers[0].Network || queued[1].Network == 0 {
		t.Fatalf("the request answered %+v: %v", queued, err)
	}
	for network, move := range c.endsMoving(t, 2) {
		if move.State != domain.MoveMoved || len(move.Channels) != 0 {
			t.Errorf("network %d ended as %+v", network, move)
		}
	}
	waitForMembers(t, first, "#lounge", "silt")
	waitForMembers(t, second, "#lounge", "silt")
	if slices.Contains(first.Members("#noise"), "silt") {
		t.Error("the move joined a channel that was not chosen")
	}
	if !soju.Paused("Fresh") || !soju.Paused("Added") {
		t.Error("soju still connects a network that moved")
	}
	job, err := c.bouncer.reader.SojuJob(t.Context(), queued[1].Network)
	if err != nil || job.Active() {
		t.Errorf("the old messages of the new network are %+v: %v", job, err)
	}
	again, err := c.bouncer.PreviewSoju(t.Context(), login)
	if err != nil || !again[0].Direct || !again[1].Direct {
		t.Errorf("after the move the preview offers %+v: %v", again, err)
	}
}

func TestARequestWithOneBadNetworkChangesNone(t *testing.T) {
	irc := listen(t, simnet.Options{})
	c, soju, login := startSetup(t, behindSoju(t, "One", irc, "#lounge [joined]"), behindSoju(t, "Two", irc, "#lounge [joined]"))
	offers, err := c.bouncer.PreviewSoju(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	good := choose(offers[0])
	for name, test := range map[string]struct {
		change func(*SojuChoice)
		says   string
	}{
		"no password":        {func(c *SojuChoice) { c.Account = "wanderer" }, "Two: enter both the SASL account and its password"},
		"no address":         {func(c *SojuChoice) { c.Address = "" }, "Two: enter the IRC server and port"},
		"the soju address":   {func(c *SojuChoice) { c.Address = soju.Addr() }, "Two: enter the address of the IRC server instead"},
		"an unknown network": {func(c *SojuChoice) { c.Soju = "9" }, "Find the networks again"},
		"a network twice":    {func(c *SojuChoice) { c.Soju = good.Soju }, "Find the networks again"},
		"a stranger":         {func(c *SojuChoice) { c.Network = 1 }, "Two: soju or blabbrr changed meanwhile"},
	} {
		bad := choose(offers[1])
		test.change(&bad)
		if _, err := c.bouncer.MoveFromSoju(t.Context(), login, []SojuChoice{good, bad}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: want an invalid request that says %q, got %v", name, test.says, err)
		}
	}
	if _, err := c.bouncer.MoveFromSoju(t.Context(), login, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("a request without networks answered %v", err)
	}
	saved, err := c.bouncer.store.Networks(t.Context())
	if err != nil || len(saved) != 1 {
		t.Errorf("%d networks are saved: %v", len(saved), err)
	}
	if moves, err := c.bouncer.reader.SojuMoves(t.Context()); err != nil || len(moves) != 0 {
		t.Errorf("%+v moves are saved: %v", moves, err)
	}
}

type quietWire struct {
	mu   guard.Mutex
	sent []string
}

func (q *quietWire) take() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.sent)
}

func TestThePreviewSaysNothingToTheIRCServer(t *testing.T) {
	for _, soju := range [][2]string{{"v0.6.0", "fs"}, {"v0.6.0", "db"}, {"v0.8.2", "fs"}, {"v0.8.2", "db"}, {"v0.11.1", "fs"}, {"v0.11.1", "db"}, {"v0.11.1", "memory"}} {
		t.Run(soju[0]+" "+soju[1], func(t *testing.T) {
			t.Parallel()
			server := listen(t, simnet.Options{})
			server.Join("zeph", "#lounge")
			wire, quiet := listenBetween(t, server.Addr()), &quietWire{}
			behind := backlogtest.StartSoju(t, soju[0], soju[1], wire.address, backlogtest.SojuTalk{})
			waitForMembers(t, server, "#lounge", "silt")
			rest(t.Context(), 300*time.Millisecond)
			wire.watch(func(out bool, text string) bool {
				if out && !strings.HasPrefix(text, "PING") && !strings.HasPrefix(text, "PONG") {
					quiet.mu.Lock()
					defer quiet.mu.Unlock()
					quiet.sent = append(quiet.sent, text)
				}
				return true
			})
			reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
			login := SojuLogin{Address: behind.Address, Username: "silt", Password: "disposable"}
			for range 2 {
				offers, err := reader.chat.PreviewSoju(t.Context(), login)
				if err != nil || len(offers) != 1 {
					t.Fatalf("the preview offers %+v: %v", offers, err)
				}
				history := map[bool]SojuHistory{true: SojuHistoryMemory, false: SojuHistoryAvailable}[soju[1] == "memory"]
				if offer := offers[0]; !offer.Complete || offer.History != history || !slices.ContainsFunc(offer.Channels, func(room PlannedRoom) bool { return room.Name == "#lounge" && room.Join && room.Checked }) {
					t.Errorf("the preview offers %+v", offer)
				}
			}
			rest(t.Context(), 300*time.Millisecond)
			sent := quiet.take()
			if soju[0] == "v0.6.0" {
				sent = slices.DeleteFunc(sent, func(text string) bool { return strings.HasPrefix(text, "AWAY") })
			}
			if len(sent) != 0 {
				t.Errorf("soju passed on %q", sent)
			}
		})
	}
}

func TestFiveNewNetworksMoveFromOneRequestAndSurviveAStop(t *testing.T) {
	t.Parallel()
	for _, soju := range [][2]string{{"v0.6.0", "fs"}, {"v0.8.2", "fs"}, {"v0.8.2", "db"}, {"v0.11.1", "fs"}, {"v0.11.1", "db"}} {
		t.Run(soju[0]+" "+soju[1], func(t *testing.T) {
			t.Parallel()
			moveFiveNew(t, soju[0], soju[1])
		})
	}
}

func moveFiveNew(t *testing.T, version, store string) {
	five := startFive(t, version, store)
	path := filepath.Join(t.TempDir(), "chat.db")
	reader := startReader(t, path)
	var offers []SojuOffer
	holds(t, "soju to connect all networks", func() bool {
		var err error
		offers, err = reader.chat.PreviewSoju(t.Context(), five.login)
		return err == nil && len(offers) == len(five.names) && !slices.ContainsFunc(offers, func(offer SojuOffer) bool { return offer.State != "connected" || !offer.Complete })
	})
	choices := make([]SojuChoice, 0, len(offers))
	for _, offer := range offers {
		choice := choose(offer)
		i := slices.Index(five.names, offer.Name)
		choice.Address, choice.Username = five.wires[i].address, directUser
		if i > 0 {
			choice.Channels = append(choice.Channels, MoveChannel{Name: "#" + offer.Name})
		}
		choices = append(choices, choice)
	}
	five.wires[2].watch(func(out bool, text string) bool { return !out || !opens(text) })
	moves, err := reader.chat.MoveFromSoju(t.Context(), five.login, choices)
	if err != nil {
		t.Fatal(err)
	}
	holds(t, "a network to move", func() bool {
		saved, err := reader.chat.reader.SojuMoves(t.Context())
		return err == nil && slices.ContainsFunc(saved, func(move history.MoveRecord) bool { return move.State == domain.MoveMoved })
	})
	reader.stop()
	reader = startReader(t, path)
	for i, move := range moves {
		name := offers[i].Name
		at := slices.Index(five.names, name)
		ended := waitForMove(t, reader.chat, move.Network, nil)
		settings, err := reader.chat.NetworkSettings(t.Context(), move.Network)
		if err != nil {
			t.Fatal(err)
		}
		if at == 2 {
			if ended.State != domain.MoveFailed || ended.Paused || ended.Reason == "" || settings.Address != five.login.Address {
				t.Errorf("%s ended as %+v on %s", name, ended, settings.Address)
			}
			continue
		}
		if ended.State != domain.MoveMoved || len(ended.Channels) != 0 || settings.Address != five.wires[at].address {
			t.Errorf("%s ended as %+v on %s", name, ended, settings.Address)
		}
		room := map[bool]string{true: "#lounge", false: "#" + name}[at == 0]
		waitForMembers(t, five.servers[at], room, "silt")
		five.servers[at].Say("zeph", room, "the end")
		waitForLine(t, reader.chat, move.Network, room, "the end")
	}
}
