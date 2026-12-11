package bouncer

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (c chat) heard(t *testing.T, nick, text string) domain.Message {
	t.Helper()
	return c.heardIn(t, "#lounge", c.lounge, nick, text)
}

func (c chat) heardIn(t *testing.T, channel string, buffer domain.BufferID, nick, text string) domain.Message {
	t.Helper()
	c.server.Say(nick, channel, text)
	event := c.waitFor(t, "the line "+text, func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Buffer == buffer && (appended.Message.Text == text || appended.Message.Via == nick && strings.HasSuffix(text, appended.Message.Text))
	})
	return event.(domain.MessageAppended).Message
}

func (c chat) revised(t *testing.T) []domain.Message {
	t.Helper()
	event := c.waitFor(t, "the revised lines", func(event domain.Event) bool {
		revised, ok := event.(domain.MessagesRevised)
		return ok && revised.Buffer == c.lounge
	})
	return event.(domain.MessagesRevised).Messages
}

func speakers(messages []domain.Message) []string {
	out := make([]string, len(messages))
	for index, message := range messages {
		out[index] = message.Nick + "/" + message.Via + ": " + message.Text
	}
	return out
}

func TestABridgeIsFoundAndItsLinesShowUnderTheNamesItRelays(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	early := []domain.Message{
		started.heard(t, "Bridge", "[ivy] hi all"),
		started.heard(t, "Bridge", "[oak] o/"),
		started.heard(t, "Bridge", "[ivy] how goes"),
		started.heard(t, "Bridge", "[elm] fine"),
	}
	if got := speakers(early); !slices.Equal(got, []string{"Bridge/: [ivy] hi all", "Bridge/: [oak] o/", "Bridge/: [ivy] how goes", "Bridge/: [elm] fine"}) {
		t.Fatalf("before blabbrr can tell, the lines are %q", got)
	}
	started.server.Say("Bridge", "#lounge", "[oak] same here")
	if got := speakers(started.revised(t)); !slices.Equal(got, []string{"ivy/Bridge: hi all", "oak/Bridge: o/", "ivy/Bridge: how goes", "elm/Bridge: fine"}) {
		t.Fatalf("once blabbrr can tell, the earlier lines become %q", got)
	}
	fifth := started.waitFor(t, "the fifth line", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Text == "same here"
	}).(domain.MessageAppended).Message
	if fifth.Nick != "oak" || fifth.Via != "Bridge" {
		t.Fatalf("the line that settled it reads %+v", fifth)
	}

	if own := started.heard(t, "Bridge", "[reader] did reader see this"); own.Nick != "reader" || own.Highlight {
		t.Errorf("your own words relayed back read %+v, want them under your name and no ping", own)
	}
	if asked := started.heard(t, "Bridge", "[ivy] reader: are you there"); !asked.Highlight {
		t.Errorf("a relayed line that names you reads %+v, want a ping", asked)
	}
	ivy := started.heard(t, "Bridge", "[ivy] one more thing")
	answer := started.heard(t, "friend", "ivy: go on")
	if answer.Reply == nil || answer.Reply.To != ivy.ID || answer.Reply.Nick != "ivy" {
		t.Errorf("an answer to ivy links to %+v, want ivy's relayed line %d", answer.Reply, ivy.ID)
	}
	relayedAnswer := started.heard(t, "Bridge", "[elm] ivy: sure")
	if relayedAnswer.Reply == nil || relayedAnswer.Reply.To != ivy.ID || relayedAnswer.Text != "ivy: sure" {
		t.Errorf("elm answering ivy through the bridge reads %+v, want a link to ivy's line %d", relayedAnswer, ivy.ID)
	}

	if err := started.bouncer.SetRelay(ctx, started.lounge, "bridge", false); err != nil {
		t.Fatal(err)
	}
	undone := started.revised(t)
	if len(undone) == 0 || slices.ContainsFunc(undone, func(message domain.Message) bool { return message.Nick != "Bridge" || message.Via != "" }) {
		t.Fatalf("saying Bridge is no relay gave back %q", speakers(undone))
	}
	if later := started.heard(t, "Bridge", "[ivy] still relayed?"); later.Nick != "Bridge" || later.Text != "[ivy] still relayed?" {
		t.Errorf("after you said Bridge is no relay, its line reads %+v", later)
	}

	if err := started.bouncer.SetRelay(ctx, started.lounge, "Bridge", true); err != nil {
		t.Fatal(err)
	}
	redone := started.revised(t)
	if len(redone) == 0 || slices.ContainsFunc(redone, func(message domain.Message) bool { return message.Via != "Bridge" }) {
		t.Fatalf("saying Bridge is a relay again gave %q", speakers(redone))
	}
}

func TestTheNameOfARelayedSpeakerIsNoPing(t *testing.T) {
	started := startChat(t)
	for _, text := range []string{"<ivy> hi", "<elm> o/", "<ash> hey", "<ivy> sup"} {
		started.heard(t, "Matrix", text)
	}
	started.server.Say("Matrix", "#lounge", "<elm> ok")
	started.revised(t)
	if _, err := started.bouncer.SetMentionWords(t.Context(), []string{"oak"}); err != nil {
		t.Fatal(err)
	}
	if named := started.heard(t, "Matrix", "<oak> hello there"); named.Nick != "oak" || named.Highlight {
		t.Errorf("a relayed speaker named like one of your words reads %+v, want no ping", named)
	}
	if spoken := started.heard(t, "Matrix", "<ivy> ask oak"); !spoken.Highlight {
		t.Errorf("one of your words said through the bridge reads %+v, want a ping", spoken)
	}
}

func TestAHelperBotThatTagsSomeAnswersIsNoRelay(t *testing.T) {
	started := startChat(t)
	for _, text := range []string{"[tell] ivy: hi", "[YouTube] A video | 3m", "Lapland: -11C", "[seen] oak was here", "shrug", "[urban] a word", "ok then"} {
		if heard := started.heard(t, "Helper", text); heard.Nick != "Helper" || heard.Via != "" || heard.Text != text {
			t.Fatalf("a helper bot's line reads %+v", heard)
		}
	}
}

func TestAnAnnounceChannelHasNoRelays(t *testing.T) {
	started := startChat(t)
	if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.status, Text: "/join #lounge-announce", ClientTag: "join-announce"}); err != nil {
		t.Fatal(err)
	}
	announce := started.bufferNamed(t, "#lounge-announce")
	started.waitFor(t, "own join of the announce channel", ownLine(domain.KindJoin, announce.ID))
	for _, text := range []string{"[Movies] One.Film.2026", "[TV] A.Show.S01E01", "[Music] An.Album", "[Movies] Two.Film", "[TV] B.Show.S02E02", "[Games] A.Game"} {
		if heard := started.heardIn(t, "#lounge-announce", announce.ID, "Announcer", text); heard.Nick != "Announcer" || heard.Text != text {
			t.Fatalf("an announce line reads %+v", heard)
		}
	}
}

func TestARelayIsChosenOnlyForAChannelLineThatNamesSomeone(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.heard(t, "plain", "just talking")
	if err := started.bouncer.SetRelay(ctx, started.lounge, "plain", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("a nick whose lines name nobody became a relay: %v", err)
	}
	if err := started.bouncer.SetRelay(ctx, started.status, "plain", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("the server messages got a relay: %v", err)
	}
	if err := started.bouncer.SetRelay(ctx, started.lounge, " ", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("a relay with no nick was accepted: %v", err)
	}
	started.heard(t, "Pair", "[ivy] only two")
	started.heard(t, "Pair", "[oak] people here")
	if err := started.bouncer.SetRelay(ctx, started.lounge, "Pair", true); err != nil {
		t.Fatal(err)
	}
	if got := speakers(started.revised(t)); !slices.Equal(got, []string{"ivy/Pair: only two", "oak/Pair: people here"}) {
		t.Errorf("a relay you chose for two speakers reads %q", got)
	}
}
