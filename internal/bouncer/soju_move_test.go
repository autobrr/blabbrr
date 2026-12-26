package bouncer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type leaving struct {
	chat
	soju, irc *simnet.Server
	network   domain.NetworkID
	request   MoveRequest
	heard     chan string
}

func quickMoves(patience time.Duration) Options {
	return Options{Move: MoveTiming{Retry: 20 * time.Millisecond, Patience: patience}, SojuPatience: patience}
}

func startLeaving(t *testing.T, upstream simnet.Upstream, irc simnet.Options, options Options) leaving {
	t.Helper()
	l := leaving{heard: make(chan string, 64)}
	var err error
	if l.irc, err = simnet.Listen(t.Context(), "127.0.0.1:0", irc); err != nil {
		t.Fatal(err)
	}
	l.irc.OnHeard(func(line simnet.Heard) {
		select {
		case l.heard <- line.Text:
		case <-t.Context().Done():
		}
	})
	host, port, err := net.SplitHostPort(l.irc.Addr())
	if err != nil {
		t.Fatal(err)
	}
	upstream.Name, upstream.Host, upstream.Nick, upstream.State = "sim", host, "silt", "connected"
	if upstream.Port, err = strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
	if upstream.Channels == nil {
		upstream.Channels = []string{"#lounge [joined]"}
	}
	if upstream.Archive == nil {
		upstream.Archive = &simnet.Archive{}
	}
	if l.soju, err = simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Upstreams: []simnet.Upstream{upstream}}); err != nil {
		t.Fatal(err)
	}
	l.chat = startChatWith(t, simnet.Options{}, options)
	imported, err := l.bouncer.ImportSoju(t.Context(), SojuLogin{Address: l.soju.Addr(), Username: "silt", Password: "hunter2"}, []string{"sim"}, false)
	if err != nil {
		t.Fatal(err)
	}
	l.network = imported[0].ID
	l.waitFor(t, "soju to be ready", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == l.network && changed.Status.Phase == domain.PhaseReady
	})
	if err := l.bouncer.Join(t.Context(), l.network, "#lounge", ""); err != nil {
		t.Fatal(err)
	}
	waitForMembers(t, l.soju, "#lounge", "silt")
	l.request = MoveRequest{Network: l.network, Address: l.irc.Addr(), Nick: "silt", Channels: []MoveChannel{{Name: "#lounge"}}}
	return l
}

func (l leaving) start(t *testing.T) {
	t.Helper()
	if move, err := l.bouncer.StartMove(t.Context(), l.request); err != nil || move.State != domain.MoveWaiting {
		t.Fatalf("starting answered %+v: %v", move, err)
	}
}

func (l leaving) reaches(t *testing.T, state domain.SojuMoveState) domain.SojuMove {
	t.Helper()
	return l.waitFor(t, "the move to be "+string(state), func(event domain.Event) bool {
		changed, ok := event.(domain.SojuMoveChanged)
		if ok && !changed.Move.State.Active() && changed.Move.State != state {
			t.Fatalf("the move ended as %+v, want %s", changed.Move, state)
		}
		return ok && changed.Move.State == state
	}).(domain.SojuMoveChanged).Move
}

func (l leaving) savedOnce(t *testing.T, text string) {
	t.Helper()
	times := 0
	for _, said := range textsOf(wholeRoom(t, l.bouncer, l.room(t, l.network, "#lounge").ID)) {
		if said == text {
			times++
		}
	}
	if times != 1 {
		t.Errorf("%q is saved %d times", text, times)
	}
}

func (l leaving) hears(t *testing.T, text string) {
	t.Helper()
	select {
	case heard := <-l.heard:
		if heard != text {
			t.Errorf("the IRC server heard %q, want %q", heard, text)
		}
	case <-time.After(waitLimit):
		t.Fatalf("the IRC server never heard %q", text)
	}
	select {
	case more := <-l.heard:
		t.Errorf("the IRC server also heard %q", more)
	default:
	}
}

func TestThePlanOfAMoveNamesWhatChannelsNeedAndNoKey(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{
		Account:  "wanderer",
		Channels: []string{"#lounge [joined]", "#locked [joined]", "#hidden [joined]", "#secret [joined]", "#new [joined]", "#quiet [joined, detached]"},
		Modes:    map[string]string{"#lounge": "+nt", "#locked": "+ntk sesame", "#hidden": "+k *", "#secret": "+i"},
	}, simnet.Options{}, Options{})
	plan, err := l.bouncer.PlanMove(t.Context(), l.network)
	if err != nil {
		t.Fatal(err)
	}
	type need struct {
		join, inviteOnly, checked bool
		key                       string
	}
	want := map[string]need{
		"#lounge": {true, false, true, "none"}, "#locked": {true, false, true, "known"}, "#hidden": {true, false, true, "unknown"},
		"#secret": {true, true, true, "none"}, "#new": {true, false, false, "none"}, "#quiet": {false, false, false, "none"},
	}
	for _, room := range plan.Channels {
		if got := (need{room.Join, room.InviteOnly, room.Checked, room.Key}); got != want[room.Name] {
			t.Errorf("%s is planned as %+v, want %+v", room.Name, got, want[room.Name])
		}
		delete(want, room.Name)
	}
	if len(want) > 0 || plan.Address != l.irc.Addr() || plan.Login != "password" || plan.Account != "wanderer" || plan.Paused || !plan.Complete {
		t.Errorf("the plan is %+v and lacks %v", plan, want)
	}
	if text, err := json.Marshal(plan); err != nil || strings.Contains(string(text), "sesame") || strings.Contains(string(text), "hunter2") {
		t.Errorf("the plan tells a secret: %s, %v", text, err)
	}
	if _, err := l.bouncer.PlanMove(t.Context(), 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("a direct network got a plan: %v", err)
	}
}

func TestWhileAMoveHoldsTheNetworkMessagesWaitAndNothingElseChangesIt(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{}, simnet.Options{}, quickMoves(waitLimit))
	l.irc.Hold("silt")
	l.start(t)
	l.reaches(t, domain.MoveConnecting)
	ctx, room := t.Context(), l.room(t, l.network, "#lounge").ID
	if !l.soju.Paused("sim") {
		t.Error("soju is not paused")
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := l.bouncer.Send(short, SendRequest{Buffer: room, Text: "waits", ClientTag: "one"}); !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrMoving) {
		t.Errorf("a message did not wait: %v", err)
	}
	brief, end := context.WithTimeout(ctx, 50*time.Millisecond)
	defer end()
	if _, err := l.bouncer.Raw(brief, l.network, "MODE #lounge +n", nil); !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrMoving) {
		t.Errorf("a line of an IRC client did not wait: %v", err)
	}
	for name, change := range map[string]func() error{
		"an edit": func() error {
			_, err := l.bouncer.EditNetwork(ctx, l.network, NetworkEdit{Address: "elsewhere.test:6697", Nick: "silt"})
			return err
		},
		"a disconnect":  func() error { _, err := l.bouncer.SetConnected(ctx, l.network, false); return err },
		"a removal":     func() error { return l.bouncer.RemoveNetwork(ctx, l.network) },
		"a join":        func() error { return l.bouncer.Join(ctx, l.network, "#other", "") },
		"a part":        func() error { return l.bouncer.Part(ctx, l.network, "#lounge", "") },
		"a second move": func() error { _, err := l.bouncer.StartMove(ctx, l.request); return err },
		"old messages":  func() error { _, err := l.bouncer.BringOldMessages(ctx, l.network); return err },
	} {
		if err := change(); !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrMoving) {
			t.Errorf("%s went through: %v", name, err)
		}
	}
	sent := make(chan error, 1)
	sayBehind(t, l.bouncer, l.network, personalMessage{room: "#lounge", text: "waits", tag: "one"}, sent)
	l.irc.Quit("silt", "Ping timeout")
	if move := l.reaches(t, domain.MoveMoved); !move.Paused || len(move.Channels) != 0 {
		t.Errorf("the move ended as %+v", move)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	l.hears(t, "waits")
	l.savedOnce(t, "waits")
	snapshot, err := l.bouncer.Snapshot(ctx)
	if err != nil || len(snapshot.SojuMoves) != 1 || snapshot.SojuMoves[0].State != domain.MoveMoved {
		t.Errorf("the snapshot holds %+v: %v", snapshot.SojuMoves, err)
	}
}

func TestAMoveThatSojuRefusesLeavesTheNetworkThere(t *testing.T) {
	refused := "maximum number of networks reached"
	for _, check := range []struct {
		name     string
		upstream simnet.Upstream
		paused   bool
		reason   []string
	}{
		{"pause", simnet.Upstream{RefusesPause: refused}, false, []string{"soju did not pause the network: " + refused, "network update sim -enabled false"}},
		{"resume", simnet.Upstream{RefusesResume: refused}, true, []string{"still uses the nick silt", "soju did not turn the network on again: " + refused, "network update sim -enabled true"}},
	} {
		t.Run(check.name, func(t *testing.T) {
			l := startLeaving(t, check.upstream, simnet.Options{}, quickMoves(200*time.Millisecond))
			l.irc.Hold("silt")
			l.start(t)
			move := l.reaches(t, domain.MoveFailed)
			for _, part := range check.reason {
				if !strings.Contains(move.Reason, part) {
					t.Errorf("the reason %q lacks %q", move.Reason, part)
				}
			}
			if move.Paused != check.paused || l.soju.Paused("sim") != check.paused {
				t.Errorf("paused is %v, and soju has it %v", move.Paused, l.soju.Paused("sim"))
			}
			if err := saySame(t.Context(), l.bouncer, l.network, personalMessage{room: "#lounge", text: "still here", tag: "one"}); err != nil {
				t.Fatal(err)
			}
			l.savedOnce(t, "still here")
			if _, err := l.bouncer.EditNetwork(t.Context(), l.network, NetworkEdit{Address: l.soju.Addr(), Nick: "silt", Account: "silt/sim", Name: "renamed"}); err != nil {
				t.Errorf("the network cannot be edited after the move failed: %v", err)
			}
		})
	}
}

func TestBlabbrrStopsWhileANetworkCannotGoBackToSojuYet(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{}, simnet.Options{}, quickMoves(200*time.Millisecond))
	l.irc.Hold("silt")
	l.start(t)
	l.reaches(t, domain.MoveConnecting)
	l.soju.Close()
	l.waitFor(t, "blabbrr to keep trying", func(event domain.Event) bool {
		changed, ok := event.(domain.SojuMoveChanged)
		return ok && changed.Move.State == domain.MoveReturning && strings.Contains(changed.Move.Reason, notBackYet)
	})
	l.stop()
}

func TestAMoveStopsBeforeThePauseForAChannelThatWouldKeepYouOut(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{
		Channels: []string{"#lounge [joined]", "#secret [joined]", "#hidden [joined]", "#locked [joined]"},
		Modes:    map[string]string{"#secret": "+i", "#hidden": "+k *", "#locked": "+k sesame"},
	}, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#secret", InviteOnly: true}, {Name: "#hidden", Key: "other"}, {Name: "#locked", Key: "sesame"}}}, quickMoves(waitLimit))
	l.request.Channels = []MoveChannel{{Name: "#lounge"}, {Name: "#secret"}, {Name: "#hidden"}, {Name: "#locked"}}
	l.start(t)
	needs := []domain.MoveNeed{}
	move := l.reaches(t, domain.MoveFailed)
	for _, room := range move.Channels {
		needs = append(needs, room.Needs)
	}
	if !slices.Equal(needs, []domain.MoveNeed{domain.NeedsInvite, domain.NeedsKey}) || l.soju.Paused("sim") || move.Paused {
		t.Fatalf("the move ended as %+v", move)
	}
	l.request.Channels[1].Without, l.request.Channels[2].Key = true, "wrong"
	l.start(t)
	move = l.reaches(t, domain.MoveMoved)
	left := map[string]domain.MoveNeed{}
	for _, room := range move.Channels {
		left[room.Name] = room.Needs
	}
	if len(left) != 2 || left["#secret"] != domain.NeedsInvite || left["#hidden"] != domain.NeedsKey {
		t.Errorf("left out are %+v", move.Channels)
	}
	if members := l.irc.Members("#locked"); !slices.Contains(members, "silt") {
		t.Errorf("the key that soju knows was not used: %v", members)
	}
	settings, err := l.bouncer.NetworkSettings(t.Context(), l.network)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := json.Marshal([]any{settings, move}); err != nil || strings.Contains(string(text), "sesame") {
		t.Errorf("an answer tells the key: %s, %v", text, err)
	}
}

func TestTheLastFetchAddsOnlyWhatSojuNeverSent(t *testing.T) {
	now := time.Now()
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{
		"#lounge": {{At: now, Nick: "zeph", Text: "never sent", MsgID: "late-1"}},
		"oak":     {{At: now, Nick: "oak", Text: "silt: are you there?", MsgID: "late-2"}},
	}}
	l := startLeaving(t, simnet.Upstream{Archive: archive}, simnet.Options{}, quickMoves(waitLimit))
	l.start(t)
	l.waitFor(t, "the message that soju kept", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.MsgID == "late-1"
	})
	l.reaches(t, domain.MoveMoved)
	l.savedOnce(t, "never sent")
	oak := l.room(t, l.network, "oak")
	if said := textsOf(wholeRoom(t, l.bouncer, oak.ID)); oak.Closed || oak.Unread != 1 || oak.Mentions != 1 || !slices.Equal(said, []string{"silt: are you there?"}) {
		t.Errorf("the private chat is %+v with %q", oak, said)
	}
}

func TestAnEchoThatComesLateConfirmsTheSavedMessage(t *testing.T) {
	started := startChatWith(t, simnet.Options{}, Options{Timing: ircconn.Timing{EchoWait: 30 * time.Millisecond}})
	started.server.HoldAnswers()
	sent, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "slow", ClientTag: "one"})
	if err != nil || sent.Messages[0].MsgID != "" {
		t.Fatalf("the send answered %+v: %v", sent, err)
	}
	waiting := history.Draft{Buffer: started.lounge, Kind: domain.KindMessage, Text: "slow", Time: sent.Messages[0].Time}
	if id, err := started.reader.Unconfirmed(t.Context(), waiting); err != nil || id != sent.Messages[0].ID {
		t.Fatalf("the message that waits for its answer is %d: %v", id, err)
	}
	started.server.ReleaseAnswers()
	revised := started.waitFor(t, "the late answer", func(event domain.Event) bool {
		revised, ok := event.(domain.MessagesRevised)
		return ok && revised.Messages[0].ID == sent.Messages[0].ID
	}).(domain.MessagesRevised).Messages[0]
	if revised.Unconfirmed || revised.MsgID == "" {
		t.Errorf("the message is %+v", revised)
	}
	if _, err := started.reader.Unconfirmed(t.Context(), waiting); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("the message still waits for its answer: %v", err)
	}
	// A bouncer repeats the message on the next connection.
	echo := ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "reader", Text: "slow", Self: true, Echoed: true, Time: time.UnixMilli(int64(revised.Time))}
	second, err := perform(t.Context(), started.bouncer, func(ctx context.Context) (domain.Message, error) {
		return started.bouncer.ingest(ctx, 1, ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "reader", Text: "slow", Self: true, Unconfirmed: true, Time: echo.Time}, "two", 0)
	})
	if err != nil {
		t.Fatal(err)
	}
	echo.MsgID = "repeated"
	if _, err := perform(t.Context(), started.bouncer, func(ctx context.Context) (struct{}, error) {
		networkSink{bouncer: started.bouncer, ctx: ctx, id: 1, generation: started.bouncer.networks[1].generation}.Line(echo)
		return struct{}{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the repeated message", func(event domain.Event) bool {
		revised, ok := event.(domain.MessagesRevised)
		return ok && revised.Messages[0].ID == second.ID && revised.Messages[0].MsgID == "repeated"
	})
	if said := textsOf(wholeRoom(t, started.bouncer, started.lounge)); len(said)-len(slices.DeleteFunc(said, func(text string) bool { return text == "slow" })) != 2 {
		t.Errorf("the room has %q", said)
	}
}
