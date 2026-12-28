package api

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func chatsNamed(t *testing.T, server *httptest.Server, names ...string) []domain.Buffer {
	t.Helper()
	var snapshot struct {
		Buffers []domain.Buffer `json:"buffers"`
	}
	if err := json.Unmarshal([]byte(openStream(t, server, "").next(t, "snapshot").data), &snapshot); err != nil {
		t.Fatal(err)
	}
	rooms := make([]domain.Buffer, len(names))
	for index, name := range names {
		at := slices.IndexFunc(snapshot.Buffers, func(room domain.Buffer) bool { return room.Name == name })
		if at < 0 {
			t.Fatalf("no conversation %s", name)
		}
		rooms[index] = snapshot.Buffers[at]
	}
	return rooms
}

func closing(t *testing.T, rooms ...domain.Buffer) string {
	t.Helper()
	var body struct {
		Chats []domain.ChatState `json:"chats"`
	}
	for _, room := range rooms {
		body.Chats = append(body.Chats, room.ChatState())
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func outcomesIn(t *testing.T, body string) map[domain.BufferID]domain.CloseOutcome {
	t.Helper()
	var answer struct {
		Chats []domain.ChatClosed `json:"chats"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	outcomes := map[domain.BufferID]domain.CloseOutcome{}
	for _, chat := range answer.Chats {
		outcomes[chat.ID] = chat.Outcome
	}
	return outcomes
}

func TestClosingChatsReachesTheOtherDeviceAndSkipsANewLine(t *testing.T) {
	started, server, _ := chattingRig(t)
	phone := newBrowser(t, server, "/api/")
	rooms := chatsNamed(t, server, "wren", "zeph", "#lounge")
	wren, zeph, lounge := rooms[0], rooms[1], rooms[2]
	laptop := openStream(t, server, "")
	if initial := laptop.next(t, "snapshot").data; !strings.Contains(initial, `"conversation-close"`) {
		t.Fatalf("the web client cannot offer closing with %s", initial)
	}
	started.irc.Say("wren", "reader", "one more thing")
	laptop.lineIDs(t, "one more thing")

	got := outcomesIn(t, phone.expect("closing", http.MethodPost, "conversations/close", closing(t, wren, zeph, lounge, domain.Buffer{ID: 999}), http.StatusOK))
	want := map[domain.BufferID]domain.CloseOutcome{wren.ID: domain.CloseChanged, zeph.ID: domain.CloseDone, lounge.ID: domain.CloseInvalid, 999: domain.CloseInvalid}
	for id, outcome := range want {
		if got[id] != outcome {
			t.Errorf("conversation %d answered %q, want %q", id, got[id], outcome)
		}
	}
	var closed domain.Buffer
	if err := json.Unmarshal([]byte(laptop.next(t, "buffer").data), &closed); err != nil || closed.ID != zeph.ID || !closed.Closed {
		t.Fatalf("the other device heard %+v (%v)", closed, err)
	}
	if closed.NewestAt == 0 {
		t.Error("the closed chat lost the time of its newest line")
	}
	var read domain.ReadState
	if err := json.Unmarshal([]byte(laptop.next(t, "read").data), &read); err != nil || read.Buffer != zeph.ID || read.ReadUpTo != zeph.Newest || read.Unread != 0 {
		t.Fatalf("the other device read %+v (%v)", read, err)
	}
	if waiting := chatsNamed(t, server, "wren")[0]; waiting.Closed || waiting.Unread != 2 || waiting.ReadUpTo != 0 {
		t.Errorf("the skipped chat is %+v", waiting)
	}
	page := phone.expect("reading the closed chat", http.MethodGet, "buffers/"+strconv.FormatInt(int64(zeph.ID), 10)+"/messages", "", http.StatusOK)
	if !strings.Contains(page, "hello from zeph") {
		t.Errorf("the closed chat lost its history: %s", page)
	}
}

func TestADeviceThatHeardAPinToggleCanCloseTheChat(t *testing.T) {
	_, server, _ := chattingRig(t)
	phone := newBrowser(t, server, "/api/")
	wren := chatsNamed(t, server, "wren")[0]
	laptop := openStream(t, server, "")
	laptop.next(t, "snapshot")
	heard := wren
	var order domain.ConversationsOrdered
	for _, step := range []string{`{"from":"direct","to":"pinned","restore":true}`, `{"from":"pinned","to":"direct","restore":true}`} {
		phone.expect("moving the pin", http.MethodPut, place(wren.ID), step, http.StatusNoContent)
		if err := json.Unmarshal([]byte(laptop.next(t, "conversations-ordered").data), &order); err != nil {
			t.Fatal(err)
		}
	}
	if len(order.States) != 1 || order.States[0].ID != wren.ID || order.States[0].StateVersion != wren.StateVersion+2 {
		t.Fatalf("the other device heard %+v after two pin changes of %+v", order.States, wren)
	}
	heard.StateVersion = order.States[0].StateVersion
	for _, each := range []struct {
		room domain.Buffer
		want domain.CloseOutcome
	}{{wren, domain.CloseChanged}, {heard, domain.CloseDone}} {
		body := phone.expect("closing", http.MethodPost, "conversations/close", closing(t, each.room), http.StatusOK)
		if got := outcomesIn(t, body)[wren.ID]; got != each.want {
			t.Errorf("closing at version %d answered %q, want %q", each.room.StateVersion, got, each.want)
		}
	}
}

func TestClosingRefusesRequestsThatNameNoClearSetOfChats(t *testing.T) {
	_, server, _ := chattingRig(t)
	phone := newBrowser(t, server, "/api/")
	wren := chatsNamed(t, server, "wren")[0]
	many := make([]domain.Buffer, 201)
	for index := range many {
		many[index].ID = domain.BufferID(index + 1)
	}
	for name, body := range map[string]string{
		"no chats": `{"chats":[]}`, "no list": `{}`, "one chat twice": closing(t, wren, wren),
		"a chat without a number": closing(t, wren, domain.Buffer{}), "a negative number": closing(t, wren, domain.Buffer{ID: -1}), "too many": closing(t, many...),
	} {
		phone.expect(name, http.MethodPost, "conversations/close", body, http.StatusBadRequest)
	}
	phone.expect("a page on another site", http.MethodPost, "conversations/close", closing(t, wren), http.StatusForbidden, "Sec-Fetch-Site", "cross-site")
	if after := chatsNamed(t, server, "wren")[0]; after.ChatState() != wren.ChatState() || after.Closed {
		t.Errorf("a refused request changed the chat to %+v", after)
	}
}

func TestOneOfManyDevicesClosesAChat(t *testing.T) {
	_, server, _ := chattingRig(t)
	rooms := chatsNamed(t, server, "wren", "zeph")
	body := closing(t, rooms...)
	answers := make([]answer, 8)
	start := make(chan struct{})
	var racing errgroup.Group
	for index := range answers {
		device := newBrowser(t, server, "/api/")
		racing.Go(func() (err error) {
			<-start
			answers[index], err = device.send(http.MethodPost, "conversations/close", body)
			return err
		})
	}
	close(start)
	if err := racing.Wait(); err != nil {
		t.Fatal(err)
	}
	closed := 0
	for _, each := range answers {
		if each.status != http.StatusOK {
			t.Fatalf("a device got %+v", each)
		}
		outcomes := outcomesIn(t, each.body)
		if outcomes[rooms[0].ID] != outcomes[rooms[1].ID] {
			t.Errorf("one request answered %v", outcomes)
		}
		if outcomes[rooms[0].ID] == domain.CloseDone {
			closed++
		}
	}
	if closed != 1 {
		t.Errorf("%d devices closed the chats, want 1", closed)
	}
}

func TestClosingStaysWithItsUser(t *testing.T) {
	users := startTwoUsers(t)
	irc, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	chats := func(id string) []domain.Buffer {
		t.Helper()
		snapshot, err := users.tenant(t, id).Chat.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(snapshot.Buffers, func(room domain.Buffer) bool { return room.Kind != domain.BufferQuery })
	}
	for id, account := range map[string]struct {
		nick    string
		browser browser
		friends []string
	}{users.adaID: {"ada", users.ada, []string{"wren"}}, users.brynID: {"bryn", users.bryn, []string{"wren", "zeph"}}} {
		joinNetwork(t, users.tenant(t, id).Chat, irc, account.nick)
		events := streamWith(t, &http.Client{Jar: account.browser.client.Jar}, users.server.URL+"/api/events")
		events.next(t, "snapshot")
		for _, nick := range account.friends {
			irc.Say(nick, account.nick, "hello from "+nick)
			events.lineIDs(t, "hello from "+nick)
		}
	}
	ada, bryn := chats(users.adaID), chats(users.brynID)
	if ada[0].ID != bryn[0].ID {
		t.Fatalf("the users hold %d and %d, want the same number so a leak would show", ada[0].ID, bryn[0].ID)
	}
	outcomes := outcomesIn(t, users.ada.expect("ada closes", http.MethodPost, "api/conversations/close", closing(t, bryn...), http.StatusOK))
	if outcomes[bryn[1].ID] != domain.CloseInvalid {
		t.Errorf("a chat that only bryn has answered %v", outcomes)
	}
	users.ada.expect("ada closes with her own state", http.MethodPost, "api/conversations/close", closing(t, chats(users.adaID)...), http.StatusOK)
	if after := chats(users.adaID); !after[0].Closed {
		t.Errorf("ada's chat is still open: %+v", after[0])
	}
	for index, room := range chats(users.brynID) {
		if room.Closed || room.ChatState() != bryn[index].ChatState() {
			t.Errorf("ada changed bryn's chat to %+v", room)
		}
	}
	anonymous := newBrowser(t, users.server, "/")
	anonymous.expect("a visitor", http.MethodPost, "api/conversations/close", closing(t, bryn...), http.StatusUnauthorized)
}
