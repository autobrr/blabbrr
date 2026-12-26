package bouncer

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const cannotReply = "bouncer: invalid request: You can’t reply because soju didn’t save who could read this message. You can still write a new message."

func refusesToAnswer(t *testing.T, b *Bouncer, message domain.Message) {
	t.Helper()
	if !message.AudienceUnknown {
		t.Errorf("%q has a known audience", message.Text)
	}
	for _, mode := range []QuoteMode{"", QuoteAuto, QuoteAlways, QuoteNever} {
		if plan, err := b.PlanReply(t.Context(), message.ID, mode); !errors.Is(err, ErrInvalid) || err.Error() != cannotReply {
			t.Errorf("a reply to %q with the quote mode %q plans %+v, %v", message.Text, mode, plan, err)
		}
		for _, text := range []string{"refused", "/me refused"} {
			sent, err := b.Send(t.Context(), SendRequest{Buffer: message.Buffer, Text: text, ClientTag: "refused", ReplyTo: message.ID, Quote: mode})
			if !errors.Is(err, ErrInvalid) || err.Error() != cannotReply || len(sent.Messages) != 0 {
				t.Errorf("a reply to %q with the quote mode %q sent %+v, %v", message.Text, mode, sent, err)
			}
		}
	}
}

func refusesReplies(t *testing.T, b *Bouncer, heard <-chan simnet.Heard, message domain.Message) {
	t.Helper()
	refusesToAnswer(t, b, message)
	if _, err := b.Send(t.Context(), SendRequest{Buffer: message.Buffer, Text: "a new message", ClientTag: "after-" + strconv.FormatInt(int64(message.ID), 10)}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-heard:
		if got.Text != "a new message" || got.Target != "#lounge" {
			t.Errorf("after the refusals the network heard %q for %q", got.Text, got.Target)
		}
	case <-time.After(waitLimit):
		t.Fatal("the new message never went out")
	}
}

func unknownAudiences(messages []domain.Message) (unknown []string) {
	for _, message := range messages {
		if message.AudienceUnknown {
			unknown = append(unknown, message.Text)
		}
	}
	return unknown
}

func TestAReplyIsRefusedWhileOffline(t *testing.T) {
	started := startChat(t)
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
	if err != nil {
		t.Fatal(err)
	}
	status, err := started.bouncer.AddNetwork(t.Context(), domain.NetworkConfig{Name: "sim", Address: server.Addr(), Nick: "silt", Channels: []domain.ChannelConfig{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	room, err := started.bouncer.reader.BufferNamed(t.Context(), status.ID, "#lounge")
	if err != nil {
		t.Fatal(err)
	}
	server.Close()
	for expired := time.After(waitLimit); ; {
		if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: room.ID, Text: "waits", ClientTag: "waits"}); errors.Is(err, ErrOffline) {
			break
		}
		select {
		case <-time.After(5 * time.Millisecond):
		case <-expired:
			t.Fatal("the connection never ended")
		}
	}
	saved, err := started.bouncer.store.Append(t.Context(),
		history.Draft{Buffer: room.ID, Time: 1000, Kind: domain.KindMessage, Nick: "zeph", Text: "erased", AudienceUnknown: true},
		history.Draft{Buffer: room.ID, Time: 2000, Kind: domain.KindMessage, Nick: "zeph", Text: "@#lounge: known"})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []error{ErrAudienceUnknown, ErrOffline} {
		if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: room.ID, Text: "yes", ClientTag: "late", ReplyTo: saved[i].ID}); !errors.Is(err, want) {
			t.Errorf("a reply to %q while offline answered %v, want %v", saved[i].Text, err, want)
		}
	}
	if saved[1].AudienceUnknown || !saved[0].AudienceUnknown {
		t.Errorf("the saved messages are %+v", saved)
	}
	if plan, err := started.bouncer.PlanReply(t.Context(), saved[1].ID, QuoteNever); err != nil || plan.Prefix != "zeph: " {
		t.Errorf("the plan for a known audience is %+v, %v", plan, err)
	}
}
