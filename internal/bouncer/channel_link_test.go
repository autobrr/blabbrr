package bouncer

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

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
