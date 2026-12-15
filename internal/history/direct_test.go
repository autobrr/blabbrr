package history

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestDirectConnectionAndChannelChangesRollBackTogether(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	networks, err := r.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old := networks[0]
	if _, err := r.store.SetBufferClosed(ctx, r.help, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER stop_join BEFORE INSERT ON buffers WHEN new.name='#rejected' BEGIN SELECT RAISE(ABORT,'disk error fixture'); END`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.NetworkID{old.ID, 0} {
		config := old.Config
		if id == 0 {
			config.Name = "new"
		}
		config.Address = "irc.direct.test:6697"
		config.Channels = []domain.ChannelConfig{{Name: "#help"}, {Name: "#created"}, {Name: "#rejected"}}
		if _, _, err := r.store.SaveDirect(ctx, id, config); err == nil {
			t.Fatal("the failing write succeeded")
		}
		got, err := r.store.Networks(ctx)
		if err != nil || len(got) != 1 || got[0].ID != old.ID || got[0].Config.Address != old.Config.Address {
			t.Fatalf("binding changed: %v", err)
		}
		rooms, err := r.reader.Buffers(ctx)
		if err != nil || len(rooms) != 2 {
			t.Fatalf("new conversation survived rollback: %v", err)
		}
		room, err := r.reader.Buffer(ctx, r.help)
		if err != nil || !room.Closed {
			t.Fatalf("reopened chat despite rollback %v", err)
		}
	}
}
