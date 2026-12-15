package history

import (
	"errors"
	"reflect"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestEventLogging(t *testing.T) {
	ctx := t.Context()
	rooms := openRooms(t)
	current := func() Logging {
		t.Helper()
		got, err := rooms.reader.Storage(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got.Revision != 0 {
			t.Fatal("logging changed retention")
		}
		return got.Logging
	}
	room, err := rooms.reader.Buffer(ctx, rooms.lounge)
	if err != nil {
		t.Fatal(err)
	}
	net := room.Network
	save := func(change LoggingChange) Logging {
		t.Helper()
		change.Revision = current().Revision
		updated, err := rooms.store.SetLogging(ctx, change)
		if err != nil {
			t.Fatal(err)
		}
		if updated.Revision != change.Revision+1 || !reflect.DeepEqual(updated, current()) {
			t.Fatal(updated)
		}
		return updated
	}
	if p := current(); p.Revision != 0 || p.Skips(net, room.ID, domain.KindJoin) {
		t.Fatal(p)
	}
	all := save(LoggingChange{Rule: EventRule{"join": "skip", "quit": "skip", "mode": "skip"}})
	if !all.Skips(net, room.ID, domain.KindJoin) || all.Skips(net, room.ID, domain.KindTopic) {
		t.Fatal(all)
	}
	save(LoggingChange{Network: net, Rule: EventRule{"join": "save", "part": "skip"}})
	p := save(LoggingChange{Buffer: room.ID, Rule: EventRule{"mode": "save", "quit": "save", "join": "skip"}})
	for _, check := range []struct {
		id   domain.BufferID
		kind domain.MessageKind
		skip bool
	}{
		{room.ID, "join", true}, {room.ID, "quit", false}, {room.ID, "part", true}, {room.ID, "mode", false},
		{rooms.help, "join", false}, {rooms.help, "quit", true}, {rooms.help, "part", true}, {rooms.help, "mode", true},
		{room.ID, "message", false}, {room.ID, "notice", false}, {room.ID, "action", false}, {room.ID, "error", false},
	} {
		if p.Skips(net, check.id, check.kind) != check.skip {
			t.Fatal(check, p)
		}
	}
	for _, change := range []LoggingChange{
		{Rule: EventRule{"message": "skip"}}, {Rule: EventRule{"error": "skip"}}, {Rule: EventRule{"quit": "inherit"}},
		{Network: -1, Rule: EventRule{}}, {Network: net, Buffer: room.ID, Rule: EventRule{}}, {Buffer: room.ID},
	} {
		change.Revision = p.Revision
		if _, err := rooms.store.SetLogging(ctx, change); !errors.Is(err, ErrLogging) {
			t.Fatal(change, err)
		}
	}
	if _, err := rooms.store.SetLogging(ctx, LoggingChange{Buffer: 9981, Rule: EventRule{}, Revision: p.Revision}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := rooms.store.SetLogging(ctx, LoggingChange{Revision: 0, Rule: EventRule{}}); !errors.Is(err, ErrStaleLogging) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current(), p) {
		t.Fatal("invalid changes must roll back")
	}
	reset := save(LoggingChange{Buffer: room.ID, Rule: EventRule{}})
	if len(reset.Rooms) != 0 || reset.Skips(net, room.ID, domain.KindJoin) || !reset.Skips(net, room.ID, domain.KindMode) {
		t.Fatal(reset)
	}
}
