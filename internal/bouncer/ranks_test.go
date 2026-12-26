package bouncer

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (c chat) toOps(t *testing.T, nick, text string) domain.Message {
	t.Helper()
	c.server.Say(nick, "@#lounge", text)
	event := c.waitFor(t, "the line to the ops "+text, func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Text == "@#lounge: "+text
	})
	return event.(domain.MessageAppended).Message
}

func TestTheChannelNameInAMessageToTheOpsIsNoMention(t *testing.T) {
	started := startChat(t)
	if _, err := started.bouncer.SetMentionWords(t.Context(), []string{"lounge"}); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{
		"shall we lock the topic?":   false,
		"the lounge is loud today":   true,
		"reader: can you look?":      true,
		"@#lounge: is how you do it": true,
	} {
		if heard := started.toOps(t, "friend", text); heard.Highlight != want || heard.Buffer != started.lounge {
			t.Errorf("%q to the ops reads %+v, want a mention: %v", text, heard, want)
		}
	}
}

func TestThePreviewOfMentionWordsSkipsTheNameOfTheChannelInMessagesToTheOps(t *testing.T) {
	started := startChat(t)
	started.toOps(t, "friend", "shall we lock the topic?")
	named := started.toOps(t, "friend", "the lounge is loud today")
	preview, err := started.bouncer.PreviewMentions(t.Context(), []string{"lounge"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Count != 1 || len(preview.Hits) != 1 {
		t.Fatalf("the preview is %+v, want only the message that names the lounge", preview)
	}
	if hit := preview.Hits[0]; hit.Message.ID != named.ID || hit.Before != "@#lounge: the " || hit.Match != "lounge" || hit.After != " is loud today" {
		t.Errorf("the preview shows %+v", hit)
	}
}

func TestAReplyToTheOpsIsLinkedAndStillSaysWhoItWentTo(t *testing.T) {
	started := startChat(t)
	question := started.heard(t, "ivy", "shall we lock the topic?")
	for text, certainty := range map[string]domain.ReplyCertainty{
		"ivy: yes":                         domain.ReplyAddressed,
		`ivy: re "shall we lock..." - yes`: domain.ReplyQuoted,
	} {
		answer := started.toOps(t, "friend", text)
		if answer.Reply == nil || answer.Reply.To != question.ID || answer.Reply.Certainty != certainty {
			t.Errorf("%q to the ops links to %+v, want %s to %d", text, answer.Reply, certainty, question.ID)
			continue
		}
		if answer.Reply.Body != "" {
			t.Errorf("%q to the ops shows as %q, without the group it went to", text, answer.Reply.Body)
		}
	}
}

func TestAReplyGoesOnlyToThoseTheMessageWentTo(t *testing.T) {
	heard := make(chan simnet.Heard, 32)
	started := startChat(t)
	started.server.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		case <-t.Context().Done():
		}
	})
	public := started.heard(t, "ivy", "is anyone here?")
	secret := started.toOps(t, "ivy", "shall we lock the topic?")
	for index := range 7 {
		started.heard(t, "oak", "line "+strconv.Itoa(index))
	}
	for index, check := range []struct {
		text      string
		to        domain.MessageID
		quote     QuoteMode
		recipient string
		quoted    bool
	}{
		{"yes", secret.ID, QuoteAuto, "@#lounge", true},
		{"yes", secret.ID, QuoteNever, "@#lounge", false},
		{"/me nods", secret.ID, QuoteAlways, "@#lounge", true},
		{"I am", public.ID, QuoteAuto, "#lounge", true},
		{"hello all", 0, QuoteAuto, "#lounge", false},
	} {
		sent, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: check.text, ClientTag: "reply-" + strconv.Itoa(index), ReplyTo: check.to, Quote: check.quote})
		if err != nil {
			t.Fatalf("%q: %v", check.text, err)
		}
		if got := <-heard; got.Target != check.recipient || strings.Contains(got.Text, `re "`) != check.quoted {
			t.Errorf("%q went out as %q to %q, want it to %q, quoted: %v", check.text, got.Text, got.Target, check.recipient, check.quoted)
		}
		if len(sent.Messages) != 1 || sent.Messages[0].Buffer != started.lounge || strings.HasPrefix(sent.Messages[0].Text, "@#lounge: ") != (check.recipient == "@#lounge") {
			t.Errorf("%q is kept as %+v", check.text, sent.Messages)
		}
		if check.to != 0 && (sent.Messages[0].Reply == nil || sent.Messages[0].Reply.To != check.to) {
			t.Errorf("%q links to %+v, want %d", check.text, sent.Messages[0].Reply, check.to)
		}
	}
	own := started.command(t, started.lounge, "/msg @#lounge just us")
	<-heard
	if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "still us", ClientTag: "own", ReplyTo: own.Messages[0].ID, Quote: QuoteNever}); err != nil {
		t.Fatal(err)
	}
	if got := <-heard; got.Target != "@#lounge" {
		t.Errorf("an answer to your own message to the ops went to %q", got.Target)
	}
}

func TestAReplyIsNotSentWhenItsGroupIsGone(t *testing.T) {
	started := startChat(t)
	started.server.OnHeard(func(line simnet.Heard) { t.Errorf("%q went to %q", line.Text, line.Target) })
	started.server.Say("ivy", "#lounge", "!#lounge: only for the admins")
	event := started.waitFor(t, "the line to the admins", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Text == "!#lounge: only for the admins"
	})
	sent, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "yes", ClientTag: "gone", ReplyTo: event.(domain.MessageAppended).Message.ID, Quote: QuoteAlways})
	if !errors.Is(err, ErrInvalid) || len(sent.Messages) != 0 {
		t.Fatalf("the reply gave %+v, %v, want a refusal", sent, err)
	}
}

func TestAQuoteOfAMessageToTheOpsHoldsOnlyWhatWasSaid(t *testing.T) {
	started := startChat(t)
	if _, err := started.bouncer.SetMentionWords(t.Context(), []string{"lounge"}); err != nil {
		t.Fatal(err)
	}
	plain := started.toOps(t, "ivy", "shall we lock the topic?")
	named := started.toOps(t, "ivy", "the lounge is loud today")
	public := started.heard(t, "ivy", "is anyone here?")
	for index := range 7 {
		started.heard(t, "ivy", "line "+strconv.Itoa(index))
	}
	for index, check := range []struct {
		to     domain.Message
		mode   QuoteMode
		prefix string
		ranked bool
		pings  bool
	}{
		{plain, QuoteAuto, `ivy: re "shall we lock the topic?" - `, true, false},
		{plain, QuoteAlways, `ivy: re "shall we lock the topic?" - `, true, false},
		{plain, QuoteNever, "ivy: ", true, false},
		{named, QuoteAlways, `ivy: re "the lounge is loud today" - `, true, true},
		{public, QuoteAlways, `ivy: re "is anyone here?" - `, false, false},
	} {
		plan, err := started.bouncer.PlanReply(t.Context(), check.to.ID, check.mode)
		if err != nil || plan.Prefix != check.prefix {
			t.Errorf("the plan for %q is %+v, %v, want %q", check.to.Text, plan, err, check.prefix)
		}
		sent, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "yes", ClientTag: "quote-" + strconv.Itoa(index), ReplyTo: check.to.ID, Quote: check.mode})
		if err != nil {
			t.Fatal(err)
		}
		label := ""
		if check.ranked {
			label = "@#lounge: "
		}
		if got := sent.Messages[0].Text; got != label+check.prefix+"yes" {
			t.Errorf("the answer to %q went out as %q, want %q", check.to.Text, got, label+check.prefix+"yes")
		}
		if !check.ranked {
			continue
		}
		answer := started.toOps(t, "friend", check.prefix+"agreed")
		if answer.Highlight != check.pings {
			t.Errorf("%q reads %+v, want a mention: %v", answer.Text, answer, check.pings)
		}
		if check.mode != QuoteNever && (answer.Reply == nil || answer.Reply.To != check.to.ID || answer.Reply.Certainty != domain.ReplyQuoted) {
			t.Errorf("%q links to %+v, want the quoted message %d", answer.Text, answer.Reply, check.to.ID)
		}
	}
}

func TestAReplyToTheOpsThatWaitsForAMoveStillGoesOnlyToThem(t *testing.T) {
	heard := make(chan simnet.Heard, 1)
	started := startChat(t)
	started.server.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		case <-t.Context().Done():
		}
	})
	secret := started.toOps(t, "ivy", "shall we lock the topic?")
	running, err := started.bouncer.running(1)
	if err != nil {
		t.Fatal(err)
	}
	started.bouncer.holdSends(running)
	plan, err := started.bouncer.PlanReply(t.Context(), secret.ID, QuoteAlways)
	if err != nil || plan.Prefix != `ivy: re "shall we lock the topic?" - ` {
		t.Errorf("the plan during a move is %+v: %v", plan, err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "yes", ClientTag: "held", ReplyTo: secret.ID, Quote: QuoteNever})
		select {
		case done <- err:
		case <-t.Context().Done():
		}
	}()
	select {
	case line := <-heard:
		t.Errorf("%q went out during the move", line.Text)
	case err := <-done:
		t.Fatalf("the reply did not wait for the move: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	started.bouncer.releaseSends(running)
	if line := <-heard; line.Target != "@#lounge" {
		t.Errorf("the reply went to %q", line.Target)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
