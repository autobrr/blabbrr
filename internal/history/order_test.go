package history

import (
	"context"
	"errors"
	"fmt"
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
		DELETE FROM migrations WHERE script = '042_mixed_pins.sql'`)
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
	order, err := a.reader.ConversationOrder(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return order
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
