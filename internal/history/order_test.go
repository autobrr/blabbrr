package history

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type arranged struct {
	store    *Store
	reader   *Reader
	path     string
	networks map[string]domain.NetworkID
	rooms    map[string]domain.BufferID
}

func openArranged(t *testing.T, names ...string) *arranged {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.db")
	store := openStore(t, path, Options{})
	a := &arranged{store: store, reader: store.Reader(), path: path, networks: map[string]domain.NetworkID{}, rooms: map[string]domain.BufferID{}}
	for _, name := range names {
		a.add(t, name)
	}
	return a
}

func (a *arranged) add(t *testing.T, name string) domain.BufferID {
	t.Helper()
	server, room, _ := strings.Cut(name, "/")
	if a.networks[server] == 0 {
		saved, err := a.store.SaveNetwork(t.Context(), domain.NetworkConfig{Name: server, Address: "127.0.0.1:1", Nick: "reader"})
		if err != nil {
			t.Fatal(err)
		}
		a.networks[server] = saved.ID
	}
	kind := domain.BufferQuery
	if domain.IsChannelName(room) {
		kind = domain.BufferChannel
	}
	buffer, created, err := a.store.EnsureBuffer(t.Context(), a.networks[server], room, kind, false)
	if err != nil || !created {
		t.Fatalf("add %s: created %t (%v)", name, created, err)
	}
	a.rooms[name] = buffer.ID
	return buffer.ID
}

func (a *arranged) execute(t *testing.T, statement string, args ...any) {
	t.Helper()
	if _, err := a.store.writer.ExecContext(t.Context(), statement, args...); err != nil {
		t.Fatal(err)
	}
}

func (a *arranged) reopen(t *testing.T) {
	t.Helper()
	closeStore(t, a.store)
	a.store = openStore(t, a.path, Options{})
	a.reader = a.store.Reader()
}

func (a *arranged) downgrade(t *testing.T) {
	t.Helper()
	a.execute(t, `ALTER TABLE buffers DROP COLUMN ordinary_rank; ALTER TABLE buffers DROP COLUMN pinned_rank;
		ALTER TABLE buffers DROP COLUMN ordinary_unknown;
		DELETE FROM migrations WHERE script IN ('042_mixed_pins.sql', '043_remembered_positions.sql')`)
}

func (a *arranged) names(ids []domain.BufferID) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		for name, room := range a.rooms {
			if room == id {
				names = append(names, name)
			}
		}
	}
	return strings.Join(names, " ")
}

func (a *arranged) order(t *testing.T) domain.ConversationsOrdered {
	t.Helper()
	saved, err := a.reader.Arrangement(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return saved.Order
}

func (a *arranged) shows(t *testing.T, when, pinned, channels, direct string) {
	t.Helper()
	order := a.order(t)
	for list, got := range map[string][2]string{
		"pins": {a.names(order.Pinned), pinned}, "channels": {a.names(order.Channels), channels}, "private chats": {a.names(order.Direct), direct},
	} {
		if got[0] != got[1] {
			t.Errorf("%s, the %s are\n%s, want\n%s", when, list, got[0], got[1])
		}
	}
}

func (a *arranged) room(t *testing.T, name string) domain.Buffer {
	t.Helper()
	room, err := a.reader.Buffer(t.Context(), a.rooms[name])
	if err != nil {
		t.Fatal(err)
	}
	return room
}

func (a *arranged) positions(t *testing.T, when string, want map[string]int) {
	t.Helper()
	for name, position := range want {
		if got := a.room(t, name).Position; got != position {
			t.Errorf("%s, older clients read %s at %d, want %d", when, name, got, position)
		}
	}
}

func (a *arranged) list(names ...string) []domain.BufferID {
	ids := make([]domain.BufferID, len(names))
	for index, name := range names {
		ids[index] = a.rooms[name]
	}
	return ids
}

func (a *arranged) legacy(t *testing.T, moving string, pinned bool, names ...string) []string {
	t.Helper()
	saved, err := a.store.OrderBuffers(t.Context(), a.rooms[moving], domain.BuffersOrdered{Buffers: a.list(names...), Pinned: pinned})
	if err != nil {
		t.Fatalf("older move of %s: %v", moving, err)
	}
	return a.groups(saved)
}

func (a *arranged) groups(saved Arrangement) []string {
	groups := make([]string, 0, len(saved.Groups))
	for _, group := range saved.Groups {
		groups = append(groups, fmt.Sprintf("%t %s", group.Pinned, a.names(group.Buffers)))
	}
	slices.Sort(groups)
	return groups
}

func (a *arranged) pin(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range slices.Backward(names) {
		if _, err := a.store.OrderBuffers(t.Context(), a.rooms[name], domain.BuffersOrdered{Buffers: a.list(name), Pinned: true}); err != nil {
			t.Fatal(err)
		}
	}
	saved := domain.ConversationMove{From: domain.ListPinned, To: domain.ListPinned, View: domain.ViewMixed}
	for index := 1; index < len(names); index++ {
		saved.After = a.rooms[names[index-1]]
		if _, err := a.store.MoveConversation(t.Context(), a.rooms[names[index]], saved); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnUpgradeKeepsTheOrderPeopleSaw(t *testing.T) {
	a := openArranged(t,
		"one/#b", "one/#a", "one/#c", "one/#Old", "one/zoe", "one/#pinB", "one/#pinA", "one/pal", "one/#gone",
		"two/amy", "two/#x", "two/#pinC", "two/mate", "two/ada")
	a.execute(t, `UPDATE networks SET position = CASE name WHEN 'two' THEN 1 ELSE 2 END`)
	for name, saved := range map[string]string{
		"one/#c": "position = 1", "one/#Old": "position = 1, closed = 1", "one/#pinB": "pinned = 1", "one/#pinA": "pinned = 1",
		"one/#gone": "pinned = 1, position = 1, closed = 1", "one/pal": "pinned = 1", "two/#pinC": "pinned = 1, position = 3", "two/mate": "pinned = 1",
	} {
		a.execute(t, `UPDATE buffers SET `+saved+` WHERE id = ?`, a.rooms[name])
	}
	a.downgrade(t)
	a.reopen(t)

	check := func(when string) {
		t.Helper()
		a.shows(t, when,
			"two/#pinC two/mate one/#gone one/#pinA one/#pinB one/pal",
			"one/#c one/#Old one/#a one/#b two/#x",
			"two/ada two/amy one/zoe")
		for _, name := range []string{"one/#Old", "one/#gone"} {
			if room := a.room(t, name); !room.Closed || room.Pinned != (name == "one/#gone") {
				t.Errorf("%s, %s came back as %+v", when, name, room)
			}
		}
		a.positions(t, when, map[string]int{
			"one/#c": 1, "one/#Old": 2, "one/#a": 3, "one/#b": 4, "two/#x": 0, "one/zoe": 0, "two/amy": 0,
			"one/#gone": 1, "one/#pinA": 2, "one/#pinB": 3, "one/pal": 1, "two/#pinC": 1, "two/mate": 1,
		})
	}
	check("after the upgrade")
	a.reopen(t)
	check("after a restart")
	if _, err := a.store.SetBufferClosed(t.Context(), a.rooms["one/#Old"], false); err != nil {
		t.Fatal(err)
	}
	if got := a.names(a.order(t).Channels); got != "one/#c one/#Old one/#a one/#b two/#x" {
		t.Fatalf("reopening moved a channel: %s", got)
	}
	a.add(t, "two/bea")
	a.add(t, "two/#m")
	order := a.order(t)
	if got := a.names(order.Direct); got != "two/ada two/amy two/bea one/zoe" {
		t.Errorf("an automatic list placed the new chat as %s", got)
	}
	if got := a.names(order.Channels); got != "one/#c one/#Old one/#a one/#b two/#m two/#x" {
		t.Errorf("an automatic list placed the new channel as %s", got)
	}
}

func TestAnUpgradeFixesPrivateChatsThatFollowedTheirNetworks(t *testing.T) {
	a := openArranged(t, "one/Zoe", "two/Amy", "two/Bo")
	a.downgrade(t)
	a.reopen(t)
	a.shows(t, "after the upgrade", "", "", "one/Zoe two/Amy two/Bo")
	a.positions(t, "after the upgrade", map[string]int{"one/Zoe": 1, "two/Amy": 1, "two/Bo": 2})
	if err := a.store.OrderNetworks(t.Context(), []domain.NetworkID{a.networks["two"], a.networks["one"]}); err != nil {
		t.Fatal(err)
	}
	a.reopen(t)
	a.shows(t, "after moving a network", "", "", "one/Zoe two/Amy two/Bo")
}

func TestAutomaticOrderComparesLowercaseBytesThenID(t *testing.T) {
	a := openArranged(t, "n/|x", "n/_x", "n/[x", "n/Éa", "n/éb", "n/z", "n/10", "n/9", "n/ÅB", "n/åa", "n/same", "n/İ", "n/i2")
	alphabetical := "n/10 n/9 n/[x n/_x n/İ n/i2 n/same n/z n/|x n/åa n/ÅB n/Éa n/éb"
	a.shows(t, "with every kind of name", "", "", alphabetical)
	a.downgrade(t)
	a.reopen(t)
	a.shows(t, "after the upgrade", "", "", alphabetical)
	a.positions(t, "after the upgrade", map[string]int{"n/10": 0, "n/éb": 0})
	a.add(t, "m/{x")
	a.add(t, "m/Same")
	a.shows(t, "with equal names on another network", "", "", "n/10 n/9 n/[x n/_x n/İ n/i2 n/same m/Same n/z m/{x n/|x n/åa n/ÅB n/Éa n/éb")
}

func TestMovingPinsAcrossNetworksKeepsHiddenSlots(t *testing.T) {
	a := openArranged(t, "one/#c1", "one/d1", "two/#c2", "two/d2", "one/#plain")
	a.pin(t, "one/#c1", "one/d1", "two/#c2", "two/d2")
	ctx := t.Context()
	move := func(name string, change domain.ConversationMove) []string {
		t.Helper()
		change.From, change.To = domain.ListPinned, domain.ListPinned
		saved, err := a.store.MoveConversation(ctx, a.rooms[name], change)
		if err != nil {
			t.Fatalf("move %s: %v", name, err)
		}
		if got := a.order(t); !slices.Equal(got.Pinned, saved.Order.Pinned) {
			t.Fatalf("the answer lists %v, the database %v", saved.Order.Pinned, got.Pinned)
		}
		return a.groups(saved)
	}
	pins := func(when, want string) {
		t.Helper()
		a.shows(t, when, want, "one/#plain", "")
	}
	move("two/#c2", domain.ConversationMove{View: domain.ViewChannels, Before: a.rooms["one/#c1"]})
	pins("in the channels tab", "two/#c2 one/d1 one/#c1 two/d2")
	move("two/#c2", domain.ConversationMove{View: domain.ViewMixed, After: a.rooms["one/#c1"]})
	pins("in the mixed view", "one/d1 one/#c1 two/#c2 two/d2")
	if groups := move("two/d2", domain.ConversationMove{View: domain.ViewMixed, Before: a.rooms["two/#c2"]}); !slices.Equal(groups, []string{"true two/d2"}) {
		t.Errorf("older clients heard %q", groups)
	}
	pins("between channels of two networks", "one/d1 one/#c1 two/d2 two/#c2")
	move("one/d1", domain.ConversationMove{View: domain.ViewDirect, Edge: domain.EdgeEnd})
	pins("at the end of the DMs tab", "two/d2 one/#c1 one/d1 two/#c2")
	move("one/#c1", domain.ConversationMove{View: domain.ViewMixed, Visible: a.list("one/#c1", "two/#c2", "two/d2"), Edge: domain.EdgeStart})
	pins("with one row hidden", "one/#c1 two/d2 one/d1 two/#c2")
	if _, err := a.store.MuteNetwork(ctx, a.networks["two"], true); err != nil {
		t.Fatal(err)
	}
	if err := a.store.OrderNetworks(ctx, []domain.NetworkID{a.networks["two"], a.networks["one"]}); err != nil {
		t.Fatal(err)
	}
	a.reopen(t)
	pins("after muting, moving a network and a restart", "one/#c1 two/d2 one/d1 two/#c2")
	if room := a.room(t, "two/d2"); !room.Pinned || !room.Muted || room.Network != a.networks["two"] {
		t.Errorf("the muted pin came back as %+v", room)
	}
}

func TestMovingAPrivateChatFixesOneListAndLeavesTheOthersAlone(t *testing.T) {
	a := openArranged(t, "one/#b", "one/#a", "one/amy", "one/bea", "two/cat", "two/dee")
	saved, err := a.store.MoveConversation(t.Context(), a.rooms["two/dee"], domain.ConversationMove{
		From: domain.ListDirect, To: domain.ListDirect, View: domain.ViewNetwork, Network: a.networks["two"], Before: a.rooms["two/cat"],
	})
	if err != nil {
		t.Fatal(err)
	}
	a.shows(t, "after the move", "", "one/#a one/#b", "one/amy one/bea two/dee two/cat")
	if groups := a.groups(saved); !slices.Equal(groups, []string{"false one/amy one/bea", "false two/dee two/cat"}) {
		t.Errorf("older clients heard %q", groups)
	}
	a.positions(t, "after the move", map[string]int{"one/#a": 0, "one/#b": 0, "one/amy": 1, "one/bea": 2, "two/dee": 1, "two/cat": 2})
	a.add(t, "one/abe")
	a.shows(t, "after a new chat", "", "one/#a one/#b", "one/amy one/bea two/dee two/cat one/abe")
}

func TestOlderMovesOnlyTouchTheirOwnSlots(t *testing.T) {
	a := openArranged(t, "one/#a", "one/#b", "one/#c", "one/amy", "two/#x", "two/pat")
	a.pin(t, "one/#a", "two/#x", "one/#b", "two/pat")
	if groups := a.legacy(t, "one/#b", true, "one/#b", "one/#a"); !slices.Equal(groups, []string{"true one/#b one/#a"}) {
		t.Errorf("older clients heard %q", groups)
	}
	a.shows(t, "after an older move", "one/#b two/#x one/#a two/pat", "one/#c", "one/amy")
	if groups := a.legacy(t, "one/#c", true, "one/#b", "one/#c", "one/#a"); !slices.Equal(groups, []string{"true one/#b one/#c one/#a"}) {
		t.Errorf("older clients heard %q", groups)
	}
	a.shows(t, "after an older pin between two peers", "one/#b one/#c two/#x one/#a two/pat", "", "one/amy")
	a.legacy(t, "one/amy", true, "one/amy")
	a.shows(t, "after an older pin without peers", "one/amy one/#b one/#c two/#x one/#a two/pat", "", "")
	groups := a.legacy(t, "one/#c", false, "one/#c")
	if !slices.Equal(groups, []string{"false one/#c", "true one/#b one/#a"}) {
		t.Errorf("older clients heard %q", groups)
	}
	a.shows(t, "after an older unpin", "one/amy one/#b two/#x one/#a two/pat", "one/#c", "")
	a.positions(t, "after an older unpin", map[string]int{"one/#b": 1, "one/#a": 2, "two/#x": 1, "one/amy": 1, "one/#c": 1})
	a.legacy(t, "one/#a", false, "one/#c", "one/#a")
	a.shows(t, "after an older unpin below a peer", "one/amy one/#b two/#x two/pat", "one/#c one/#a", "")
}

func TestAClosedPinKeepsItsPlaceWhileOthersMove(t *testing.T) {
	a := openArranged(t, "one/#a", "one/pal", "two/#x", "two/#y")
	a.pin(t, "one/#a", "one/pal", "two/#x", "two/#y")
	if _, err := a.store.CloseQuery(t.Context(), a.rooms["one/pal"]); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.MoveConversation(t.Context(), a.rooms["two/#y"], domain.ConversationMove{
		From: domain.ListPinned, To: domain.ListPinned, View: domain.ViewMixed, Before: a.rooms["one/#a"],
	}); err != nil {
		t.Fatal(err)
	}
	room, err := a.store.SetBufferClosed(t.Context(), a.rooms["one/pal"], false)
	if err != nil || !room.Pinned {
		t.Fatalf("the pin came back as %+v (%v)", room, err)
	}
	a.shows(t, "after reopening", "two/#y one/pal one/#a two/#x", "", "")
}

func TestAStaleOrForeignMoveChangesNothing(t *testing.T) {
	a := openArranged(t, "one/#a", "one/#b", "one/#c", "two/#x", "two/pat", "two/#gone")
	a.pin(t, "one/#a", "two/pat", "two/#x", "two/#gone")
	if _, err := a.store.SetBufferClosed(t.Context(), a.rooms["two/#gone"], true); err != nil {
		t.Fatal(err)
	}
	before := a.order(t)
	pin := domain.ConversationMove{From: domain.ListPinned, To: domain.ListPinned, View: domain.ViewMixed}
	with := func(change func(*domain.ConversationMove)) domain.ConversationMove {
		move := pin
		change(&move)
		return move
	}
	for name, stale := range map[string]struct {
		room string
		move domain.ConversationMove
	}{
		"a missing target":              {"one/#a", with(func(m *domain.ConversationMove) { m.After = 9999 })},
		"a closed target":               {"one/#a", with(func(m *domain.ConversationMove) { m.After = a.rooms["two/#gone"] })},
		"an unpinned target":            {"one/#a", with(func(m *domain.ConversationMove) { m.After = a.rooms["one/#b"] })},
		"itself":                        {"one/#a", with(func(m *domain.ConversationMove) { m.After = a.rooms["one/#a"] })},
		"an unpinned source":            {"one/#b", with(func(m *domain.ConversationMove) { m.Before = a.rooms["one/#a"] })},
		"a closed source":               {"two/#gone", with(func(m *domain.ConversationMove) { m.Before = a.rooms["one/#a"] })},
		"a source outside the view":     {"two/pat", with(func(m *domain.ConversationMove) { m.View, m.Before = domain.ViewChannels, a.rooms["one/#a"] })},
		"a target outside the view":     {"one/#a", with(func(m *domain.ConversationMove) { m.View, m.After = domain.ViewChannels, a.rooms["two/pat"] })},
		"another network's channel":     {"one/#b", domain.ConversationMove{From: domain.ListChannels, To: domain.ListChannels, View: domain.ViewNetwork, Network: a.networks["one"], After: a.rooms["two/#x"]}},
		"the filter of another network": {"one/#b", domain.ConversationMove{From: domain.ListChannels, To: domain.ListChannels, View: domain.ViewNetwork, Network: a.networks["two"], After: a.rooms["one/#c"]}},
		"a repeated row": {"one/#a", with(func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["two/pat"], a.list("one/#a", "two/pat", "one/#a")
		})},
		"a row that never existed": {"one/#a", with(func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["two/pat"], append(a.list("one/#a", "two/pat"), 9999)
		})},
		"a pin closed on another device": {"one/#a", with(func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["two/pat"], a.list("one/#a", "two/#gone", "two/pat")
		})},
		"a channel no longer pinned": {"one/#a", with(func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["two/pat"], a.list("one/#a", "one/#b", "two/pat")
		})},
		"a hidden target":  {"one/#a", with(func(m *domain.ConversationMove) { m.After, m.Visible = a.rooms["two/pat"], a.list("one/#a", "two/#x") })},
		"an empty filter":  {"one/#a", with(func(m *domain.ConversationMove) { m.After, m.Visible = a.rooms["two/pat"], []domain.BufferID{} })},
		"a missing source": {"nowhere", with(func(m *domain.ConversationMove) { m.After = a.rooms["two/pat"] })},
	} {
		if !stale.move.Valid() {
			t.Fatalf("%s is refused before it reaches the list", name)
		}
		if _, err := a.store.MoveConversation(t.Context(), a.rooms[stale.room], stale.move); !errors.Is(err, ErrNotFound) {
			t.Errorf("a move with %s ended with %v", name, err)
		}
		if after := a.order(t); fmt.Sprint(after) != fmt.Sprint(before) {
			t.Fatalf("a move with %s left %+v, want %+v", name, after, before)
		}
	}
	for name, change := range map[string]func(*domain.ConversationMove){
		"no target":         func(*domain.ConversationMove) {},
		"two targets":       func(m *domain.ConversationMove) { m.Before, m.After = 1, 2 },
		"a target and edge": func(m *domain.ConversationMove) { m.Before, m.Edge = 1, domain.EdgeStart },
		"an unknown edge":   func(m *domain.ConversationMove) { m.Edge = "middle" },
		"an unknown view":   func(m *domain.ConversationMove) { m.View, m.Before = "recent", 1 },
		"mixed ordinary channels": func(m *domain.ConversationMove) {
			m.From, m.To, m.Before = domain.ListChannels, domain.ListChannels, 1
		},
		"private chats in the channel view": func(m *domain.ConversationMove) {
			m.From, m.To, m.View, m.Before = domain.ListDirect, domain.ListDirect, domain.ViewChannels, 1
		},
		"an unknown list":     func(m *domain.ConversationMove) { m.From, m.To, m.Before = "recent", "recent", 1 },
		"another list":        func(m *domain.ConversationMove) { m.To, m.Before = domain.ListDirect, 1 },
		"no network":          func(m *domain.ConversationMove) { m.View, m.Before = domain.ViewNetwork, 1 },
		"a stray network":     func(m *domain.ConversationMove) { m.Network, m.Before = 1, 1 },
		"nothing but a place": func(m *domain.ConversationMove) { *m = domain.ConversationMove{Before: 1} },
	} {
		if with(change).Valid() {
			t.Errorf("a move with %s is valid", name)
		}
	}
}

func (a *arranged) move(t *testing.T, name string, list domain.ConversationList, before string) []string {
	t.Helper()
	move := domain.ConversationMove{From: list, To: list, View: domain.ViewDirect, Before: a.rooms[before]}
	if list == domain.ListChannels {
		server, _, _ := strings.Cut(name, "/")
		move.View, move.Network = domain.ViewNetwork, a.networks[server]
	}
	saved, err := a.store.MoveConversation(t.Context(), a.rooms[name], move)
	if err != nil {
		t.Fatalf("move %s: %v", name, err)
	}
	return a.groups(saved)
}

func (a *arranged) reset(t *testing.T, reset domain.ConversationReset) []string {
	t.Helper()
	saved, err := a.store.ResetConversations(t.Context(), reset)
	if err != nil {
		t.Fatalf("reset %+v: %v", reset, err)
	}
	if got := a.order(t); !slices.Equal(got.Channels, saved.Order.Channels) || !slices.Equal(got.Direct, saved.Order.Direct) || !slices.Equal(got.Pinned, saved.Order.Pinned) {
		t.Fatalf("the answer lists %+v, the database %+v", saved.Order, got)
	}
	return a.groups(saved)
}

func TestNewConversationsGoLastInTheOrderTheyArrive(t *testing.T) {
	a := openArranged(t, "one/#b", "one/#a", "one/zoe", "two/amy")
	a.move(t, "one/#b", domain.ListChannels, "one/#a")
	a.move(t, "one/zoe", domain.ListDirect, "two/amy")
	for _, name := range []string{"one/#z", "one/#c", "two/yan", "one/bo"} {
		a.add(t, name)
	}
	check := func(when string) {
		t.Helper()
		a.shows(t, when, "", "one/#b one/#a one/#z one/#c", "one/zoe two/amy two/yan one/bo")
	}
	check("after new conversations")
	a.reopen(t)
	check("after a restart")
	a.move(t, "one/#c", domain.ListChannels, "one/#b")
	a.shows(t, "after moving a new channel", "", "one/#c one/#b one/#a one/#z", "one/zoe two/amy two/yan one/bo")
}

func TestAResetSortsOneListAndLeavesTheOthersAlone(t *testing.T) {
	a := openArranged(t,
		"one/#a", "one/#b", "one/#c", "one/#gone", "one/#pin", "two/#x", "two/#y",
		"one/amy", "two/bea", "one/cat", "two/pal")
	a.move(t, "one/#pin", domain.ListChannels, "one/#a")
	a.move(t, "one/#gone", domain.ListChannels, "one/#a")
	a.move(t, "one/#c", domain.ListChannels, "one/#a")
	a.move(t, "two/#y", domain.ListChannels, "two/#x")
	a.move(t, "one/cat", domain.ListDirect, "one/amy")
	a.pin(t, "two/pal", "one/#pin")
	if _, err := a.store.SetBufferClosed(t.Context(), a.rooms["one/#gone"], true); err != nil {
		t.Fatal(err)
	}
	const pins, direct = "two/pal one/#pin", "one/cat one/amy two/bea"
	a.shows(t, "before the reset", pins, "one/#gone one/#c one/#a one/#b two/#y two/#x", direct)

	if groups := a.reset(t, domain.ConversationReset{List: domain.ListChannels, Network: a.networks["one"]}); !slices.Equal(groups, []string{"false one/#a one/#b one/#c one/#gone"}) {
		t.Errorf("older clients heard %q", groups)
	}
	a.shows(t, "after the reset", pins, "one/#a one/#b one/#c one/#gone two/#y two/#x", direct)
	a.positions(t, "after the reset", map[string]int{"one/#a": 0, "one/#c": 0, "one/#gone": 0, "one/#pin": 1, "two/#y": 1, "two/#x": 2, "one/cat": 1})
	a.add(t, "one/#z")
	a.add(t, "one/#aa")
	if _, err := a.store.SetBufferClosed(t.Context(), a.rooms["one/#gone"], false); err != nil {
		t.Fatal(err)
	}
	const channels = "one/#a one/#aa one/#b one/#c one/#gone one/#z two/#y two/#x"
	a.shows(t, "after new and returning channels", pins, channels, direct)
	a.reopen(t)
	a.shows(t, "after a restart", pins, channels, direct)

	if groups := a.reset(t, domain.ConversationReset{List: domain.ListDirect}); !slices.Equal(groups, []string{"false one/amy one/cat", "false two/bea"}) {
		t.Errorf("older clients heard %q", groups)
	}
	a.add(t, "two/abe")
	const sorted = "two/abe one/amy two/bea one/cat"
	a.shows(t, "after resetting the private chats", pins, channels, sorted)
	if groups := a.reset(t, domain.ConversationReset{List: domain.ListDirect}); len(groups) != 0 {
		t.Errorf("a repeated reset told older clients %q", groups)
	}
	a.shows(t, "after a repeated reset", pins, channels, sorted)
	a.move(t, "one/cat", domain.ListDirect, "two/abe")
	a.shows(t, "after moving again", pins, channels, "one/cat two/abe one/amy two/bea")
}

func TestAResetUsesTheAutomaticOrderForEveryKindOfName(t *testing.T) {
	a := openArranged(t, "n/|x", "n/_x", "n/[x", "n/Éa", "n/éb", "n/z", "n/10", "n/9", "n/ÅB", "n/åa", "m/Same", "n/same", "n/İ", "n/i2")
	const automatic = "n/10 n/9 n/[x n/_x n/İ n/i2 m/Same n/same n/z n/|x n/åa n/ÅB n/Éa n/éb"
	a.shows(t, "before a move", "", "", automatic)
	a.move(t, "n/éb", domain.ListDirect, "n/10")
	a.move(t, "n/same", domain.ListDirect, "m/Same")
	a.shows(t, "after two moves", "", "", "n/éb n/10 n/9 n/[x n/_x n/İ n/i2 n/same m/Same n/z n/|x n/åa n/ÅB n/Éa")
	a.reset(t, domain.ConversationReset{List: domain.ListDirect})
	a.shows(t, "after the reset", "", "", automatic)
}

func TestAResetWithoutConversationsChangesNothing(t *testing.T) {
	a := openArranged(t, "one/#b", "one/#a", "two/amy")
	a.move(t, "one/#b", domain.ListChannels, "one/#a")
	for name, network := range map[string]domain.NetworkID{"a network without channels": a.networks["two"], "a network that left": 999} {
		if _, err := a.store.ResetConversations(t.Context(), domain.ConversationReset{List: domain.ListChannels, Network: network}); !errors.Is(err, ErrNotFound) {
			t.Errorf("resetting %s ended with %v", name, err)
		}
	}
	a.shows(t, "after refused resets", "", "one/#b one/#a", "two/amy")
	for name, reset := range map[string]domain.ConversationReset{
		"no list":                           {},
		"pins":                              {List: domain.ListPinned},
		"channels of every network":         {List: domain.ListChannels},
		"a negative network":                {List: domain.ListChannels, Network: -1},
		"private chats of just one network": {List: domain.ListDirect, Network: 1},
	} {
		if reset.Valid() {
			t.Errorf("a reset of %s is valid", name)
		}
	}
}

func TestMovesOnNewAndOlderClientsBothSurvive(t *testing.T) {
	a := openArranged(t, "one/#a", "one/#b", "one/#c", "one/#d", "one/pal", "two/#x")
	if groups := a.move(t, "one/#d", domain.ListChannels, "one/#a"); !slices.Equal(groups, []string{"false one/#d one/#a one/#b one/#c"}) {
		t.Fatalf("older clients heard %q", groups)
	}
	a.legacy(t, "one/#c", false, "one/#d", "one/#a", "one/#c", "one/#b")
	a.shows(t, "after both moves", "", "one/#d one/#a one/#c one/#b two/#x", "one/pal")
	a.positions(t, "after both moves", map[string]int{"one/#d": 1, "one/#a": 2, "one/#c": 3, "one/#b": 4, "two/#x": 0, "one/pal": 0})
}

func TestMovesFromManyDevicesLoseNoConversation(t *testing.T) {
	a := openArranged(t, "one/#a", "one/#b", "one/#c", "one/pal", "two/#x", "two/#y", "two/pat", "two/#z")
	names := []string{"one/#a", "one/#b", "one/#c", "one/pal", "two/#x", "two/#y", "two/pat", "two/#z"}
	a.pin(t, names...)
	ctx := context.WithoutCancel(t.Context())
	start := make(chan struct{})
	var waiting sync.WaitGroup
	for index := range 16 {
		waiting.Go(func() {
			<-start
			moving, target := names[index%len(names)], names[(index+3)%len(names)]
			if _, err := a.store.MoveConversation(ctx, a.rooms[moving], domain.ConversationMove{
				From: domain.ListPinned, To: domain.ListPinned, View: domain.ViewMixed, Before: a.rooms[target],
			}); err != nil {
				t.Errorf("move %s: %v", moving, err)
			}
		})
	}
	close(start)
	waiting.Wait()
	rows, err := a.store.writer.QueryContext(ctx, `SELECT pinned_rank FROM buffers ORDER BY pinned_rank`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for want := 1; rows.Next(); want++ {
		var rank int
		if err := rows.Scan(&rank); err != nil || rank != want {
			t.Fatalf("rank %d, want %d (%v)", rank, want, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if pinned := a.order(t).Pinned; len(pinned) != len(names) {
		t.Fatalf("%d pins are left of %d", len(pinned), len(names))
	}
}

func (a *arranged) change(t *testing.T, name string, change domain.ConversationMove) []string {
	t.Helper()
	if !change.Valid() {
		t.Fatalf("%+v is refused before it reaches the list", change)
	}
	before := a.older(t)
	saved, err := a.store.MoveConversation(t.Context(), a.rooms[name], change)
	if err != nil {
		t.Fatalf("move %s with %+v: %v", name, change, err)
	}
	if got := a.order(t); fmt.Sprint(got) != fmt.Sprint(saved.Order) {
		t.Fatalf("the answer lists %+v, the database %+v", saved.Order, got)
	}
	if got, want := before.hear(saved.Groups), a.older(t); got.sequence() != want.sequence() {
		t.Fatalf("after moving %s, an older client shows\n%s, want\n%s", name, got.sequence(), want.sequence())
	}
	return a.groups(saved)
}

func (a *arranged) restore(t *testing.T, name string, pinned bool) []string {
	t.Helper()
	from, to := domain.ListPinned, domain.ListDirect
	if _, room, _ := strings.Cut(name, "/"); domain.IsChannelName(room) {
		to = domain.ListChannels
	}
	if pinned {
		from, to = to, from
	}
	return a.change(t, name, domain.ConversationMove{From: from, To: to, Restore: true})
}

type olderClient []domain.Buffer

func (a *arranged) older(t *testing.T) olderClient {
	t.Helper()
	rooms, err := a.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := a.reader.Arrangement(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	saved.Place(rooms)
	return rooms
}

func (o olderClient) hear(groups []domain.BuffersOrdered) olderClient {
	rooms := slices.Clone(o)
	for _, group := range groups {
		for index := range rooms {
			if place := slices.Index(group.Buffers, rooms[index].ID); place >= 0 {
				rooms[index].Pinned, rooms[index].Position = group.Pinned, place+1
			}
		}
	}
	return rooms
}

func (o olderClient) sequence() string {
	rooms := slices.Clone(o)
	last := func(room domain.Buffer) int { return cmp.Or(room.Position, math.MaxInt) }
	slices.SortFunc(rooms, func(left, right domain.Buffer) int {
		return cmp.Or(cmp.Compare(left.Network, right.Network), cmp.Compare(left.Kind, right.Kind), cmp.Compare(last(left), last(right)),
			cmp.Compare(strings.ToLower(left.Name), strings.ToLower(right.Name)))
	})
	lists := map[bool][]string{}
	for _, room := range rooms {
		lists[room.Pinned] = append(lists[room.Pinned], fmt.Sprintf("%d/%s", room.Network, room.Name))
	}
	return fmt.Sprint(lists)
}

func (a *arranged) close(t *testing.T, name string, closed bool) {
	t.Helper()
	if _, err := a.store.SetBufferClosed(t.Context(), a.rooms[name], closed); err != nil {
		t.Fatal(err)
	}
}

func TestPinningUpdatesBothListsOnOlderClients(t *testing.T) {
	a := openArranged(t, "one/amy", "one/lin", "one/sky", "two/zoe")
	a.restore(t, "one/lin", true)
	want := []string{"false one/sky", "true one/amy one/lin"}
	if got := a.legacy(t, "one/amy", true, "one/amy", "one/lin"); !slices.Equal(got, want) {
		t.Errorf("pin from an older client sent %q, want %q", got, want)
	}
	if got := a.restore(t, "one/amy", false); !slices.Equal(got, []string{"false one/amy one/sky", "true one/lin"}) {
		t.Errorf("unpin sent %q", got)
	}
	if got := a.restore(t, "one/amy", true); !slices.Equal(got, want) {
		t.Errorf("pin from a newer client sent %q, want %q", got, want)
	}
}

func TestATemporaryPinReturnsToBothOfItsPlaces(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo", "two/elena", "one/zoe", "one/lin", "one/#trails", "one/#a")
	a.pin(t, "one/lin", "one/#trails")
	const channels = "one/#a"
	a.restore(t, "two/elena", true)
	a.shows(t, "after a first pin", "two/elena one/lin one/#trails", channels, "one/amy one/bo one/zoe")
	a.change(t, "two/elena", domain.ConversationMove{From: domain.ListPinned, To: domain.ListPinned, View: domain.ViewMixed, After: a.rooms["one/lin"]})
	for range 3 {
		a.restore(t, "two/elena", false)
		a.shows(t, "after an unpin", "one/lin one/#trails", channels, "one/amy one/bo two/elena one/zoe")
		a.reopen(t)
		a.restore(t, "two/elena", true)
		a.shows(t, "after pinning again", "one/lin two/elena one/#trails", channels, "one/amy one/bo one/zoe")
	}
	a.restore(t, "two/elena", false)
	a.add(t, "two/bryn")
	a.shows(t, "after a new chat", "one/lin one/#trails", channels, "one/amy one/bo two/bryn two/elena one/zoe")
	a.positions(t, "after a new chat", map[string]int{"two/elena": 0, "one/amy": 0, "one/lin": 1, "one/#trails": 1})
}

func TestAnUnpinReturnsAmongTheSurvivorsOfAManualList(t *testing.T) {
	a := openArranged(t, "one/#a", "one/#b", "one/#c", "one/#d", "one/#e", "two/#x")
	a.move(t, "one/#e", domain.ListChannels, "one/#a")
	a.restore(t, "one/#b", true)
	a.close(t, "one/#a", true)
	a.move(t, "one/#d", domain.ListChannels, "one/#c")
	a.add(t, "one/#new")
	a.reopen(t)
	a.restore(t, "one/#b", false)
	a.shows(t, "after an unpin", "", "one/#e one/#a one/#b one/#d one/#c one/#new two/#x", "")
	a.close(t, "one/#a", false)
	a.shows(t, "after reopening a neighbor", "", "one/#e one/#a one/#b one/#d one/#c one/#new two/#x", "")
}

func TestAPinKeepsItsAutomaticPlaceWhileTheListIsArranged(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo", "one/cat", "two/dee")
	a.restore(t, "one/bo", true)
	a.move(t, "two/dee", domain.ListDirect, "one/amy")
	a.restore(t, "one/bo", false)
	a.shows(t, "after an unpin", "", "", "two/dee one/bo one/amy one/cat")

	a.add(t, "one/eve")
	a.add(t, "one/fay")
	a.restore(t, "one/eve", true)
	a.move(t, "one/fay", domain.ListDirect, "one/cat")
	a.add(t, "one/abe")
	a.restore(t, "one/eve", false)
	a.shows(t, "after a new chat was pinned for a while", "", "", "two/dee one/bo one/amy one/fay one/eve one/cat one/abe")
}

func TestAPinFromBeforeTheUpgradeGoesLastInAManualList(t *testing.T) {
	a := openArranged(t, "one/#c", "one/#a", "one/#b", "one/#pin", "one/#aaa", "one/abe", "one/aya", "two/bea")
	for name, saved := range map[string]string{
		"one/#c": "position = 1", "one/#a": "position = 2", "one/#pin": "pinned = 1, position = 1", "one/#aaa": "pinned = 1, position = 2", "one/abe": "pinned = 1",
	} {
		a.execute(t, `UPDATE buffers SET `+saved+` WHERE id = ?`, a.rooms[name])
	}
	a.downgrade(t)
	a.reopen(t)
	const pins = "one/#pin one/#aaa one/abe"
	a.shows(t, "after the upgrade", pins, "one/#c one/#a one/#b", "one/aya two/bea")

	a.move(t, "one/#b", domain.ListChannels, "one/#a")
	a.add(t, "one/#new")
	a.restore(t, "one/#aaa", false)
	a.shows(t, "after the first return", "one/#pin one/abe", "one/#c one/#b one/#a one/#new one/#aaa", "one/aya two/bea")
	a.add(t, "one/#later")
	a.move(t, "one/#new", domain.ListChannels, "one/#c")
	a.reopen(t)
	a.restore(t, "one/#pin", false)
	a.shows(t, "after the second return", "one/abe", "one/#new one/#c one/#b one/#a one/#aaa one/#later one/#pin", "one/aya two/bea")

	a.move(t, "two/bea", domain.ListDirect, "one/aya")
	a.restore(t, "one/abe", false)
	a.shows(t, "after a list became manual", "", "one/#new one/#c one/#b one/#a one/#aaa one/#later one/#pin", "two/bea one/aya one/abe")
	a.restore(t, "one/#pin", true)
	a.restore(t, "one/#pin", false)
	a.shows(t, "after a repeated pin", "", "one/#new one/#c one/#b one/#a one/#aaa one/#later one/#pin", "two/bea one/aya one/abe")
}

func TestAPinFromBeforeTheUpgradeSortsIntoAnAutomaticList(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo", "one/cat", "one/dee")
	a.execute(t, `UPDATE buffers SET pinned = 1 WHERE id IN (?, ?)`, a.rooms["one/bo"], a.rooms["one/dee"])
	a.downgrade(t)
	a.reopen(t)
	a.restore(t, "one/bo", false)
	a.shows(t, "after the return", "one/dee", "", "one/amy one/bo one/cat")
	a.reset(t, domain.ConversationReset{List: domain.ListDirect})
	a.move(t, "one/cat", domain.ListDirect, "one/amy")
	a.restore(t, "one/dee", false)
	a.shows(t, "after a reset gave the other pin a place", "", "", "one/cat one/amy one/bo one/dee")
}

func TestAClosedConversationRemembersBothPlaces(t *testing.T) {
	a := openArranged(t, "one/#a", "one/amy", "one/bo", "two/cat", "two/#x")
	a.move(t, "two/cat", domain.ListDirect, "one/bo")
	a.pin(t, "one/#a", "two/cat", "two/#x")
	for _, name := range []string{"two/cat", "two/#x"} {
		a.close(t, name, true)
	}
	a.restore(t, "one/#a", false)
	a.reopen(t)
	a.close(t, "two/cat", false)
	if room := a.room(t, "two/cat"); !room.Pinned {
		t.Fatalf("the pin came back as %+v", room)
	}
	a.restore(t, "one/#a", true)
	a.shows(t, "after reopening", "one/#a two/cat two/#x", "", "one/amy one/bo")
	a.restore(t, "two/cat", false)
	a.close(t, "two/cat", true)
	a.close(t, "one/amy", true)
	a.close(t, "two/cat", false)
	a.restore(t, "two/cat", true)
	a.shows(t, "after closing an ordinary chat", "one/#a two/cat two/#x", "", "one/amy one/bo")
	a.restore(t, "two/cat", false)
	a.shows(t, "after the last unpin", "one/#a two/#x", "", "one/amy two/cat one/bo")
}

func TestAPlacedPinKeepsHiddenPeersInOrder(t *testing.T) {
	for name, each := range map[string]struct {
		room  string
		place func(*arranged) domain.ConversationMove
		pins  string
	}{
		"below a neighbor": {"two/new", func(a *arranged) domain.ConversationMove {
			return domain.ConversationMove{View: domain.ViewMixed, After: a.rooms["one/#c1"]}
		}, "one/#c1 two/new one/d1 one/#gone two/#c2 two/d2"},
		"above a neighbor in the channels tab": {"one/#new", func(a *arranged) domain.ConversationMove {
			return domain.ConversationMove{View: domain.ViewChannels, Before: a.rooms["two/#c2"]}
		}, "one/#c1 one/d1 one/#gone one/#new two/#c2 two/d2"},
		"first in the DMs tab": {"two/new", func(*arranged) domain.ConversationMove {
			return domain.ConversationMove{View: domain.ViewDirect, Edge: domain.EdgeStart}
		}, "one/#c1 two/new one/d1 one/#gone two/#c2 two/d2"},
		"last in the channels tab": {"one/#new", func(*arranged) domain.ConversationMove {
			return domain.ConversationMove{View: domain.ViewChannels, Edge: domain.EdgeEnd}
		}, "one/#c1 one/d1 one/#gone two/#c2 one/#new two/d2"},
		"last among the rows that a filter shows": {"two/new", func(a *arranged) domain.ConversationMove {
			return domain.ConversationMove{View: domain.ViewMixed, Edge: domain.EdgeEnd, Visible: a.list("one/#c1", "one/d1")}
		}, "one/#c1 one/d1 two/new one/#gone two/#c2 two/d2"},
		"in an empty view above hidden pins": {"two/new", func(*arranged) domain.ConversationMove {
			return domain.ConversationMove{View: domain.ViewMixed, Edge: domain.EdgeEnd, Visible: []domain.BufferID{}}
		}, "two/new one/#c1 one/d1 one/#gone two/#c2 two/d2"},
	} {
		t.Run(name, func(t *testing.T) {
			a := openArranged(t, "one/#c1", "one/d1", "one/#gone", "two/#c2", "two/d2", "one/#new", "two/new")
			a.pin(t, "one/#c1", "one/d1", "one/#gone", "two/#c2", "two/d2")
			a.close(t, "one/#gone", true)
			move := each.place(a)
			move.From, move.To = domain.ListChannels, domain.ListPinned
			if each.room == "two/new" {
				move.From = domain.ListDirect
			}
			a.change(t, each.room, move)
			if got := a.names(a.order(t).Pinned); got != each.pins {
				t.Fatalf("the pins are\n%s, want\n%s", got, each.pins)
			}
		})
	}
}

func TestAFirstPinInAnEmptyTabGoesFirstOfAllPins(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo", "one/#a", "one/#b")
	a.pin(t, "one/amy", "one/bo")
	a.change(t, "one/#b", domain.ConversationMove{From: domain.ListChannels, To: domain.ListPinned, View: domain.ViewChannels, Edge: domain.EdgeEnd})
	a.shows(t, "after a pin in the Channels tab", "one/#b one/amy one/bo", "one/#a", "")
}

func TestAnExplicitPlaceReplacesTheRememberedOne(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo", "one/cat", "two/dee", "two/#x", "two/#y", "two/#z")
	a.pin(t, "one/amy", "one/bo", "one/cat")
	a.restore(t, "one/cat", false)
	a.change(t, "one/cat", domain.ConversationMove{From: domain.ListDirect, To: domain.ListPinned, View: domain.ViewMixed, Before: a.rooms["one/amy"]})
	a.restore(t, "one/cat", false)
	a.restore(t, "one/cat", true)
	a.shows(t, "after placing a pin", "one/cat one/amy one/bo", "two/#x two/#y two/#z", "two/dee")

	a.change(t, "one/amy", domain.ConversationMove{From: domain.ListPinned, To: domain.ListDirect, View: domain.ViewDirect, After: a.rooms["two/dee"]})
	a.restore(t, "one/amy", true)
	a.restore(t, "one/amy", false)
	a.add(t, "one/abe")
	a.shows(t, "after placing an unpin", "one/cat one/bo", "two/#x two/#y two/#z", "two/dee one/amy one/abe")

	a.restore(t, "two/#z", true)
	a.change(t, "two/#z", domain.ConversationMove{From: domain.ListPinned, To: domain.ListChannels, View: domain.ViewNetwork, Network: a.networks["two"], Visible: a.list("two/#y"), Edge: domain.EdgeStart})
	a.shows(t, "after placing a channel under a filter", "one/cat one/bo", "two/#x two/#z two/#y", "two/dee one/amy one/abe")
}

func TestAStaleOrForeignPinChangesNothing(t *testing.T) {
	a := openArranged(t, "one/#a", "one/#b", "one/amy", "one/bo", "two/#x", "two/pat", "two/#gone")
	a.pin(t, "one/#a", "one/amy", "two/#gone")
	a.close(t, "two/#gone", true)
	before := a.order(t)
	pin := func(from domain.ConversationList, change func(*domain.ConversationMove)) domain.ConversationMove {
		move := domain.ConversationMove{From: from, To: domain.ListPinned, View: domain.ViewMixed}
		change(&move)
		return move
	}
	for name, stale := range map[string]struct {
		room string
		move domain.ConversationMove
	}{
		"a pin made elsewhere":       {"one/amy", domain.ConversationMove{From: domain.ListDirect, To: domain.ListPinned, Restore: true}},
		"an unpin made elsewhere":    {"one/bo", domain.ConversationMove{From: domain.ListPinned, To: domain.ListDirect, Restore: true}},
		"the wrong source":           {"one/bo", domain.ConversationMove{From: domain.ListChannels, To: domain.ListPinned, Restore: true}},
		"the wrong destination":      {"one/amy", domain.ConversationMove{From: domain.ListPinned, To: domain.ListChannels, Restore: true}},
		"a closed conversation":      {"two/#gone", domain.ConversationMove{From: domain.ListPinned, To: domain.ListChannels, Restore: true}},
		"a conversation that left":   {"nowhere", domain.ConversationMove{From: domain.ListDirect, To: domain.ListPinned, Restore: true}},
		"another network's channels": {"one/#a", domain.ConversationMove{From: domain.ListPinned, To: domain.ListChannels, View: domain.ViewNetwork, Network: a.networks["two"], Before: a.rooms["two/#x"]}},
		"a neighbor that left":       {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) { m.After = 9999 })},
		"an unpinned neighbor":       {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) { m.After = a.rooms["one/#b"] })},
		"a closed neighbor":          {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) { m.After = a.rooms["two/#gone"] })},
		"itself as the neighbor":     {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) { m.After = a.rooms["one/bo"] })},
		"a neighbor outside the tab": {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) { m.View, m.After = domain.ViewDirect, a.rooms["one/#a"] })},
		"a tab that hides it":        {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) { m.View, m.Edge = domain.ViewChannels, domain.EdgeStart })},
		"a hidden neighbor": {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["one/amy"], a.list("one/#a")
		})},
		"a repeated row": {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["one/amy"], a.list("one/#a", "one/amy", "one/#a")
		})},
		"a foreign row": {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["one/amy"], a.list("one/amy", "two/pat")
		})},
		"its own row": {"one/bo", pin(domain.ListDirect, func(m *domain.ConversationMove) {
			m.After, m.Visible = a.rooms["one/amy"], a.list("one/amy", "one/bo")
		})},
	} {
		if !stale.move.Valid() {
			t.Fatalf("%s is refused before it reaches the list", name)
		}
		if _, err := a.store.MoveConversation(t.Context(), a.rooms[stale.room], stale.move); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s ended with %v", name, err)
		}
		if after := a.order(t); fmt.Sprint(after) != fmt.Sprint(before) {
			t.Fatalf("%s left %+v, want %+v", name, after, before)
		}
	}
	for name, move := range map[string]domain.ConversationMove{
		"a remembered place in one list":    {From: domain.ListDirect, To: domain.ListDirect, Restore: true},
		"a remembered place and a neighbor": {From: domain.ListDirect, To: domain.ListPinned, Restore: true, Before: 1},
		"a remembered place in a view":      {From: domain.ListDirect, To: domain.ListPinned, Restore: true, View: domain.ViewMixed},
		"a remembered place and a filter":   {From: domain.ListDirect, To: domain.ListPinned, Restore: true, Visible: []domain.BufferID{}},
		"a remembered place without a list": {Restore: true},
		"an unknown source":                 {From: "recent", To: domain.ListPinned, Restore: true},
		"an unknown destination":            {From: domain.ListPinned, To: "recent", Restore: true},
		"channels to direct messages":       {From: domain.ListChannels, To: domain.ListDirect, View: domain.ViewDirect, Before: 1},
		"a pin without a place":             {From: domain.ListDirect, To: domain.ListPinned, View: domain.ViewMixed},
		"a pin without a view":              {From: domain.ListDirect, To: domain.ListPinned, Before: 1},
		"an unpin into mixed channels":      {From: domain.ListPinned, To: domain.ListChannels, View: domain.ViewChannels, Before: 1},
	} {
		if move.Valid() {
			t.Errorf("%s is valid", name)
		}
	}
}

func TestOlderPinsKeepWhatTheyDoNotPlace(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo", "one/cat", "two/dee", "one/#a")
	a.pin(t, "one/#a", "two/dee")
	a.move(t, "one/cat", domain.ListDirect, "one/amy")
	a.legacy(t, "one/amy", true, "one/amy")
	a.shows(t, "after an older pin", "one/amy one/#a two/dee", "", "one/cat one/bo")
	a.restore(t, "one/amy", false)
	a.shows(t, "after a newer unpin", "one/#a two/dee", "", "one/cat one/amy one/bo")
	a.legacy(t, "two/dee", false, "two/dee")
	a.shows(t, "after an older unpin", "one/#a", "", "two/dee one/cat one/amy one/bo")
	a.restore(t, "two/dee", true)
	a.restore(t, "one/amy", true)
	a.shows(t, "after newer pins", "one/amy one/#a two/dee", "", "one/cat one/bo")
}

func TestSortingNewArrivalsUpdatesOlderClients(t *testing.T) {
	a := openArranged(t, "one/amy", "one/bo")
	a.change(t, "one/bo", domain.ConversationMove{From: domain.ListDirect, To: domain.ListDirect, View: domain.ViewDirect, Edge: domain.EdgeStart})
	a.add(t, "two/zed")
	a.add(t, "two/abe")
	a.shows(t, "after two arrivals", "", "", "one/bo one/amy two/zed two/abe")
	before := a.older(t)
	if got, want := before.sequence(), "map[false:[1/bo 1/amy 2/zed 2/abe]]"; got != want {
		t.Errorf("an older client shows %s, want %s", got, want)
	}
	saved, err := a.store.ResetConversations(t.Context(), domain.ConversationReset{List: domain.ListDirect})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := a.groups(saved), []string{"false one/amy one/bo", "false two/abe two/zed"}; !slices.Equal(got, want) {
		t.Errorf("the reset sent %q, want %q", got, want)
	}
	if got, want := before.hear(saved.Groups).sequence(), a.older(t).sequence(); got != want {
		t.Errorf("after the reset an older client shows %s, want %s", got, want)
	}
	a.positions(t, "after the reset", map[string]int{"one/amy": 0, "one/bo": 0, "two/abe": 0, "two/zed": 0})
}
