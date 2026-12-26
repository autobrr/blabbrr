package bouncer

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (c chat) maintain(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := c.bouncer.Maintain(ctx); err != nil && ctx.Err() == nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-done })
}

func (c chat) deleting(t *testing.T) int {
	t.Helper()
	report, err := c.reader.Storage(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return report.Deleting
}

func TestDeletingAnOpenChannelLeavesItAndRemovesItsHistory(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	const lines = 8000
	drafts := make([]history.Draft, lines)
	for i := range drafts {
		drafts[i] = history.Draft{Buffer: chat.lounge, Kind: domain.KindMessage, Nick: "zeph", Text: fmt.Sprintf("old line %d", i), Time: domain.UnixMilli(i + 1)}
	}
	if _, err := chat.bouncer.store.Append(ctx, drafts...); err != nil {
		t.Fatal(err)
	}
	if n, err := chat.bouncer.DeletionSize(ctx, chat.lounge); err != nil || n < lines {
		t.Fatal(n, err)
	}
	if err := chat.bouncer.DeleteConversation(ctx, chat.status); !errors.Is(err, ErrInvalid) {
		t.Fatal("deleted the server conversation:", err)
	}
	chat.maintain(t)
	if err := chat.bouncer.DeleteConversation(ctx, chat.lounge); err != nil {
		t.Fatal(err)
	}
	chat.waitFor(t, "every device to drop the channel", func(event domain.Event) bool {
		removed, ok := event.(domain.BufferRemoved)
		return ok && removed.ID == chat.lounge
	})
	waitForMemberToLeave(t, chat.server, "#lounge", "reader")
	if saved := chat.savedChannels(t); slices.Contains(saved, "#lounge") {
		t.Fatal("kept the channel saved:", saved)
	}
	// A private message arrives and is stored while the history is still being removed.
	chat.server.Say("Zeph", "reader", "still chatting")
	sent := time.Now()
	chat.waitFor(t, "a message during the delete", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Text == "still chatting"
	})
	if pending := chat.deleting(t); pending != 1 {
		t.Fatal("the delete finished before the message arrived, so the test proves nothing:", pending)
	}
	if took := time.Since(sent); took > time.Second {
		t.Fatal("the message waited", took)
	}
	// While its lines are still on disk, no read by name or id reaches the conversation.
	room, err := chat.reader.Buffer(ctx, chat.status)
	if err != nil {
		t.Fatal(err)
	}
	irc, err := chat.bouncer.History(ctx, room.Network, HistoryQuery{Kind: HistoryLatest, Target: "#lounge", Limit: 50, Everything: true})
	if err != nil || len(irc.Messages) != 0 || irc.Buffer.ID != 0 {
		t.Fatal("IRC history read the deleted channel:", len(irc.Messages), irc.Buffer.ID, err)
	}
	if _, err := chat.bouncer.Members(ctx, chat.lounge); !errors.Is(err, history.ErrNotFound) {
		t.Fatal("listed the members of the deleted channel:", err)
	}
	if _, err := chat.bouncer.ChannelSettings(ctx, chat.lounge); !errors.Is(err, history.ErrNotFound) {
		t.Fatal("read the settings of the deleted channel:", err)
	}
	// Removal yields to chat and to checkpoints, so a busy machine can take a while.
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(time.Minute)
	defer deadline.Stop()
	for chat.deleting(t) != 0 {
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatal("timed out waiting for the history to be removed")
		}
	}
	if _, err := chat.bouncer.DeletionSize(ctx, chat.lounge); !errors.Is(err, history.ErrNotFound) {
		t.Fatal(err)
	}
	// The echo of our own PART arrived during the delete. It must not start a new conversation.
	buffers, err := chat.reader.Buffers(ctx)
	if err != nil || slices.ContainsFunc(buffers, func(b domain.Buffer) bool { return b.Name == "#lounge" }) {
		t.Fatal("the channel came back after its delete:", buffers, err)
	}

	// Joining again starts a new, empty conversation.
	if _, err := chat.bouncer.Send(ctx, SendRequest{Buffer: chat.status, Text: "/join #lounge", ClientTag: "rejoin"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the channel to come back", func() bool {
		buffers, err := chat.reader.Buffers(ctx)
		return err == nil && slices.ContainsFunc(buffers, func(b domain.Buffer) bool { return b.Name == "#lounge" && !b.Closed })
	})
	again := chat.bufferNamed(t, "#lounge")
	page, err := chat.reader.Page(ctx, again.ID, history.Latest(), 50)
	if err != nil || again.ID == chat.lounge || slices.ContainsFunc(page.Messages, func(m domain.Message) bool { return m.Nick == "zeph" }) {
		t.Fatal(again.ID, page.Messages, err)
	}
}

func TestChatGoesOnWhileTheHistoryOfARemovedNetworkGoes(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	old, err := chat.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "leaving", Address: "127.0.0.1:1", Nick: "reader", Disabled: true, Channels: []domain.ChannelConfig{{Name: "#news"}}})
	if err != nil {
		t.Fatal(err)
	}
	news := chat.bufferNamed(t, "#news")
	const lines = 8000
	drafts := make([]history.Draft, lines)
	for i := range drafts {
		drafts[i] = history.Draft{Buffer: news.ID, Kind: domain.KindMessage, Nick: "zeph", Text: fmt.Sprintf("old line %d", i), Time: domain.UnixMilli(i + 1)}
	}
	if _, err := chat.bouncer.store.Append(ctx, drafts...); err != nil {
		t.Fatal(err)
	}
	if err := chat.bouncer.RemoveNetwork(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-chat.bouncer.maintenanceWake:
	default:
		t.Fatal("the history waits for the next round of maintenance")
	}
	chat.maintain(t)
	again, err := chat.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "leaving", Address: "127.0.0.1:1", Nick: "reader", Disabled: true, Channels: []domain.ChannelConfig{{Name: "#news"}}})
	if err != nil || again.ID == old.ID {
		t.Fatal("could not add the network again:", again.ID, err)
	}
	fresh := chat.bufferNamed(t, "#news")
	if fresh.ID == news.ID || fresh.Newest != 0 {
		t.Fatal("the network came back with its old conversation:", fresh)
	}
	if _, err := chat.bouncer.store.Append(ctx, history.Draft{Buffer: fresh.ID, Kind: domain.KindMessage, Nick: "zeph", Text: "new line", Time: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.bouncer.Send(ctx, SendRequest{Buffer: chat.lounge, Text: "still chatting", ClientTag: "during"}); err != nil {
		t.Fatal(err)
	}
	chat.waitForOwnLine(t, "during", nil)
	if chat.deleting(t) == 0 {
		t.Fatal("the removal finished before the message was stored, so the test proves nothing")
	}
	snapshot, err := chat.bouncer.Snapshot(ctx)
	if err != nil || len(snapshot.Networks) != 2 || slices.ContainsFunc(snapshot.Buffers, func(b domain.Buffer) bool { return b.ID == news.ID }) {
		t.Fatal("still shows the removed network:", snapshot.Networks, err)
	}
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(time.Minute)
	defer deadline.Stop()
	for chat.deleting(t) != 0 {
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatal("timed out waiting for the history to be removed")
		}
	}
	page, err := chat.reader.Page(ctx, fresh.ID, history.Latest(), 50)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "new line" {
		t.Fatal("the network that was added again shows", page.Messages, err)
	}
}

func TestDeletingAPrivateChatClosesItFirst(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	chat.server.Say("Zeph", "reader", "first line")
	chat.waitFor(t, "a private message", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Text == "first line"
	})
	room := chat.bufferNamed(t, "Zeph")
	if err := chat.bouncer.DeleteConversation(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	chat.waitFor(t, "the chat to close", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == room.ID && changed.Buffer.Closed
	})
	chat.waitFor(t, "every device to drop the chat", func(event domain.Event) bool {
		removed, ok := event.(domain.BufferRemoved)
		return ok && removed.ID == room.ID && removed.Network == room.Network
	})
	chat.server.Say("zeph", "reader", "second line")
	chat.waitFor(t, "a new chat", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Text == "second line" && line.Message.Buffer != room.ID
	})
	again := chat.bufferNamed(t, "zeph")
	page, err := chat.reader.Page(ctx, again.ID, history.Latest(), 50)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "second line" {
		t.Fatal(page.Messages, err)
	}
}

func TestDeletingAChannelThatAutobrrReadsIsRefused(t *testing.T) {
	b, sink, _ := feedFixture(t)
	ctx := t.Context()
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindMessage, Nick: "bot", Text: "announce", Time: time.Now()})
	var lounge domain.BufferID
	eventually(t, "the channel", func() bool {
		buffers, err := b.reader.Buffers(ctx)
		for _, room := range buffers {
			if room.Name == "#lounge" {
				lounge = room.ID
			}
		}
		return err == nil && lounge != 0
	})
	err := b.DeleteConversation(ctx, lounge)
	if !errors.Is(err, ErrRefused) || err.Error() != "bouncer: the server refused the message: autobrr reads #lounge. Run blabbrr autobrr revoke first, or grant the network again without this channel" {
		t.Fatal(err)
	}
	networks, err := b.store.Networks(ctx)
	if err != nil || len(networks) != 1 || !slices.ContainsFunc(networks[0].Config.Channels, sameChannel("#lounge")) {
		t.Fatal("left a channel that autobrr reads", networks, err)
	}
	if granted, err := b.reader.AutobrrChannels(ctx, networks[0].ID); err != nil || !slices.Equal(granted, []string{"#lounge"}) {
		t.Fatal(granted, err)
	}
	if room, err := b.reader.BufferMeta(ctx, lounge); err != nil || room.Closed {
		t.Fatal(room, err)
	}
}

func TestMoveReviewLeavesOutHiddenLeftovers(t *testing.T) {
	discovered := &ircconn.BouncerChannels{Rooms: []ircconn.BouncerChannel{
		{Name: "#open", State: "joined"},
		{Name: "#hidden", State: "joined"},
	}}
	saved := []history.SavedChannel{
		{Name: "#OPEN"},
		{Name: "#Hidden", Closed: true},
		{Name: "#local"},
		{Name: "#leftover", Closed: true},
	}
	got := moveRooms(discovered, saved)
	want := []SojuRoom{
		{Name: "#open", State: "joined", Join: true},
		{Name: "#hidden", State: "joined", Hidden: true},
		{Name: "#local", State: "history"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLinesOfADeletedChannelStopAtTheNetworksAnswerToThePart(t *testing.T) {
	line := func(kind domain.MessageKind, self bool) *ircconn.Line {
		return &ircconn.Line{Target: "#Lounge", Kind: kind, Nick: "zeph", Self: self}
	}
	for _, answer := range []*ircconn.Line{line(domain.KindPart, true), line(domain.KindError, false)} {
		running := &network{leaving: map[string]departure{domain.Fold("#lounge"): {deleted: true}}}
		if !running.forgets(line(domain.KindMessage, false)) {
			t.Fatalf("a late message before the %s was kept", answer.Kind)
		}
		refused := line(domain.KindError, false)
		refused.JoinRefused = true
		if !running.forgets(refused) || !running.forgets(line(domain.KindJoin, true)) {
			t.Fatalf("the late answer to a JOIN before the %s was kept", answer.Kind)
		}
		if !running.forgets(answer) {
			t.Fatalf("the %s that answers the PART was kept", answer.Kind)
		}
		if running.forgets(line(domain.KindError, false)) {
			t.Fatalf("after the %s, the error of a later join was dropped", answer.Kind)
		}
	}
	twice := &network{leaving: map[string]departure{domain.Fold("#lounge"): {deleted: true, parts: 2}}}
	if !twice.forgets(line(domain.KindPart, true)) || !twice.forgets(line(domain.KindJoin, true)) || !twice.forgets(line(domain.KindPart, true)) {
		t.Fatal("the answer to the first of two PARTs ended the wait for the second")
	}
	if twice.forgets(line(domain.KindMessage, false)) {
		t.Fatal("the answer to the second PART did not end the wait")
	}
	running := &network{leaving: map[string]departure{domain.Fold("#lounge"): {deleted: true, rejoined: true}}}
	if running.forgets(line(domain.KindJoin, true)) || running.forgets(line(domain.KindMessage, false)) {
		t.Fatal("a rejoin before the PART echo did not start the channel again")
	}
}

// Leaving and then deleting before the network confirms the PART must not
// let the late PART bring the channel back.
func TestDeletingAChannelLeftAMomentAgoIgnoresTheLatePart(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	status, err := chat.reader.Buffer(ctx, chat.status)
	if err != nil {
		t.Fatal(err)
	}
	chat.server.HoldParts()
	if err := chat.bouncer.partChannels(ctx, status.Network, []string{"#lounge"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := chat.bouncer.DeleteConversation(ctx, chat.lounge); err != nil {
		t.Fatal(err)
	}
	chat.server.ReleaseParts()
	waitForMemberToLeave(t, chat.server, "#lounge", "reader")
	chat.server.Say("Zeph", "reader", "after the part")
	chat.waitFor(t, "a line after the PART", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Text == "after the part"
	})
	buffers, err := chat.reader.Buffers(ctx)
	if err != nil || slices.ContainsFunc(buffers, func(b domain.Buffer) bool { return b.Name == "#lounge" }) {
		t.Fatal("the late PART brought the deleted channel back:", err)
	}
}

func TestJoiningADeletedChannelAgainShowsWhyItIsRefused(t *testing.T) {
	chat := startChatOn(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#vip", InviteOnly: true}}})
	ctx := t.Context()
	network := chat.network(t)
	refused := func() domain.BufferID {
		t.Helper()
		room, err := chat.bouncer.joinChannel(ctx, network, "#vip", "", false)
		if err != nil {
			t.Fatal(err)
		}
		chat.waitFor(t, "the refusal", func(event domain.Event) bool {
			line, ok := event.(domain.MessageAppended)
			return ok && line.Message.Buffer == room && line.Message.Kind == domain.KindError
		})
		return room
	}
	if err := chat.bouncer.DeleteConversation(ctx, refused()); err != nil {
		t.Fatal(err)
	}
	refused()
}

func TestDeletingAChannelBeforeTheJoinIsAnsweredKeepsItGone(t *testing.T) {
	for name, leaveFirst := range map[string]bool{"deleted": false, "left, then deleted": true} {
		t.Run(name, func(t *testing.T) {
			chat := startChat(t)
			ctx := t.Context()
			network := chat.network(t)
			chat.server.HoldJoins()
			chat.server.HoldParts()
			room, err := chat.bouncer.joinChannel(ctx, network, "#typo", "", false)
			if err != nil {
				t.Fatal(err)
			}
			if leaveFirst {
				if err := chat.bouncer.partChannels(ctx, network, []string{"#typo"}, "", ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := chat.bouncer.DeleteConversation(ctx, room); err != nil {
				t.Fatal(err)
			}
			chat.server.ReleaseJoins()
			eventually(t, "the late join", func() bool { return slices.Contains(chat.server.Members("#typo"), "reader") })
			chat.server.ReleaseParts()
			waitForMemberToLeave(t, chat.server, "#typo", "reader")
			chat.server.Say("Zeph", "reader", "after the part")
			chat.waitFor(t, "a line after the PART", func(event domain.Event) bool {
				line, ok := event.(domain.MessageAppended)
				return ok && line.Message.Text == "after the part"
			})
			buffers, err := chat.reader.Buffers(ctx)
			if err != nil || slices.ContainsFunc(buffers, func(b domain.Buffer) bool { return b.Name == "#typo" }) {
				t.Fatal("the late JOIN brought the deleted channel back:", err)
			}

			if room, err = chat.bouncer.joinChannel(ctx, network, "#typo", "", false); err != nil {
				t.Fatal(err)
			}
			eventually(t, "joining again", func() bool { return slices.Contains(chat.server.Members("#typo"), "reader") })
			chat.server.Say("Zeph", "#typo", "welcome back")
			chat.waitFor(t, "a line in the channel you joined again", func(event domain.Event) bool {
				line, ok := event.(domain.MessageAppended)
				return ok && line.Message.Buffer == room && line.Message.Text == "welcome back"
			})
		})
	}
}

func TestDeletingChannelsLeftTogetherBeforeTheirJoinsAreAnsweredKeepsThemGone(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	names := []string{"#ops", "#help"}
	chat.server.HoldJoins()
	chat.server.HoldParts()
	chat.command(t, chat.status, "/join #ops, #help")
	rooms := []domain.Buffer{chat.bufferNamed(t, "#ops"), chat.bufferNamed(t, "#help")}
	chat.command(t, chat.status, "/part #ops, #help bye")
	for _, room := range rooms {
		if err := chat.bouncer.DeleteConversation(ctx, room.ID); err != nil {
			t.Fatal(err)
		}
	}
	chat.server.ReleaseJoins()
	for _, name := range names {
		eventually(t, "the late join of "+name, func() bool { return slices.Contains(chat.server.Members(name), "reader") })
	}
	chat.server.ReleaseParts()
	for _, name := range names {
		waitForMemberToLeave(t, chat.server, name, "reader")
	}
	chat.server.Say("Zeph", "reader", "after the parts")
	chat.waitFor(t, "a line after the PARTs", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Text == "after the parts"
	})
	buffers, err := chat.reader.Buffers(ctx)
	if err != nil || slices.ContainsFunc(buffers, func(b domain.Buffer) bool { return slices.Contains(names, b.Name) }) {
		t.Fatal("a late JOIN brought a deleted channel back:", err)
	}

	chat.command(t, chat.status, "/join #ops, #help")
	for _, name := range names {
		room := chat.bufferNamed(t, name).ID
		eventually(t, "joining "+name+" again", func() bool { return slices.Contains(chat.server.Members(name), "reader") })
		chat.server.Say("Zeph", name, "welcome back")
		chat.waitFor(t, "a line in "+name, func(event domain.Event) bool {
			line, ok := event.(domain.MessageAppended)
			return ok && line.Message.Buffer == room && line.Message.Text == "welcome back"
		})
	}
}
