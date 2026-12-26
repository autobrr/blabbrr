package bouncer

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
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
