package history

import (
	"errors"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestARecentPrivateChatOpensWithItsOldMessages(t *testing.T) {
	ctx := t.Context()
	b := backfilled{rooms: openRooms(t)}
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.QueueSojuJob(ctx, networks[0].ID); !errors.Is(err, ErrNothingReserved) {
		t.Fatalf("a network without room for old messages got a job: %v", err)
	}
	b.network = b.addNetwork(t, "soju")
	known := b.open(t, b.network, "elm")
	if _, err := b.store.SetBufferClosed(ctx, known, true); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.QueueSojuJob(ctx, b.network); err != nil {
		t.Fatal(err)
	}
	if err := b.store.ListSojuChats(ctx, b.network, []SojuChat{{Name: "oak", Latest: 9}, {Name: "ivy", Latest: 8}, {Name: "elm", Latest: 7}, {Name: "yew", Latest: 6}}, true); err != nil {
		t.Fatal(err)
	}
	rooms := make(map[string]domain.BufferID)
	for name, reveal := range map[string]bool{"oak": true, "ivy": false, "elm": true, "yew": true} {
		id, err := b.store.BindSojuChat(ctx, b.network, name, BufferDraft{Name: name, Kind: domain.BufferQuery}, reveal)
		if err != nil {
			t.Fatal(err)
		}
		rooms[name] = id
		b.stage(t, id, "", "end", line(id, 5, name, "old"))
	}
	if rooms["elm"] != known {
		t.Errorf("elm got the conversation %d, want the one that was there, %d", rooms["elm"], known)
	}
	chats, err := b.reader.SojuChats(ctx, b.network)
	if err != nil || !slices.Equal(chats, []SojuChat{{"oak", 9, rooms["oak"]}, {"ivy", 8, rooms["ivy"]}, {"elm", 7, known}, {"yew", 6, rooms["yew"]}}) {
		t.Fatalf("the chats left are %+v: %v", chats, err)
	}
	for _, chat := range chats {
		if err := b.store.FinishSojuChat(ctx, b.network, chat.Name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.store.SetBufferClosed(ctx, rooms["yew"], false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.CloseQuery(ctx, rooms["yew"]); err != nil {
		t.Fatal(err)
	}
	b.settle(t)
	b.place(t)
	job, err := b.store.SetSojuJob(ctx, b.network, domain.SojuDone, "")
	if err != nil || job.Chats != 4 || job.ChatsFetched != 4 || job.Added != 4 || !job.Partial {
		t.Fatalf("the job counted %+v: %v", job, err)
	}
	for name, closed := range map[string]bool{"oak": false, "ivy": true, "elm": true, "yew": true} {
		buffer, err := b.reader.Buffer(ctx, rooms[name])
		if err != nil || buffer.Closed != closed || buffer.HistoryAdded != 1 {
			t.Errorf("%s is %+v, want closed %v: %v", name, buffer, closed, err)
		}
	}
	if again, err := b.store.QueueSojuJob(ctx, b.network); err != nil || again.State != domain.SojuDone {
		t.Errorf("a finished job started again as %+v: %v", again, err)
	}
}

func TestAnotherSojuNetworkLeavesNoEmptyChats(t *testing.T) {
	ctx := t.Context()
	b := backfilled{rooms: openRooms(t)}
	b.network = b.addNetwork(t, "soju")
	if _, err := b.store.QueueSojuJob(ctx, b.network); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.FetchSojuFrom(ctx, b.network, "first"); err != nil {
		t.Fatal(err)
	}
	names := []string{"#plain", "#muted", "#kept", "zeph"}
	chats := make([]SojuChat, 0, len(names))
	for _, name := range names {
		chats = append(chats, SojuChat{Name: name})
	}
	if err := b.store.ListSojuChats(ctx, b.network, chats, false); err != nil {
		t.Fatal(err)
	}
	rooms := make(map[string]domain.BufferID)
	for _, name := range names {
		kind := domain.BufferChannel
		if name == "zeph" {
			kind = domain.BufferQuery
		}
		id, err := b.store.BindSojuChat(ctx, b.network, name, BufferDraft{Name: name, Kind: kind}, false)
		if err != nil {
			t.Fatal(err)
		}
		rooms[name] = id
		b.stage(t, id, "", "end", line(id, 5, "zeph", "old"))
	}
	if _, err := b.store.MuteBuffer(ctx, rooms["#muted"], true, 0); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SetChannelType(ctx, rooms["#kept"], "chat"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.store.ExcludeMentions(ctx, rooms["zeph"], true); err != nil {
		t.Fatal(err)
	}
	empty, err := b.store.FetchSojuFrom(ctx, b.network, "second")
	if err != nil || !slices.Equal(empty, []domain.BufferID{rooms["#plain"]}) {
		t.Errorf("removed %v of %v: %v", empty, rooms, err)
	}
}
