package bouncer

import (
	"errors"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestTemporaryMuteExpiresWithoutChangingANetworkMute(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	chat := started.bouncer
	if _, err := chat.MuteBuffer(ctx, started.lounge, true, -1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative duration accepted: %v", err)
	}
	before := time.Now().Add(15 * time.Minute)
	room, err := chat.MuteBuffer(ctx, started.lounge, true, 15)
	if err != nil || !room.Muted || int64(room.MutedUntil) < before.UnixMilli() || int64(room.MutedUntil) > time.Now().Add(15*time.Minute).UnixMilli() {
		t.Fatalf("wrong mute expiry: %+v (%v)", room, err)
	}
	if _, err := chat.MuteNetwork(ctx, room.Network, true); err != nil {
		t.Fatal(err)
	}
	past := domain.UnixMilli(time.Now().Add(-time.Minute).UnixMilli())
	muted, err := chat.store.MuteBuffer(ctx, started.lounge, false, past)
	if err != nil || !muted.Muted {
		t.Fatalf("expired timer overrode network: %+v (%v)", muted, err)
	}
	if _, err := chat.MuteNetwork(ctx, room.Network, false); err != nil {
		t.Fatal(err)
	}
	expired, err := started.reader.Buffer(ctx, started.lounge)
	if err != nil || expired.Muted {
		t.Fatalf("expired timer still mutes the room: %+v (%v)", expired, err)
	}
	if _, err := chat.MuteBuffer(ctx, started.lounge, true, 60); err != nil {
		t.Fatal(err)
	}
	resumed, err := chat.MuteBuffer(ctx, started.lounge, false, 0)
	if err != nil || resumed.Muted || resumed.MutedUntil != 0 {
		t.Fatalf("early unmute: %+v (%v)", resumed, err)
	}
}

func TestMutingANetworkSilencesItsChannelsTellsEveryWindowAndOutlivesARestart(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	snapshot, err := started.bouncer.Snapshot(ctx)
	if err != nil || len(snapshot.Networks) != 1 {
		t.Fatalf("the snapshot has the network, got %+v (%v)", snapshot.Networks, err)
	}
	network := snapshot.Networks[0].ID

	muted, err := started.bouncer.MuteNetwork(ctx, network, true)
	if err != nil || !muted.Network.Muted || len(muted.Buffers) != 2 {
		t.Fatalf("muting the network gave %+v (%v), want it muted with its two buffers", muted, err)
	}
	for _, buffer := range muted.Buffers {
		if !buffer.Muted {
			t.Errorf("%s stays loud in a muted network", buffer.Name)
		}
	}
	started.waitFor(t, "other windows to hear the network is muted", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Muted
	})
	started.waitFor(t, "other windows to hear the channel is muted", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == started.lounge && changed.Buffer.Muted
	})

	reopened := restart(t, started)
	again, watching, err := reopened.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watching.Close)
	status := domain.NetworkStatus{}
	if len(again.Networks) == 1 {
		status = again.Networks[0]
	} else {
		status = chat{events: watching}.waitFor(t, "the network to start again", func(event domain.Event) bool {
			_, ok := event.(domain.NetworkChanged)
			return ok
		}).(domain.NetworkChanged).Status
	}
	if !status.Muted {
		t.Fatalf("after a restart the network reads %+v, want it still muted", status)
	}

	quiet, err := reopened.MuteBuffer(ctx, started.lounge, true, 0)
	if err != nil || !quiet.Muted {
		t.Fatalf("muting the channel gave %+v (%v)", quiet, err)
	}
	loud, err := reopened.MuteNetwork(ctx, network, false)
	if err != nil || loud.Network.Muted {
		t.Fatalf("unmuting the network gave %+v (%v)", loud, err)
	}
	for _, buffer := range loud.Buffers {
		if want := buffer.ID == started.lounge; buffer.Muted != want {
			t.Errorf("after the network is unmuted %s reads muted=%v, want %v: a channel keeps its own mute", buffer.Name, buffer.Muted, want)
		}
	}

	if _, err := reopened.MuteNetwork(ctx, network+100, true); !errors.Is(err, ErrInvalid) {
		t.Errorf("muting a network that does not exist gave %v, want invalid", err)
	}
}
