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
}

type spot struct {
	pinned                     bool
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
	rows, err := db.QueryContext(ctx, `SELECT id, network_id, kind, closed, pinned, ordinary_rank, pinned_rank, position FROM buffers
		WHERE kind != 'server' AND NOT deleting ORDER BY `+lowerFunction+`(name), id`)
	if err != nil {
		return nil, fmt.Errorf("read the conversation order: %w", err)
	}
	rooms, err := collect(rows, func(rows *sql.Rows) (*placedRoom, error) {
		var room placedRoom
		err := rows.Scan(&room.id, &room.network, &room.kind, &room.closed, &room.pinned, &room.ordinary, &room.amongPins, &room.group)
		room.saved = room.spot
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

func (p placements) sort(list domain.ConversationList) {
	if !slices.ContainsFunc(p, func(room *placedRoom) bool { return *room.rank(list) > 0 }) {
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
		rank := room.rank(of.list)
		if *rank == 0 && room.list() != of {
			continue
		}
		place++
		*rank = place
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

func (r *Reader) ConversationOrder(ctx context.Context) (domain.ConversationsOrdered, error) {
	rooms, err := loadPlacements(ctx, r.db)
	return rooms.order(), err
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
		moving.pinned = order.Pinned
		sequence := rooms.sequence(moving.list())
		sequence = slices.DeleteFunc(sequence, func(room *placedRoom) bool { return room == moving })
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
		slices.Insert(sequence, at, moving).saveSequence(moving.list())
		return nil
	}, id)
}

func (s *Store) MoveConversation(ctx context.Context, id domain.BufferID, move domain.ConversationMove) (Arrangement, error) {
	return s.arrange(ctx, func(rooms placements) error {
		moving := rooms.find(id)
		if moving == nil || moving.list().list != move.From {
			return ErrNotFound
		}
		shown := make(map[domain.BufferID]bool, len(move.Visible))
		for _, each := range move.Visible {
			shown[each] = true
		}
		sequence := rooms.sequence(moving.list())
		var current []domain.BufferID
		for _, room := range sequence {
			if !room.closed && room.list() == moving.list() && move.Shows(room.network, room.kind) && (move.Visible == nil || shown[room.id]) {
				current = append(current, room.id)
			}
		}
		if move.Visible != nil && len(current) != len(move.Visible) {
			return ErrNotFound
		}
		target := cmp.Or(move.Before, move.After)
		if !slices.Contains(current, id) || target == id || (target != 0 && !slices.Contains(current, target)) {
			return ErrNotFound
		}
		next := slices.DeleteFunc(slices.Clone(current), func(each domain.BufferID) bool { return each == id })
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
		next = slices.Insert(next, at, id)
		if slices.Equal(next, current) {
			return nil
		}
		sequence.permute(next)
		sequence.saveSequence(moving.list())
		return nil
	}, id)
}

func (s *Store) ResetConversations(ctx context.Context, reset domain.ConversationReset) (Arrangement, error) {
	return s.arrange(ctx, func(rooms placements) error {
		found := false
		for _, room := range rooms {
			if room.ordinaryList() == (listed{list: reset.List, network: reset.Network}) {
				room.ordinary = 0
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
	if err := change(rooms); err != nil {
		return Arrangement{}, err
	}
	groups := rooms.regroup(moved)
	for _, room := range rooms {
		if room.spot == room.saved {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE buffers SET pinned = ?, ordinary_rank = ?, pinned_rank = ?, position = ? WHERE id = ?`,
			room.pinned, room.ordinary, room.amongPins, room.group, room.id); err != nil {
			return Arrangement{}, fmt.Errorf("place conversation %d: %w", room.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Arrangement{}, fmt.Errorf("commit conversation order: %w", err)
	}
	return Arrangement{Order: rooms.order(), Groups: groups}, nil
}

func (p placements) regroup(moved domain.BufferID) []domain.BuffersOrdered {
	members := map[peers]placements{}
	var keys []peers
	for _, room := range p {
		if _, known := members[room.peers()]; !known {
			keys = append(keys, room.peers())
		}
		members[room.peers()] = append(members[room.peers()], room)
	}
	var groups []domain.BuffersOrdered
	for _, key := range keys {
		rooms := members[key]
		rooms.sort(rooms[0].list().list)
		group := domain.BuffersOrdered{Pinned: key.pinned}
		var changed, open bool
		for index, room := range rooms {
			room.group = 0
			if *room.rank(room.list().list) > 0 {
				room.group = index + 1
			}
			changed = changed || room.id == moved || room.group != room.saved.group || room.pinned != room.saved.pinned
			open = open || !room.closed
			group.Buffers = append(group.Buffers, room.id)
		}
		if changed && open {
			groups = append(groups, group)
		}
	}
	return groups
}
