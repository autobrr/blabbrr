package bouncer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	others    []domain.NetworkID
	request   MoveRequest
	heard     chan string
}

func quickMoves(patience time.Duration) Options {
	return Options{Move: MoveTiming{Retry: 20 * time.Millisecond, Patience: patience}, SojuPatience: patience}
}

func startLeaving(t *testing.T, upstream simnet.Upstream, irc simnet.Options, options Options, more ...string) leaving {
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
	upstreams, names := []simnet.Upstream{upstream}, append([]string{"sim"}, more...)
	for _, name := range more {
		upstream.Name = name
		upstreams = append(upstreams, upstream)
	}
	if l.soju, err = simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Upstreams: upstreams}); err != nil {
		t.Fatal(err)
	}
	l.chat = startChatWith(t, simnet.Options{}, options)
	imported, err := l.bouncer.ImportSoju(t.Context(), SojuLogin{Address: l.soju.Addr(), Username: "silt", Password: "hunter2"}, names, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, network := range imported {
		l.others = append(l.others, network.ID)
		waitForPhase(t, l.bouncer, network.ID, domain.PhaseReady)
	}
	l.network, l.others = l.others[0], l.others[1:]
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

func (l leaving) startOther(t *testing.T, network domain.NetworkID) {
	t.Helper()
	l.request.Network = network
	l.start(t)
}

func waitForPhase(t *testing.T, b *Bouncer, network domain.NetworkID, phase domain.NetworkPhase) {
	t.Helper()
	for expired, tick := time.After(waitLimit), time.Tick(5*time.Millisecond); ; {
		running, err := b.running(network)
		if err != nil {
			t.Fatal(err)
		}
		if b.statusOf(running).Phase == phase {
			return
		}
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("network %d is %+v", network, b.statusOf(running))
		}
	}
}

func (l leaving) reaches(t *testing.T, state domain.SojuMoveState) domain.SojuMove {
	t.Helper()
	return l.waitFor(t, "the move to be "+string(state), func(event domain.Event) bool {
		changed, ok := event.(domain.SojuMoveChanged)
		if ok = ok && changed.Move.Network == l.network; ok && !changed.Move.State.Active() && changed.Move.State != state {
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
		"a second move": func() error { _, err := l.bouncer.StartMove(ctx, l.request); return err },
		"old messages":  func() error { _, err := l.bouncer.BringOldMessages(ctx, l.network); return err },
	} {
		if err := change(); !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrMoving) {
			t.Errorf("%s went through: %v", name, err)
		}
	}
	sent, joined := make(chan error, 1), make(chan error, 1)
	sayBehind(t, l.bouncer, l.network, personalMessage{room: "#lounge", text: "waits", tag: "one"}, sent)
	go func() {
		err := l.bouncer.Join(ctx, l.network, "#other", "")
		if err == nil {
			_, err = l.bouncer.Rename(ctx, l.network, "silt2")
		}
		select {
		case joined <- err:
		case <-ctx.Done():
		}
	}()
	select {
	case err := <-joined:
		t.Fatalf("an IRC client's join did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	l.irc.Quit("silt", "Ping timeout")
	if move := l.reaches(t, domain.MoveMoved); !move.Paused || len(move.Channels) != 0 {
		t.Errorf("the move ended as %+v", move)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	waitForMembers(t, l.irc, "#other", "silt2")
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

func TestAMoveThatBeginsJustAfterTheWaitIsWaitedForToo(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{}, simnet.Options{}, Options{})
	running, err := l.bouncer.running(l.network)
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	_, err = afterMove(t.Context(), l.bouncer, l.network, waitLimit, func() (struct{}, error) {
		if attempts++; attempts == 1 {
			l.bouncer.holdSends(running)
			time.AfterFunc(50*time.Millisecond, func() { l.bouncer.releaseSends(running) })
		}
		_, done, err := l.bouncer.speaker(l.network)
		if err == nil {
			done()
		}
		return struct{}{}, err
	})
	if err != nil || attempts != 2 {
		t.Errorf("after %d attempts the request ended with %v", attempts, err)
	}
}

// cannotReturn starts a move that fails and cannot go back to soju, because soju has another password by then.
func cannotReturn(t *testing.T) leaving {
	t.Helper()
	l := startLeaving(t, simnet.Upstream{}, simnet.Options{}, quickMoves(200*time.Millisecond))
	l.irc.Hold("silt")
	l.start(t)
	l.reaches(t, domain.MoveConnecting)
	l.soju.SetPassword("silt", "changed")
	l.waitFor(t, "blabbrr to keep trying", func(event domain.Event) bool {
		changed, ok := event.(domain.SojuMoveChanged)
		return ok && changed.Move.State == domain.MoveReturning && strings.Contains(changed.Move.Reason, notBackYet)
	})
	return l
}

func TestOnTheWayBackToSojuOnlyItsLoginCanChange(t *testing.T) {
	l := cannotReturn(t)
	ctx := t.Context()
	saved, err := l.bouncer.NetworkSettings(ctx, l.network)
	if err != nil {
		t.Fatal(err)
	}
	edit := NetworkEdit{Address: saved.Address, Nick: saved.Nick, Account: saved.Account}
	cannotRead := func(fields ...domain.SecretField) {
		l.bouncer.mu.Lock()
		defer l.bouncer.mu.Unlock()
		l.bouncer.networks[l.network].config.Secrets.Unreadable = fields
	}
	cannotRead(domain.SecretServerPassword)
	cleared := edit
	cleared.ServerPassword = new("")
	if _, err := l.bouncer.EditNetwork(ctx, l.network, cleared); !errors.Is(err, ErrInvalid) {
		t.Errorf("the server password was cleared while soju has the network paused: %v", err)
	}
	cannotRead()
	direct := edit
	direct.Address, direct.Account = l.irc.Addr(), ""
	if _, err := l.bouncer.EditNetwork(ctx, l.network, direct); !errors.Is(err, ErrInvalid) {
		t.Errorf("the network left soju while soju has it paused: %v", err)
	}
	if _, err := l.bouncer.SetConnected(ctx, l.network, false); !errors.Is(err, ErrInvalid) {
		t.Errorf("the network was disconnected while soju has it paused: %v", err)
	}
	// By now the next attempt is seconds away.
	rest(ctx, 2*time.Second)
	edit.AccountPassword = new("changed")
	started := time.Now()
	if _, err := l.bouncer.EditNetwork(ctx, l.network, edit); err != nil {
		t.Fatal(err)
	}
	if move := l.reaches(t, domain.MoveFailed); move.Paused || l.soju.Paused("sim") {
		t.Errorf("the move ended as %+v, and soju has the network paused: %v", move, l.soju.Paused("sim"))
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("the network was back %s after the new password", took)
	}
}

func TestARestartOnTheWayBackKnowsThatSojuHasTheNetworkOn(t *testing.T) {
	var broken atomic.Bool
	l := startLeaving(t, simnet.Upstream{Archive: &simnet.Archive{Refuses: func([]string) string {
		if broken.Load() {
			return "database is locked"
		}
		return ""
	}}}, simnet.Options{}, quickMoves(200*time.Millisecond))
	l.irc.Hold("silt")
	l.start(t)
	l.reaches(t, domain.MoveConnecting)
	broken.Store(true)
	var saved history.MoveRecord
	holds(t, "soju to have the network on again", func() (on bool) {
		record, err := l.reader.SojuMove(t.Context(), l.network)
		if err != nil {
			t.Fatal(err)
		}
		saved = record
		return record.State == domain.MoveReturning && !record.Paused
	})
	l.soju.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	restarted := l.bouncer.newSojuMove(saved)
	restarted.comeBack(ctx)
	if strings.Contains(restarted.move.Reason, notBackYet) {
		t.Errorf("the reason is %q", restarted.move.Reason)
	}
}

func TestRemovingANetworkOnTheWayBackEndsItsWaitingMessages(t *testing.T) {
	l := cannotReturn(t)
	room := l.room(t, l.network, "#lounge").ID
	sent := make(chan error, 1)
	go func() {
		_, err := l.bouncer.Send(t.Context(), SendRequest{Buffer: room, Text: "waits", ClientTag: "one"})
		select {
		case sent <- err:
		case <-t.Context().Done():
		}
	}()
	rest(t.Context(), 50*time.Millisecond)
	if err := l.bouncer.RemoveNetwork(t.Context(), l.network); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-sent:
		if !errors.Is(err, ErrOffline) || errors.Is(err, ErrMoving) {
			t.Errorf("the waiting message ended with %v", err)
		}
	case <-time.After(time.Second):
		t.Error("the message still waits for the removed network")
	}
}

func TestASecondAttemptKnowsThatSojuHasTheNetworkOnAgain(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{RefusesResume: "maximum number of networks reached"}, simnet.Options{}, quickMoves(200*time.Millisecond))
	l.irc.Hold("silt")
	l.start(t)
	if move := l.reaches(t, domain.MoveFailed); !move.Paused {
		t.Fatalf("the move ended as %+v", move)
	}
	l.soju.Resume("sim")
	l.request.Account, l.request.AccountPassword = "silt", "wrong"
	l.start(t)
	if move := l.reaches(t, domain.MoveFailed); move.Paused {
		t.Errorf("the move ended as %+v, but soju has the network on", move)
	}
}

func TestANetworkThatFailsTwiceDoesNotWaitForTheOthersToComeBack(t *testing.T) {
	l := startLeaving(t, simnet.Upstream{}, simnet.Options{}, quickMoves(time.Second), "second", "third", "fourth")
	l.irc.Hold("silt")
	others := l.others
	l.start(t)
	for _, other := range others[:2] {
		l.startOther(t, other)
	}
	l.reaches(t, domain.MoveFailed)
	l.start(t)
	l.startOther(t, others[2])
	ended := l.waitFor(t, "the first network or the last to come back", func(event domain.Event) bool {
		changed, ok := event.(domain.SojuMoveChanged)
		return ok && changed.Move.State == domain.MoveFailed && (changed.Move.Network == l.network || changed.Move.Network == others[2])
	}).(domain.SojuMoveChanged).Move
	if ended.Network != l.network {
		t.Error("the first network stayed paused until the last one was done")
	}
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
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{}}
	archive.Asked = func([]string) {
		if now := time.Now(); len(archive.Chats) == 0 {
			archive.Chats["#lounge"] = []simnet.Archived{{At: now, Nick: "zeph", Text: "never sent", MsgID: "late-1"}}
			archive.Chats["oak"] = []simnet.Archived{{At: now, Nick: "oak", Text: "silt: are you there?", MsgID: "late-2"}}
		}
	}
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

func TestAMoveWithoutOldMessagesBringsNoneOfThem(t *testing.T) {
	now := time.Now()
	l := startLeaving(t, simnet.Upstream{Archive: &simnet.Archive{Chats: map[string][]simnet.Archived{
		"#lounge": {{At: now.AddDate(0, 0, -20), Nick: "zeph", Text: "weeks ago"}},
		"oak":     {{At: now.AddDate(0, 0, -20), Nick: "oak", Text: "silt: are you there?"}},
		"fern":    {{At: now.Add(-5 * time.Minute), Nick: "fern", Text: "just before you added this"}},
	}}}, simnet.Options{}, quickMoves(waitLimit))
	l.start(t)
	l.reaches(t, domain.MoveMoved)
	for _, name := range []string{"oak", "fern"} {
		if room, err := l.reader.BufferNamed(t.Context(), l.network, name); !errors.Is(err, history.ErrNotFound) {
			t.Errorf("the move opened %+v: %v", room, err)
		}
	}
	if said := textsOf(wholeRoom(t, l.bouncer, l.room(t, l.network, "#lounge").ID)); slices.Contains(said, "weeks ago") {
		t.Errorf("the channel has %q", said)
	}
}

func TestTheLastFetchReadsTextLogsWholeAndOnlyTheChatsThatChanged(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	archive := &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{}}
	for i := range 30 {
		archive.Chats["old"+strconv.Itoa(i)] = []simnet.Archived{{At: today.AddDate(0, 0, -400).Add(time.Hour), Nick: "old" + strconv.Itoa(i), Text: "long ago"}}
	}
	lists, reads := 0, 0
	archive.Asked = func(request []string) {
		if request[0] != "TARGETS" {
			reads++
			return
		}
		reads = 0
		if lists++; lists == 2 {
			archive.Chats["old7"] = append(archive.Chats["old7"], simnet.Archived{At: today, Nick: "old7", Text: "at midnight"})
		}
	}
	l := startLeaving(t, simnet.Upstream{Archive: archive}, simnet.Options{}, quickMoves(waitLimit))
	l.request.OldMessages = true
	l.start(t)
	l.reaches(t, domain.MoveMoved)
	if said := textsOf(wholeRoom(t, l.bouncer, l.room(t, l.network, "old7").ID)); !slices.Equal(said, []string{"long ago", "at midnight"}) {
		t.Errorf("the chat has %q", said)
	}
	if lists != 3 || reads > 8 {
		t.Errorf("soju was asked for messages %d times after its list number %d, while the network was paused", reads, lists)
	}
}

func TestTheLastFetchGoesOnPastALongSilenceInTextLogs(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	long := today.AddDate(0, 0, -400).Add(time.Hour)
	l := startLeaving(t, simnet.Upstream{Archive: &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{
		"oak": {{At: long, Nick: "oak", Text: "hello"}, {At: today, Nick: "oak", Text: "at midnight"}},
	}}}, simnet.Options{}, quickMoves(waitLimit))
	if _, err := perform(t.Context(), l.bouncer, func(ctx context.Context) (domain.Message, error) {
		hello := ircconn.Line{Target: "oak", Kind: domain.KindMessage, Nick: "oak", Text: "hello", Time: long}
		if _, err := l.bouncer.ingest(ctx, l.network, hello, "", 0); err != nil {
			return domain.Message{}, err
		}
		neverArrived := ircconn.Line{Target: "oak", Kind: domain.KindMessage, Nick: "silt", Text: "hi", Self: true, Unconfirmed: true, Time: long.Add(30*time.Minute + 123*time.Millisecond)}
		return l.bouncer.ingest(ctx, l.network, neverArrived, "one", 0)
	}); err != nil {
		t.Fatal(err)
	}
	l.start(t)
	l.reaches(t, domain.MoveMoved)
	if said := textsOf(wholeRoom(t, l.bouncer, l.room(t, l.network, "oak").ID)); !slices.Equal(said, []string{"hello", "hi", "at midnight"}) {
		t.Errorf("the chat has %q", said)
	}
}

func TestTheSameWordsFromAnotherClientShow(t *testing.T) {
	const soon = 30 * time.Millisecond
	const (
		echo    = "@label=%s;msgid=mine :reader!u@host PRIVMSG #lounge :ok"
		plain   = "@label=%s :reader!u@host PRIVMSG #lounge :ok"
		refusal = "@label=%s :irc.test 404 reader #lounge :Cannot send to channel"
	)
	for name, test := range map[string]struct {
		wait     time.Duration
		answer   string
		noIDs    bool
		answered bool
		saved    int
		unsure   int
	}{
		"answered late":              {wait: soon, answer: echo, saved: 2},
		"answered late, no IDs":      {wait: soon, answer: plain, noIDs: true, saved: 2},
		"refused late":               {wait: soon, answer: refusal, saved: 2},
		"dropped":                    {wait: soon, saved: 2, unsure: 1},
		"still waiting":              {wait: waitLimit, answer: echo, saved: 2},
		"still waiting, no IDs":      {wait: waitLimit, answer: plain, noIDs: true, saved: 2},
		"taken, with its echo later": {wait: soon, answer: "@label=%s ACK", answered: true, saved: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			labels := make(chan string, 1)
			options := simnet.Options{MessageReplies: func(target, label string) []string {
				if target == "#lounge" {
					select {
					case labels <- label:
					default:
					}
					return []string{}
				}
				lines := []string{":zeph!u@host PRIVMSG #lounge :answered"}
				if test.answer != "" {
					lines = append([]string{fmt.Sprintf(test.answer, <-labels)}, lines...)
				}
				return lines
			}}
			if test.noIDs {
				options.Lacks = []string{"message-tags"}
			}
			started := startChatWith(t, options, Options{Timing: ircconn.Timing{EchoWait: test.wait}})
			says := func(text string) error {
				_, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: text, ClientTag: text})
				return err
			}
			own := func() (own []domain.Message) {
				return slices.DeleteFunc(wholeRoom(t, started.bouncer, started.lounge), func(m domain.Message) bool { return !m.Self || m.Text != "ok" })
			}
			hears := func(nick, text string, times int) {
				started.server.Say(nick, "#lounge", text)
				holds(t, text, func() bool {
					said := textsOf(wholeRoom(t, started.bouncer, started.lounge))
					return len(said)-len(slices.DeleteFunc(said, func(each string) bool { return each == text })) >= times
				})
			}
			var sent sync.WaitGroup
			sent.Go(func() {
				if err := says("ok"); err != nil {
					t.Error(err)
				}
			})
			if test.wait == soon {
				sent.Wait()
			}
			holds(t, "the server to hear the message", func() bool { return len(labels) == 1 })
			if !test.answered {
				started.server.Say("reader", "#lounge", "ok")
				hears("zeph", "said", 1)
			}
			if err := says("/quote PRIVMSG cue :now"); err != nil {
				t.Fatal(err)
			}
			hears("zeph", "answered", 2)
			if test.answered {
				started.server.Say("reader", "#lounge", "ok")
				hears("zeph", "said", 1)
			}
			sent.Wait()
			saved, unsure, ids := own(), 0, make(map[string]bool)
			for _, message := range saved {
				ids[message.MsgID] = true
				if message.Unconfirmed {
					unsure++
				}
			}
			if len(saved) != test.saved || unsure != test.unsure || !test.noIDs && len(ids) != test.saved {
				t.Errorf("%d messages are saved and %d without an answer, want %d and %d: %+v", len(saved), unsure, test.saved, test.unsure, saved)
			}
		})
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
	echo := ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "reader", Text: "slow", Self: true, Repeated: true, Time: time.UnixMilli(int64(revised.Time))}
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
