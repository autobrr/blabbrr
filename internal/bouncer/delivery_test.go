package bouncer

import (
	"errors"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAReplyToYourOwnMessageFindsIt(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	sent, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "who is around", ClientTag: "own-1"})
	if err != nil || len(sent.Messages) != 1 {
		t.Fatalf("sent %+v (%v)", sent.Messages, err)
	}
	own := sent.Messages[0]
	msgid, err := started.reader.MsgID(ctx, own.ID)
	if err != nil || msgid == "" {
		t.Fatalf("the sent line has the server id %q (%v), want the id from the echo", msgid, err)
	}
	started.server.SayTagged("zeph", "#lounge", "I am", map[string]string{"+reply": msgid})
	event := started.waitFor(t, "the reply", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Nick == "zeph"
	})
	reply := event.(domain.MessageAppended).Message.Reply
	if reply == nil || reply.To != own.ID || reply.Certainty != domain.ReplyTagged {
		t.Fatalf("the reply points at %+v, want the sent line %d by its tag", reply, own.ID)
	}
	page, err := started.reader.Page(ctx, started.lounge, history.Latest(), 50)
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	for _, message := range page.Messages {
		if message.Self && message.Kind == domain.KindMessage {
			shown++
		}
	}
	if shown != 1 {
		t.Fatalf("the sent line shows %d times, want once", shown)
	}
}

func TestAMessageTheNetworkRefusesIsNotStoredAndSaysWhy(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	request := SendRequest{Buffer: started.status, Text: "/msg nobody are you there", ClientTag: "lost-1"}
	sent, err := started.bouncer.Send(ctx, request)
	if !errors.Is(err, ErrRefused) || !strings.HasSuffix(err.Error(), ": No such nick/channel") || len(sent.Messages) != 0 || sent.Opened != 0 {
		t.Fatalf("sent %+v (%v), want the refusal of the network and nothing stored", sent, err)
	}
	if stored, err := started.reader.ByClientTag(ctx, request.ClientTag); err != nil || len(stored) != 0 {
		t.Fatalf("a refused message left %d lines (%v)", len(stored), err)
	}
	status, err := started.reader.Page(ctx, started.status, history.Latest(), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range status.Messages {
		if message.Kind == domain.KindError {
			t.Fatalf("the refusal also became a line in the server buffer: %+v", message)
		}
	}

	started.server.Hold("nobody")
	again, err := started.bouncer.Send(ctx, request)
	if err != nil || len(again.Messages) != 1 || again.Messages[0].ClientTag != request.ClientTag || again.Messages[0].Text != "are you there" {
		t.Fatalf("the same message sent again gave %+v (%v), want it delivered", again.Messages, err)
	}
}

func TestARefusalPartWayThroughAMessageSaysWhyInTheConversation(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.server.OnHeard(func(said simnet.Heard) {
		if said.Text == "one" {
			started.server.Part("reader", "#lounge", "")
		}
	})
	sent, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "one\ntwo", ClientTag: "cut-1"})
	if !errors.Is(err, ErrPartialSend) || !errors.Is(err, ErrRefused) || len(sent.Messages) != 1 || sent.Messages[0].Text != "one" {
		t.Fatalf("sent %+v (%v), want the first line and word that the rest was refused", sent.Messages, err)
	}
	page, err := started.reader.Page(ctx, started.lounge, history.Latest(), 50)
	if err != nil {
		t.Fatal(err)
	}
	var reasons []domain.Message
	for _, message := range page.Messages {
		if message.Text == "two" {
			t.Fatalf("the refused line was stored: %+v", message)
		}
		if message.Kind == domain.KindError {
			reasons = append(reasons, message)
		}
	}
	if len(reasons) != 1 || reasons[0].Text != "Cannot send to channel" || reasons[0].ID < sent.Messages[0].ID {
		t.Fatalf("the conversation holds the refusals %+v, want the reason once, after the line that was sent", reasons)
	}
}

func TestAReplyToAnEarlyLineFindsItWhileTheRestOfTheMessageGoesOut(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	var first string
	started.server.OnHeard(func(said simnet.Heard) {
		switch said.Text {
		case "one":
			first = said.ID
		case "two":
			started.server.SayTagged("zeph", "#lounge", "about the first", map[string]string{"+reply": first})
		}
	})
	sent, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "one\ntwo\nthree", ClientTag: "long-1"})
	if err != nil || len(sent.Messages) != 3 || sent.Messages[2].Text != "three" || sent.Messages[2].ClientTag != "long-1#3" {
		t.Fatalf("sent %+v (%v), want the three lines", sent.Messages, err)
	}
	event := started.waitFor(t, "the reply", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Nick == "zeph"
	})
	answer := event.(domain.MessageAppended).Message
	if answer.Reply == nil || answer.Reply.To != sent.Messages[0].ID || answer.ID > sent.Messages[2].ID {
		t.Fatalf("the reply %+v points at %+v, want the first line %d, stored before the last line went out", answer, answer.Reply, sent.Messages[0].ID)
	}
}
