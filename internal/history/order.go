package history

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type Arrangement struct {
	Order  domain.ConversationsOrdered
	Groups []domain.BuffersOrdered
	States []domain.ConversationState
}

type spot struct {
	pinned, ordinaryUnknown    bool
	ordinary, amongPins, group int
}

type placedRoom struct {
	id      domain.BufferID
	network domain.NetworkID
	kind    domain.BufferKind
	closed  bool
	saved   spot
	spot
}

type listed struct {
	list    domain.ConversationList
	network domain.NetworkID
}

type peers struct {
	network domain.NetworkID
	kind    domain.BufferKind
	pinned  bool
}

func (r *placedRoom) ordinaryList() listed {
	if r.kind == domain.BufferQuery {
		return listed{list: domain.ListDirect}
	}
	return listed{list: domain.ListChannels, network: r.network}
}

func (r *placedRoom) list() listed {
	if r.pinned {
		return listed{list: domain.ListPinned}
	}
	return r.ordinaryList()
}

func (r *placedRoom) peers() peers { return peers{r.network, r.kind, r.pinned} }

func (r *placedRoom) rank(list domain.ConversationList) *int {
	if list == domain.ListPinned {
		return &r.amongPins
	}
	return &r.ordinary
}

type placements []*placedRoom

func loadPlacements(ctx context.Context, db queryer) (placements, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, network_id, kind, closed, pinned, ordinary_unknown, ordinary_rank, pinned_rank, position FROM buffers
		WHERE kind != 'server' AND NOT deleting ORDER BY `+lowerFunction+`(name), id`)
	if err != nil {
		return nil, fmt.Errorf("read the conversation order: %w", err)
	}
	rooms, err := collect(rows, func(rows *sql.Rows) (*placedRoom, error) {
		var room placedRoom
		err := rows.Scan(&room.id, &room.network, &room.kind, &room.closed, &room.pinned, &room.ordinaryUnknown, &room.ordinary, &room.amongPins, &room.group)
		room.saved = room.spot
		room.ordinaryUnknown = room.ordinaryUnknown && room.pinned && room.ordinary == 0
		return &room, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the conversation order: %w", err)
	}
	return rooms, nil
}

func (p placements) find(id domain.BufferID) *placedRoom {
	if index := slices.IndexFunc(p, func(room *placedRoom) bool { return room.id == id }); index >= 0 {
		return p[index]
	}
	return nil
}

func (p placements) arranged(list domain.ConversationList) bool {
	return slices.ContainsFunc(p, func(room *placedRoom) bool { return *room.rank(list) > 0 })
}

func (p placements) sort(list domain.ConversationList) {
	if !p.arranged(list) {
		return
	}
	last := func(room *placedRoom) int { return cmp.Or(*room.rank(list), math.MaxInt) }
	slices.SortFunc(p, func(left, right *placedRoom) int {
		return cmp.Or(cmp.Compare(last(left), last(right)), cmp.Compare(left.id, right.id))
	})
}

func (p placements) sequence(of listed) placements {
	var rooms placements
	for _, room := range p {
		if of.list == domain.ListPinned && (room.pinned || room.amongPins > 0) || room.ordinaryList() == of {
			rooms = append(rooms, room)
		}
	}
	rooms.sort(of.list)
	return rooms
}

func (p placements) saveSequence(of listed) {
	place := 0
	for _, room := range p {
		if room.ordinaryUnknown && of.list != domain.ListPinned {
			continue
		}
		place++
		*room.rank(of.list) = place
	}
}

func (p placements) order() domain.ConversationsOrdered {
	idsIn := func(of listed) []domain.BufferID {
		ids := []domain.BufferID{}
		for _, room := range p.sequence(of) {
			if room.list() == of {
				ids = append(ids, room.id)
			}
		}
		return ids
	}
	order := domain.ConversationsOrdered{
		Pinned: idsIn(listed{list: domain.ListPinned}), Channels: []domain.BufferID{}, Direct: idsIn(listed{list: domain.ListDirect}),
	}
	seen := map[domain.NetworkID]bool{}
	for _, room := range p {
		if room.kind == domain.BufferChannel && !seen[room.network] {
			seen[room.network] = true
			order.Channels = append(order.Channels, idsIn(room.ordinaryList())...)
		}
	}
	return order
}

func (p placements) permute(order []domain.BufferID) {
	next := 0
	rooms := make(placements, len(order))
	for index, id := range order {
		rooms[index] = p.find(id)
	}
	for index, room := range p {
		if slices.Contains(order, room.id) {
			p[index] = rooms[next]
			next++
		}
	}
}

func (r *Reader) Arrangement(ctx context.Context) (Arrangement, error) {
	rooms, err := loadPlacements(ctx, r.db)
	if err != nil {
		return Arrangement{}, err
	}
	saved := Arrangement{Order: rooms.order()}
	for _, group := range rooms.groups() {
		saved.Groups = append(saved.Groups, group.legacy())
	}
	return saved, nil
}

func (a Arrangement) Place(rooms []domain.Buffer) {
	places := map[domain.BufferID]int{}
	for _, group := range a.Groups {
		for index, id := range group.Buffers {
			places[id] = index + 1
		}
	}
	for index := range rooms {
		rooms[index].Position = places[rooms[index].ID]
	}
}

func (s *Store) OrderBuffers(ctx context.Context, id domain.BufferID, order domain.BuffersOrdered) (Arrangement, error) {
	return s.arrange(ctx, func(rooms placements) error {
		moving := rooms.find(id)
		if moving == nil || moving.closed || !slices.Contains(order.Buffers, id) {
			return ErrNotFound
		}
		seen := make(map[domain.BufferID]bool, len(order.Buffers))
		for _, each := range order.Buffers {
			room := rooms.find(each)
			if seen[each] || room == nil || room.closed || room.network != moving.network || room.kind != moving.kind ||
				(room != moving && room.pinned != order.Pinned) {
				return ErrNotFound
			}
			seen[each] = true
		}
		if moving.pinned == order.Pinned {
			sequence := rooms.sequence(moving.list())
			sequence.permute(order.Buffers)
			sequence.saveSequence(moving.list())
			return nil
		}
		destination := moving.changePin()
		sequence := rooms.sequence(destination).without(moving)
		rank := slices.Index(order.Buffers, id)
		others := slices.Concat(order.Buffers[:rank], order.Buffers[rank+1:])
		sequence.permute(others)
		at := 0
		switch {
		case rank > 0:
			at = slices.Index(sequence, rooms.find(others[rank-1])) + 1
		case len(others) > 0:
			at = slices.Index(sequence, rooms.find(others[0]))
		}
		slices.Insert(sequence, at, moving).saveSequence(destination)
		return nil
	}, id)
}

func (p placements) without(moving *placedRoom) placements {
	return slices.DeleteFunc(p, func(room *placedRoom) bool { return room == moving })
}

func (r *placedRoom) changePin() listed {
	r.pinned, r.ordinaryUnknown = !r.pinned, false
	return r.list()
}

func (p placements) shown(of listed, move domain.ConversationMove) ([]domain.BufferID, bool) {
	visible := make(map[domain.BufferID]bool, len(move.Visible))
	for _, id := range move.Visible {
		visible[id] = true
	}
	var current []domain.BufferID
	for _, room := range p {
		if !room.closed && room.list() == of && move.Shows(room.network, room.kind) && (move.Visible == nil || visible[room.id]) {
			current = append(current, room.id)
		}
	}
	return current, move.Visible == nil || len(current) == len(move.Visible)
}

func (s *Store) MoveConversation(ctx context.Context, id domain.BufferID, move domain.ConversationMove) (Arrangement, error) {
	return s.arrange(ctx, func(rooms placements) error {
		moving := rooms.find(id)
		switch {
		case moving == nil || moving.closed || moving.list().list != move.From:
			return ErrNotFound
		case move.Restore:
			return rooms.restore(moving, move.To)
		case move.From != move.To:
			return rooms.insert(moving, move)
		}
		return rooms.shift(moving, move)
	}, id)
}

func (p placements) restore(moving *placedRoom, to domain.ConversationList) error {
	unknown := moving.ordinaryUnknown
	destination := moving.changePin()
	if destination.list != to {
		return ErrNotFound
	}
	sequence := p.sequence(destination).without(moving)
	switch {
	case moving.pinned && moving.amongPins == 0:
		slices.Insert(sequence, 0, moving).saveSequence(destination)
	case !moving.pinned && unknown && sequence.arranged(to):
		append(sequence, moving).saveSequence(destination)
	}
	return nil
}

func (p placements) insert(moving *placedRoom, move domain.ConversationMove) error {
	destination := moving.changePin()
	sequence := p.sequence(destination).without(moving)
	peers, current := sequence.shown(destination, move)
	if destination.list != move.To || !current || !move.Shows(moving.network, moving.kind) {
		return ErrNotFound
	}
	target := cmp.Or(move.Before, move.After)
	below := move.After != 0 || move.Edge == domain.EdgeEnd
	at := 0
	switch {
	case target != 0 && !slices.Contains(peers, target):
		return ErrNotFound
	case target == 0 && len(peers) > 0:
		target = peers[0]
		if below {
			target = peers[len(peers)-1]
		}
	case target == 0 && below && !moving.pinned:
		at = len(sequence)
	}
	if target != 0 {
		at = slices.Index(sequence, p.find(target))
		if below {
			at++
		}
	}
	slices.Insert(sequence, at, moving).saveSequence(destination)
	return nil
}

func (p placements) shift(moving *placedRoom, move domain.ConversationMove) error {
	sequence := p.sequence(moving.list())
	peers, current := sequence.shown(moving.list(), move)
	target := cmp.Or(move.Before, move.After)
	if !current || !slices.Contains(peers, moving.id) || target == moving.id || (target != 0 && !slices.Contains(peers, target)) {
		return ErrNotFound
	}
	next := slices.DeleteFunc(slices.Clone(peers), func(each domain.BufferID) bool { return each == moving.id })
	at := 0
	switch {
	case move.Edge == domain.EdgeEnd:
		at = len(next)
	case target != 0:
		at = slices.Index(next, target)
		if move.After != 0 {
			at++
		}
	}
	next = slices.Insert(next, at, moving.id)
	if slices.Equal(next, peers) {
		return nil
	}
	sequence.permute(next)
	sequence.saveSequence(moving.list())
	return nil
}

func (s *Store) ResetConversations(ctx context.Context, reset domain.ConversationReset) (Arrangement, error) {
	return s.arrange(ctx, func(rooms placements) error {
		found := false
		for _, room := range rooms {
			if room.ordinaryList() == (listed{list: reset.List, network: reset.Network}) {
				room.ordinary, room.ordinaryUnknown = 0, false
				found = true
			}
		}
		if !found {
			return ErrNotFound
		}
		return nil
	}, 0)
}

func (s *Store) arrange(ctx context.Context, change func(placements) error, moved domain.BufferID) (Arrangement, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Arrangement{}, fmt.Errorf("begin conversation order: %w", err)
	}
	defer rollback(tx)
	rooms, err := loadPlacements(ctx, tx)
	if err != nil {
		return Arrangement{}, err
	}
	before := rooms.groups()
	if err := change(rooms); err != nil {
		return Arrangement{}, err
	}
	groups := rooms.regroup(before, moved)
	var states []domain.ConversationState
	for _, room := range rooms {
		if room.spot == room.saved {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE buffers SET pinned = ?, ordinary_unknown = ?, ordinary_rank = ?, pinned_rank = ?, position = ? WHERE id = ?`,
			room.pinned, room.ordinaryUnknown, room.ordinary, room.amongPins, room.group, room.id); err != nil {
			return Arrangement{}, fmt.Errorf("place conversation %d: %w", room.id, err)
		}
		if room.pinned != room.saved.pinned {
			changed := domain.ConversationState{ID: room.id}
			if err := tx.QueryRowContext(ctx, `SELECT state_version FROM buffers WHERE id = ?`, room.id).Scan(&changed.StateVersion); err != nil {
				return Arrangement{}, fmt.Errorf("read the state of conversation %d: %w", room.id, err)
			}
			states = append(states, changed)
		}
	}
	if err := tx.Commit(); err != nil {
		return Arrangement{}, fmt.Errorf("commit conversation order: %w", err)
	}
	return Arrangement{Order: rooms.order(), Groups: groups, States: states}, nil
}

func (p placements) groups() []placements {
	rooms := make(map[domain.BufferID]*placedRoom, len(p))
	for _, room := range p {
		rooms[room.id] = room
	}
	order := p.order()
	places := map[peers]int{}
	var groups []placements
	for _, id := range slices.Concat(order.Pinned, order.Channels, order.Direct) {
		room := rooms[id]
		place, known := places[room.peers()]
		if !known {
			place = len(groups)
			places[room.peers()] = place
			groups = append(groups, nil)
		}
		groups[place] = append(groups[place], room)
	}
	return groups
}

func (p placements) legacy() domain.BuffersOrdered {
	group := domain.BuffersOrdered{Buffers: make([]domain.BufferID, len(p)), Pinned: p[0].pinned}
	for index, room := range p {
		group.Buffers[index] = room.id
	}
	return group
}

func (p placements) regroup(before []placements, moved domain.BufferID) []domain.BuffersOrdered {
	var changed []domain.BuffersOrdered
	for _, group := range p.groups() {
		affected := !slices.ContainsFunc(before, func(old placements) bool { return slices.Equal(old, group) })
		open := false
		for index, room := range group {
			room.group = 0
			if *room.rank(room.list().list) > 0 {
				room.group = index + 1
			}
			affected = affected || room.id == moved || room.group != room.saved.group
			open = open || !room.closed
		}
		if affected && open {
			changed = append(changed, group.legacy())
		}
	}
	return changed
}
