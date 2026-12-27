package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func place(room domain.BufferID) string {
	return "buffers/" + strconv.FormatInt(int64(room), 10) + "/place"
}

func (s stream) heard(t *testing.T, want domain.ConversationsOrdered, groups ...domain.BuffersOrdered) {
	t.Helper()
	var order domain.ConversationsOrdered
	if err := json.Unmarshal([]byte(s.next(t, "conversations-ordered").data), &order); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order.Pinned, want.Pinned) || !slices.Equal(order.Channels, want.Channels) || !slices.Equal(order.Direct, want.Direct) {
		t.Fatalf("the other device heard %+v, want %+v", order, want)
	}
	for _, group := range groups {
		var legacy domain.BuffersOrdered
		if err := json.Unmarshal([]byte(s.next(t, "buffers-ordered").data), &legacy); err != nil {
			t.Fatal(err)
		}
		if legacy.Pinned != group.Pinned || !slices.Equal(legacy.Buffers, group.Buffers) {
			t.Fatalf("an older client heard %+v, want %+v", legacy, group)
		}
	}
}

func roomsOf(t *testing.T, started rig) map[string]domain.BufferID {
	t.Helper()
	snapshot, err := started.chat.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rooms := map[string]domain.BufferID{}
	for _, room := range snapshot.Buffers {
		rooms[room.Name] = room.ID
	}
	return rooms
}

func chattingRig(t *testing.T) (rig, *httptest.Server, map[string]domain.BufferID) {
	t.Helper()
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	watching := openStream(t, server, "")
	watching.next(t, "snapshot")
	for _, nick := range []string{"wren", "zeph"} {
		started.irc.Say(nick, "reader", "hello from "+nick)
		watching.lineIDs(t, "hello from "+nick)
	}
	return started, server, roomsOf(t, started)
}

func TestAMovedConversationReachesNewAndOlderClients(t *testing.T) {
	started, server, rooms := chattingRig(t)
	lounge, wren, zeph := rooms["#lounge"], rooms["wren"], rooms["zeph"]
	phone := newBrowser(t, server, "/api/")
	laptop := openStream(t, server, "")
	laptop.next(t, "snapshot")

	pin := func(room domain.BufferID, order ...domain.BufferID) {
		t.Helper()
		body, err := json.Marshal(domain.BuffersOrdered{Buffers: order, Pinned: true})
		if err != nil {
			t.Fatal(err)
		}
		phone.expect("an older client pins", http.MethodPut, "buffers/"+strconv.FormatInt(int64(room), 10)+"/order", string(body), http.StatusNoContent)
	}
	pin(lounge, lounge)
	laptop.heard(t, domain.ConversationsOrdered{Pinned: []domain.BufferID{lounge}, Direct: []domain.BufferID{wren, zeph}},
		domain.BuffersOrdered{Buffers: []domain.BufferID{lounge}, Pinned: true})
	pin(wren, wren)
	laptop.heard(t, domain.ConversationsOrdered{Pinned: []domain.BufferID{wren, lounge}, Direct: []domain.BufferID{zeph}},
		domain.BuffersOrdered{Buffers: []domain.BufferID{wren}, Pinned: true})

	phone.expect("moving a private chat below a channel", http.MethodPut, place(wren),
		fmt.Sprintf(`{"from":"pinned","to":"pinned","view":"mixed","after":%d}`, lounge), http.StatusNoContent)
	want := domain.ConversationsOrdered{Pinned: []domain.BufferID{lounge, wren}, Direct: []domain.BufferID{zeph}}
	laptop.heard(t, want, domain.BuffersOrdered{Buffers: []domain.BufferID{wren}, Pinned: true})

	var snapshot struct {
		Order domain.ConversationsOrdered `json:"order"`
	}
	if err := json.Unmarshal([]byte(openStream(t, server, "").next(t, "snapshot").data), &snapshot); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(snapshot.Order.Pinned, want.Pinned) || !slices.Equal(snapshot.Order.Direct, want.Direct) {
		t.Fatalf("a reconnect shows %+v, want %+v", snapshot.Order, want)
	}

	started.irc.Say("abby", "reader", "a new face")
	abby := domain.Buffer{}
	order := laptop.next(t, "conversations-ordered")
	if err := json.Unmarshal([]byte(laptop.next(t, "buffer").data), &abby); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(order.data, fmt.Sprintf(`"direct":[%d,%d]`, abby.ID, zeph)) {
		t.Fatalf("a new private chat %d came with the order %s, want it ahead of zeph %d", abby.ID, order.data, zeph)
	}
}

func TestAMoveThatNoLongerFitsIsRefusedWithoutChangingTheOrder(t *testing.T) {
	started, server, rooms := chattingRig(t)
	lounge, wren, zeph := rooms["#lounge"], rooms["wren"], rooms["zeph"]
	phone := newBrowser(t, server, "/api/")
	saved := func() domain.ConversationsOrdered {
		t.Helper()
		snapshot, err := started.chat.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return snapshot.Order
	}
	before := saved()
	for name, each := range map[string]struct {
		body string
		want int
	}{
		"a conversation that is not pinned":       {`{"from":"pinned","to":"pinned","view":"mixed","edge":"start"}`, http.StatusConflict},
		"a neighbor in another list":              {fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d}`, lounge), http.StatusConflict},
		"a neighbor that does not exist":          {`{"from":"direct","to":"direct","view":"direct","before":999}`, http.StatusConflict},
		"itself as the neighbor":                  {fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","after":%d}`, zeph), http.StatusConflict},
		"a filter that repeats a conversation":    {fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d,"visible":[%d,%d,%d]}`, wren, wren, wren, zeph), http.StatusConflict},
		"a filter that hides the neighbor":        {fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d,"visible":[%d]}`, wren, zeph), http.StatusConflict},
		"a filter with a row the view leaves out": {fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d,"visible":[%d,%d,%d]}`, wren, wren, zeph, lounge), http.StatusConflict},
		"no target":                        {`{"from":"direct","to":"direct","view":"direct"}`, http.StatusBadRequest},
		"two targets":                      {fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d,"edge":"end"}`, wren), http.StatusBadRequest},
		"an unknown view":                  {`{"from":"direct","to":"direct","view":"later","edge":"end"}`, http.StatusBadRequest},
		"a network view without a network": {`{"from":"direct","to":"direct","view":"network","edge":"end"}`, http.StatusBadRequest},
		"a different destination":          {`{"from":"direct","to":"channels","view":"mixed","edge":"end"}`, http.StatusBadRequest},
		"a pin without a place":            {`{"from":"direct","to":"pinned"}`, http.StatusBadRequest},
		"a remembered and a chosen place":  {`{"from":"direct","to":"pinned","view":"mixed","edge":"end","restore":true}`, http.StatusBadRequest},
		"a remembered place in one list":   {`{"from":"direct","to":"direct","restore":true}`, http.StatusBadRequest},
		"an unpin of an unpinned chat":     {`{"from":"pinned","to":"direct","restore":true}`, http.StatusConflict},
		"a pin from the wrong list":        {`{"from":"channels","to":"pinned","restore":true}`, http.StatusConflict},
		"a pin beside an unpinned channel": {fmt.Sprintf(`{"from":"direct","to":"pinned","view":"mixed","before":%d}`, lounge), http.StatusConflict},
	} {
		phone.expect(name, http.MethodPut, place(zeph), each.body, each.want)
	}
	phone.expect("a conversation that does not exist", http.MethodPut, "buffers/999/place", `{"from":"direct","to":"direct","view":"direct","edge":"end"}`, http.StatusConflict)
	if after := saved(); !slices.Equal(after.Direct, before.Direct) || !slices.Equal(after.Pinned, before.Pinned) || !slices.Equal(after.Channels, before.Channels) {
		t.Fatalf("refused moves changed the order from %+v to %+v", before, after)
	}
}

func TestAChannelMovedOnBothClientsAndResetReachesEveryDevice(t *testing.T) {
	started, server, _ := chattingRig(t)
	snapshot, err := started.chat.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	network := snapshot.Networks[0].ID
	for _, name := range []string{"#annex", "#garden"} {
		if err := started.chat.Join(t.Context(), network, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	rooms := roomsOf(t, started)
	annex, garden, lounge, wren, zeph := rooms["#annex"], rooms["#garden"], rooms["#lounge"], rooms["wren"], rooms["zeph"]
	direct := []domain.BufferID{wren, zeph}
	phone := newBrowser(t, server, "/api/")
	laptop := openStream(t, server, "")
	var initial struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal([]byte(laptop.next(t, "snapshot").data), &initial); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(initial.Features, "conversation-reset") {
		t.Fatalf("web client cannot offer Sort with features %v", initial.Features)
	}

	phone.expect("a newer client moves a channel", http.MethodPut, place(lounge),
		fmt.Sprintf(`{"from":"channels","to":"channels","view":"network","network":%d,"before":%d}`, network, annex), http.StatusNoContent)
	moved := []domain.BufferID{lounge, annex, garden}
	laptop.heard(t, domain.ConversationsOrdered{Channels: moved, Direct: direct}, domain.BuffersOrdered{Buffers: moved})
	phone.expect("an older client moves another channel", http.MethodPut, "buffers/"+strconv.FormatInt(int64(garden), 10)+"/order",
		fmt.Sprintf(`{"pinned":false,"buffers":[%d,%d,%d]}`, lounge, garden, annex), http.StatusNoContent)
	moved = []domain.BufferID{lounge, garden, annex}
	laptop.heard(t, domain.ConversationsOrdered{Channels: moved, Direct: direct}, domain.BuffersOrdered{Buffers: moved})

	for name, each := range map[string]struct {
		body string
		want int
	}{
		"pins":                       {`{"list":"pinned"}`, http.StatusBadRequest},
		"an unknown list":            {`{"list":"recent"}`, http.StatusBadRequest},
		"channels without a network": {`{"list":"channels"}`, http.StatusBadRequest},
		"a network that left":        {`{"list":"channels","network":999}`, http.StatusConflict},
	} {
		phone.expect("resetting "+name, http.MethodPost, "conversations/reset", each.body, each.want)
	}
	phone.expect("resetting the channels", http.MethodPost, "conversations/reset", fmt.Sprintf(`{"list":"channels","network":%d}`, network), http.StatusNoContent)
	sorted := []domain.BufferID{annex, garden, lounge}
	laptop.heard(t, domain.ConversationsOrdered{Channels: sorted, Direct: direct}, domain.BuffersOrdered{Buffers: sorted})
}

func TestTwoDevicesMoveWhileTheTargetLeaves(t *testing.T) {
	started, server, rooms := chattingRig(t)
	wren, zeph := rooms["wren"], rooms["zeph"]
	started.irc.Say("abby", "reader", "me too")
	watching := openStream(t, server, "")
	watching.next(t, "snapshot")
	for roomsOf(t, started)["abby"] == 0 {
		watching.next(t, "buffer")
	}
	abby := roomsOf(t, started)["abby"]

	phone, laptop := newBrowser(t, server, "/api/"), newBrowser(t, server, "/api/")
	var racing errgroup.Group
	var moved, unrelated answer
	racing.Go(func() (err error) {
		moved, err = phone.send(http.MethodPut, place(zeph), fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d}`, abby))
		return err
	})
	racing.Go(func() error {
		pinned, err := laptop.send(http.MethodPut, "buffers/"+strconv.FormatInt(int64(abby), 10)+"/order", fmt.Sprintf(`{"pinned":true,"buffers":[%d]}`, abby))
		if err == nil && pinned.status != http.StatusNoContent {
			err = errors.New("pinning the target answered " + pinned.body)
		}
		return err
	})
	racing.Go(func() (err error) {
		unrelated, err = laptop.send(http.MethodPut, "buffers/"+strconv.FormatInt(int64(wren), 10)+"/muted", `{"muted":true}`)
		return err
	})
	if err := racing.Wait(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := started.chat.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.BufferID{wren, zeph}
	if moved.status == http.StatusNoContent {
		want = []domain.BufferID{zeph, wren}
	} else if moved.status != http.StatusConflict || !strings.Contains(moved.body, "changed") {
		t.Errorf("the move past a leaving chat answered %d %s, want 204 or an explained 409", moved.status, moved.body)
	}
	if unrelated.status != http.StatusOK {
		t.Errorf("an unrelated mute answered %d %s", unrelated.status, unrelated.body)
	}
	if !slices.Equal(snapshot.Order.Pinned, []domain.BufferID{abby}) || !slices.Equal(snapshot.Order.Direct, want) {
		t.Errorf("after the race the order is %+v, want abby %d pinned and %v below", snapshot.Order, abby, want)
	}
	phone.expect("a move past the chat that left", http.MethodPut, place(zeph), fmt.Sprintf(`{"from":"direct","to":"direct","view":"direct","before":%d}`, abby), http.StatusConflict)
	phone.expect("a move after an unrelated change", http.MethodPut, place(wren), `{"from":"direct","to":"direct","view":"direct","edge":"start"}`, http.StatusNoContent)
}

func TestARememberedPinReachesNewAndOlderClientsAndSurvivesARejoin(t *testing.T) {
	started, server, rooms := chattingRig(t)
	lounge, wren, zeph := rooms["#lounge"], rooms["wren"], rooms["zeph"]
	phone, laptop := newBrowser(t, server, "/api/"), newBrowser(t, server, "/api/")
	watching := openStream(t, server, "")
	var initial struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal([]byte(watching.next(t, "snapshot").data), &initial); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(initial.Features, "conversation-pins") {
		t.Fatalf("the web client cannot restore pins with features %v", initial.Features)
	}
	ids := func(ids ...domain.BufferID) []domain.BufferID { return ids }
	restore := func(who browser, room domain.BufferID, from, to string, want int) {
		t.Helper()
		who.expect("moving from "+from+" to "+to, http.MethodPut, place(room), fmt.Sprintf(`{"from":%q,"to":%q,"restore":true}`, from, to), want)
	}
	restore(phone, wren, "direct", "pinned", http.StatusNoContent)
	watching.heard(t, domain.ConversationsOrdered{Pinned: ids(wren), Channels: ids(lounge), Direct: ids(zeph)}, domain.BuffersOrdered{Buffers: ids(wren), Pinned: true})
	restore(laptop, wren, "direct", "pinned", http.StatusConflict)
	phone.expect("pinning a channel below it", http.MethodPut, place(lounge), fmt.Sprintf(`{"from":"channels","to":"pinned","view":"mixed","after":%d}`, wren), http.StatusNoContent)
	both := domain.ConversationsOrdered{Pinned: ids(wren, lounge), Direct: ids(zeph)}
	watching.heard(t, both, domain.BuffersOrdered{Buffers: ids(lounge), Pinned: true})

	restore(laptop, wren, "pinned", "direct", http.StatusNoContent)
	watching.heard(t, domain.ConversationsOrdered{Pinned: ids(lounge), Direct: ids(wren, zeph)}, domain.BuffersOrdered{Buffers: ids(wren, zeph)})
	restore(phone, wren, "direct", "pinned", http.StatusNoContent)
	watching.heard(t, both, domain.BuffersOrdered{Buffers: ids(wren), Pinned: true})

	snapshot, err := started.chat.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	network := snapshot.Networks[0].ID
	if err := started.chat.Part(t.Context(), network, "#lounge", ""); err != nil {
		t.Fatal(err)
	}
	if err := started.chat.Join(t.Context(), network, "#lounge", ""); err != nil {
		t.Fatal(err)
	}
	var reconnected struct {
		Order   domain.ConversationsOrdered `json:"order"`
		Buffers []domain.Buffer             `json:"buffers"`
	}
	if err := json.Unmarshal([]byte(openStream(t, server, "").next(t, "snapshot").data), &reconnected); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reconnected.Order.Pinned, both.Pinned) {
		t.Errorf("after leaving and joining again the pins are %v, want %v", reconnected.Order.Pinned, both.Pinned)
	}
	for _, room := range reconnected.Buffers {
		if room.ID == lounge && (room.Closed || !room.Pinned || room.Position != 1) {
			t.Errorf("the channel came back as %+v", room)
		}
	}
}

func TestAMoveRacesAnUnpinOnAnotherDevice(t *testing.T) {
	started, server, rooms := chattingRig(t)
	lounge, wren, zeph := rooms["#lounge"], rooms["wren"], rooms["zeph"]
	phone, laptop := newBrowser(t, server, "/api/"), newBrowser(t, server, "/api/")
	restore := func(room domain.BufferID, from, to string) (answer, error) {
		return laptop.send(http.MethodPut, place(room), fmt.Sprintf(`{"from":%q,"to":%q,"restore":true}`, from, to))
	}
	for _, room := range []struct {
		id   domain.BufferID
		from string
	}{{zeph, "direct"}, {wren, "direct"}, {lounge, "channels"}} {
		if pinned, err := restore(room.id, room.from, "pinned"); err != nil || pinned.status != http.StatusNoContent {
			t.Fatalf("pinning %d answered %+v (%v)", room.id, pinned, err)
		}
	}
	for round := range 8 {
		var racing errgroup.Group
		start := make(chan struct{})
		var moved, unpinned answer
		racing.Go(func() (err error) {
			<-start
			moved, err = phone.send(http.MethodPut, place(zeph), fmt.Sprintf(`{"from":"pinned","to":"pinned","view":"mixed","before":%d}`, wren))
			return err
		})
		racing.Go(func() (err error) {
			<-start
			unpinned, err = restore(wren, "pinned", "direct")
			return err
		})
		close(start)
		if err := racing.Wait(); err != nil {
			t.Fatal(err)
		}
		if unpinned.status != http.StatusNoContent {
			t.Fatalf("round %d: the unpin answered %+v", round, unpinned)
		}
		if moved.status != http.StatusNoContent && (moved.status != http.StatusConflict || !strings.Contains(moved.body, "changed")) {
			t.Fatalf("round %d: the move answered %+v, want 204 or an explained 409", round, moved)
		}
		snapshot, err := started.chat.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(snapshot.Order.Pinned, []domain.BufferID{lounge, zeph}) || !slices.Equal(snapshot.Order.Direct, []domain.BufferID{wren}) {
			t.Fatalf("round %d left %+v", round, snapshot.Order)
		}
		want := []domain.BufferID{lounge, wren, zeph}
		if moved.status == http.StatusNoContent {
			want = []domain.BufferID{lounge, zeph, wren}
		}
		if pinned, err := restore(wren, "direct", "pinned"); err != nil || pinned.status != http.StatusNoContent {
			t.Fatalf("round %d: pinning again answered %+v (%v)", round, pinned, err)
		}
		if snapshot, err = started.chat.Snapshot(t.Context()); err != nil || !slices.Equal(snapshot.Order.Pinned, want) {
			t.Fatalf("round %d pinned again as %v, want %v (%v)", round, snapshot.Order.Pinned, want, err)
		}
		phone.expect("putting the chats back", http.MethodPut, place(zeph), `{"from":"pinned","to":"pinned","view":"mixed","edge":"end"}`, http.StatusNoContent)
	}
}

func TestAMoveStaysWithItsUser(t *testing.T) {
	users := startTwoUsers(t)
	irc, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	order := map[string]domain.ConversationsOrdered{}
	read := func(id string) domain.ConversationsOrdered {
		t.Helper()
		snapshot, err := users.tenant(t, id).Chat.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return snapshot.Order
	}
	for id, account := range map[string]struct {
		nick    string
		browser browser
	}{users.adaID: {"ada", users.ada}, users.brynID: {"bryn", users.bryn}} {
		joinNetwork(t, users.tenant(t, id).Chat, irc, account.nick)
		events := streamWith(t, &http.Client{Jar: account.browser.client.Jar}, users.server.URL+"/api/events")
		events.next(t, "snapshot")
		for _, nick := range []string{"wren", "zeph"} {
			irc.Say(nick, account.nick, "hello from "+nick)
			events.lineIDs(t, "hello from "+nick)
		}
		order[id] = read(id)
	}
	ada, bryn := order[users.adaID], order[users.brynID]
	if !slices.Equal(ada.Direct, bryn.Direct) {
		t.Fatalf("the two users hold %v and %v, want the same numbers so a leak would show", ada.Direct, bryn.Direct)
	}
	users.ada.expect("ada moves a chat", http.MethodPut, "api/"+place(ada.Direct[1]), `{"from":"direct","to":"direct","view":"direct","edge":"start"}`, http.StatusNoContent)
	if got := read(users.adaID).Direct; !slices.Equal(got, []domain.BufferID{ada.Direct[1], ada.Direct[0]}) {
		t.Errorf("ada's private chats are %v after the move", got)
	}
	if got := read(users.brynID).Direct; !slices.Equal(got, bryn.Direct) {
		t.Errorf("ada's move changed bryn's private chats to %v", got)
	}
	users.bryn.expect("bryn moves a chat", http.MethodPut, "api/"+place(bryn.Direct[1]), `{"from":"direct","to":"direct","view":"direct","edge":"start"}`, http.StatusNoContent)
	users.ada.expect("ada resets the chats", http.MethodPost, "api/conversations/reset", `{"list":"direct"}`, http.StatusNoContent)
	if got := read(users.adaID).Direct; !slices.Equal(got, ada.Direct) {
		t.Errorf("ada's private chats are %v after the reset", got)
	}
	if got := read(users.brynID).Direct; !slices.Equal(got, []domain.BufferID{bryn.Direct[1], bryn.Direct[0]}) {
		t.Errorf("ada's reset changed bryn's private chats to %v", got)
	}
}

type olderApp map[domain.BufferID]domain.Buffer

func (o olderApp) hear(t *testing.T, events stream, until string) {
	t.Helper()
	for {
		var event streamEvent
		select {
		case event = <-events.events:
		case <-time.After(waitLimit):
			t.Fatalf("timed out before %q", until)
		}
		var into any
		var room domain.Buffer
		var gone struct {
			ID domain.BufferID `json:"id"`
		}
		var group domain.BuffersOrdered
		var line domain.Message
		switch event.kind {
		case "":
			t.Fatalf("the stream ended before %q", until)
		case "buffer":
			into = &room
		case "buffer-removed":
			into = &gone
		case "buffers-ordered":
			into = &group
		case "message":
			into = &line
		default:
			continue
		}
		if err := json.Unmarshal([]byte(event.data), into); err != nil {
			t.Fatal(err)
		}
		if room.ID != 0 {
			o[room.ID] = room
		}
		delete(o, gone.ID)
		for index, id := range group.Buffers {
			if room, known := o[id]; known {
				room.Pinned, room.Position = group.Pinned, index+1
				o[id] = room
			}
		}
		if line.Text == until {
			return
		}
	}
}

func (o olderApp) shows(pinned bool) string {
	rooms := slices.DeleteFunc(slices.Collect(maps.Values(o)), func(room domain.Buffer) bool {
		return room.Kind != domain.BufferQuery || room.Closed || room.Pinned != pinned
	})
	last := func(room domain.Buffer) int { return cmp.Or(room.Position, math.MaxInt) }
	slices.SortFunc(rooms, func(left, right domain.Buffer) int {
		return cmp.Or(cmp.Compare(last(left), last(right)), cmp.Compare(strings.ToLower(left.Name), strings.ToLower(right.Name)))
	})
	names := make([]string, len(rooms))
	for index, room := range rooms {
		names[index] = room.Name
	}
	return strings.Join(names, " ")
}

func TestAnOlderClientKeepsAnAutomaticListInOrder(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	phone := newBrowser(t, server, "/api/")
	open := func() (olderApp, stream) {
		t.Helper()
		events := openStream(t, server, "")
		var snapshot struct {
			Buffers []domain.Buffer `json:"buffers"`
		}
		if err := json.Unmarshal([]byte(events.next(t, "snapshot").data), &snapshot); err != nil {
			t.Fatal(err)
		}
		app := olderApp{}
		for _, room := range snapshot.Buffers {
			app[room.ID] = room
		}
		return app, events
	}
	first, watching := open()
	apps, streams := []olderApp{first}, []stream{watching}
	steps := 0
	expect := func(step, pinned, direct string) {
		t.Helper()
		steps++
		marker := fmt.Sprintf("after step %d", steps)
		started.irc.Say("sky", "#lounge", marker)
		for index := range apps {
			apps[index].hear(t, streams[index], marker)
		}
		fresh, events := open()
		apps, streams = append(apps, fresh), append(streams, events)
		for index, app := range apps {
			if got := [2]string{app.shows(true), app.shows(false)}; got != [2]string{pinned, direct} {
				t.Errorf("after %s, the older app opened before step %d shows %q, want %q", step, index, got, [2]string{pinned, direct})
			}
		}
	}
	say := func(nick string) {
		t.Helper()
		started.irc.Say(nick, "reader", "hello from "+nick)
		for index := range apps {
			apps[index].hear(t, streams[index], "hello from "+nick)
		}
	}
	room := func(name, action string) string {
		return fmt.Sprintf("buffers/%d%s", roomsOf(t, started)[name], action)
	}
	for _, nick := range []string{"amy", "sky", "lin"} {
		say(nick)
	}
	expect("the first chats", "", "amy lin sky")
	pin := func(name string, pinned bool, peers ...string) {
		t.Helper()
		ids := []domain.BufferID{}
		for _, peer := range peers {
			ids = append(ids, roomsOf(t, started)[peer])
		}
		phone.expect("an older pin change", http.MethodPut, room(name, "/order"), fmt.Sprintf(`{"pinned":%t,"buffers":%s}`, pinned, strings.ReplaceAll(fmt.Sprint(ids), " ", ",")), http.StatusNoContent)
	}
	restore := func(name, from, to string) {
		t.Helper()
		phone.expect("a pin change", http.MethodPut, room(name, "/place"), fmt.Sprintf(`{"from":%q,"to":%q,"restore":true}`, from, to), http.StatusNoContent)
	}
	pin("lin", true, "lin")
	pin("amy", true, "amy", "lin")
	expect("an older pin", "amy lin", "sky")
	say("ari")
	expect("a first message", "amy lin", "ari sky")
	muted := phone.expect("muting", http.MethodPut, room("ari", "/muted"), `{"muted":true}`, http.StatusOK)
	if !strings.Contains(muted, `"position":1`) {
		t.Errorf("the mute answered %s, want the place of the chat", muted)
	}
	expect("a mute", "amy lin", "ari sky")
	restore("amy", "pinned", "direct")
	expect("an unpin", "lin", "amy ari sky")
	say("bea")
	expect("a first message after the unpin", "lin", "amy ari bea sky")
	phone.expect("previews", http.MethodPut, room("amy", "/previews"), `{"previews":"off"}`, http.StatusOK)
	phone.expect("mentions", http.MethodPut, room("bea", "/mentions"), `{"excluded":true}`, http.StatusOK)
	expect("two choices", "lin", "amy ari bea sky")
	phone.expect("deleting", http.MethodDelete, room("amy", ""), "", http.StatusNoContent)
	phone.expect("deleting", http.MethodDelete, room("ari", ""), "", http.StatusNoContent)
	say("zed")
	phone.expect("muting", http.MethodPut, room("zed", "/muted"), `{"muted":true}`, http.StatusOK)
	expect("two deletions and a mute", "lin", "bea sky zed")
	restore("sky", "direct", "pinned")
	restore("sky", "pinned", "direct")
	say("cat")
	expect("a temporary pin", "lin", "bea cat sky zed")
}
