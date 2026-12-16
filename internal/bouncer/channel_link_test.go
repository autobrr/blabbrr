package bouncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestChannelLinkRetriesAFullRoomAndSkipsAJoinedRoom(t *testing.T) {
	var joins atomic.Int32
	started := startChatOn(t, simnet.Options{Received: func(line string) {
		if strings.HasPrefix(line, "JOIN ") {
			joins.Add(1)
		}
	}})
	started.waitFor(t, "own JOIN", ownLine(domain.KindJoin, started.lounge))
	started.server.Join("visitor", "#lounge")
	started.server.Mode("ChanServ", "#lounge", "+o", "reader")
	started.waitFor(t, "operator status", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Kind == domain.KindMode && strings.Contains(line.Message.Text, "+o reader")
	})
	started.command(t, started.lounge, "/mode +l 1")
	started.server.Part("reader", "#lounge", "")
	started.waitFor(t, "own PART", ownLine(domain.KindPart, started.lounge))
	follow := func(tag string) (Sent, error) {
		return started.bouncer.Send(t.Context(), SendRequest{Buffer: started.status, Text: "/join #LOUNGE", ClientTag: tag, Follow: true})
	}
	denied, err := follow("full")
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "Cannot join channel (+l)") || denied.Opened != 0 {
		t.Fatalf("full room opened %d with error %v", denied.Opened, err)
	}
	started.server.Part("visitor", "#lounge", "")
	for _, tag := range []string{"retry", "already-joined"} {
		sent, err := follow(tag)
		if err != nil || sent.Opened != started.lounge {
			t.Fatalf("%s opened %d with error %v", tag, sent.Opened, err)
		}
	}
	started.command(t, started.status, "/join another")
	started.waitFor(t, "next join", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Self && line.Message.Kind == domain.KindJoin && line.Message.Buffer != started.lounge
	})
	if got := joins.Load(); got != 4 {
		t.Fatalf("got %d JOINs, want initial, refused, retry and next", got)
	}
}

func TestChannelLinkUsesServerBufferIdentity(t *testing.T) {
	started := startChat(t)
	for _, tc := range []struct{ first, second, link string }{
		{"#ος", "#οσ", "#ΟΣ"},
		{"#i̇", "#i", "#İ"},
		{"#other", "#Help[EU]", "#help{eu}"},
	} {
		started.command(t, started.status, "/join "+tc.first)
		want := started.command(t, started.status, "/join "+tc.second).Opened
		started.waitFor(t, "own join", ownLine(domain.KindJoin, want))
		sent, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "/join " + tc.link, ClientTag: "link-" + tc.link[1:], Follow: true})
		if err != nil || sent.Opened != want {
			t.Fatalf("%s opened %d, want %d: %v", tc.link, sent.Opened, want, err)
		}
	}
}

func TestTypedJoinAndPartRespectServerCaseMapping(t *testing.T) {
	var sent atomic.Int32
	c := startChatOn(t, simnet.Options{CaseMapping: "ascii", Received: func(line string) {
		if strings.HasPrefix(line, "PART #") || strings.HasPrefix(line, "JOIN #") {
			sent.Add(1)
		}
	}})
	c.waitFor(t, "own JOIN", ownLine(domain.KindJoin, c.lounge))
	c.command(t, c.status, "/join #[room] original")
	room := c.bufferNamed(t, "#[room]")
	c.waitFor(t, "own JOIN", ownLine(domain.KindJoin, room.ID))
	before := sent.Load()
	for _, line := range []string{"/join #{room} other", "/part #{room}"} {
		if _, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: c.status, Text: line, ClientTag: line[:5]}); !errors.Is(err, ErrRefused) {
			t.Errorf("conflicting channel alias returned %v", err)
		}
	}
	networks, err := c.bouncer.store.Networks(t.Context())
	if err != nil || sent.Load() != before || networks[0].Config.Secrets.ChannelKeys["#[room]"] != "original" {
		t.Fatalf("a conflicting command changed the channel or its key: %v", err)
	}
}

func TestChannelLinkPreservesTheKeyOfAMixedCaseJoin(t *testing.T) {
	c := startChat(t)
	c.waitFor(t, "own JOIN", ownLine(domain.KindJoin, c.lounge))
	c.command(t, c.status, "/join #LOUNGE disposable")
	sent, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: c.status, Text: "/join #Lounge", Follow: true, ClientTag: "follow"})
	if err != nil || sent.Opened != c.lounge {
		t.Fatalf("link opened %d, want %d: %v", sent.Opened, c.lounge, err)
	}
	savedKeys := func() map[string]string {
		t.Helper()
		networks, err := c.bouncer.store.Networks(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return networks[0].Config.Secrets.ChannelKeys
	}
	if keys := savedKeys(); len(keys) != 1 || keys["#lounge"] != "disposable" {
		t.Fatal("following the link did not preserve the key under the saved channel name")
	}
	c.command(t, c.status, "/part #LOUNGE")
	if len(savedKeys()) != 0 {
		t.Fatal("leaving the channel kept its key")
	}
}

func TestChannelLinkReopensAfterRawJoin(t *testing.T) {
	var joins atomic.Int32
	c := startChatOn(t, simnet.Options{Received: func(line string) {
		if strings.HasPrefix(line, "JOIN ") {
			joins.Add(1)
		}
	}})
	c.command(t, c.lounge, "/part #lounge")
	c.waitFor(t, "own PART", ownLine(domain.KindPart, c.lounge))
	c.command(t, c.status, "/quote JOIN #lounge")
	c.waitFor(t, "raw JOIN", ownLine(domain.KindJoin, c.lounge))
	sent, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: c.status, Text: "/join #lounge", ClientTag: "follow", Follow: true})
	if err != nil || sent.Opened != c.lounge || c.bufferNamed(t, "#lounge").Closed || !slices.Contains(c.savedChannels(t), "#lounge") {
		t.Fatalf("opened %d with error %v, closed=%v, channels=%v", sent.Opened, err, c.bufferNamed(t, "#lounge").Closed, c.savedChannels(t))
	}
	c.waitFor(t, "reopened buffer", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == c.lounge && !changed.Buffer.Closed
	})
	if got := joins.Load(); got != 2 {
		t.Fatalf("got %d joins, want initial and raw", got)
	}
}

func TestChannelLinkRejectsConfirmationFromBeforeReconnect(t *testing.T) {
	c := startChat(t)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	id := c.bufferNamed(t, "#lounge").Network
	session, err := c.bouncer.sessionOf(id)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	if err := c.bouncer.enqueue(ctx, func(context.Context) {
		select {
		case <-release:
		case <-ctx.Done():
		}
	}); err != nil {
		t.Fatal(err)
	}
	var following errgroup.Group
	following.Go(func() error {
		_, err := c.bouncer.joinChannel(ctx, id, "#late", "", true)
		return err
	})
	wait := func(joined bool) {
		t.Helper()
		for (len(session.Members("#late")) > 0) != joined || len(session.Members("#lounge")) == 0 {
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for #late joined=%v: %v", joined, ctx.Err())
			case <-time.After(time.Millisecond):
			}
		}
	}
	wait(true)
	c.server.DropConnections()
	wait(false)
	close(release)
	if err := following.Wait(); !errors.Is(err, ErrOffline) || slices.Contains(c.savedChannels(t), "#late") {
		t.Fatalf("stale follow returned %v, channels=%v", err, c.savedChannels(t))
	}
}
