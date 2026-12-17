package ircconn

import (
	"errors"
	"strconv"
	"testing"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/roster"
)

var channelKey = domain.CipherKey{Secret: "blowfish", Mode: domain.CipherCBC}

type topicSink struct{ topics []string }

func (*topicSink) Status(Status)  {}
func (*topicSink) Line(Line)      {}
func (*topicSink) Members(string) {}

func (s *topicSink) Topic(target string, _ domain.Topic) { s.topics = append(s.topics, target) }

func TestTheNamesOfAChannelTheUserLeftLeaveItsTopicUnknown(t *testing.T) {
	sink := &topicSink{}
	s := &Session{sink: sink}
	s.setTopic("#chat", domain.Topic{Text: "readable"})
	s.awaitTopic("#later")
	s.forgetTopic("#chat")
	s.forgetTopic("#later")
	heard := len(sink.topics)
	for _, channel := range []string{"#chat", "#later"} {
		s.onNamesEnd(ircmsg.MakeMessage(nil, "irc.example", "366", "silt", channel, "End of /NAMES list"))
		if s.topicKnownLocked(channel) {
			t.Errorf("the names of %s after leaving it made its topic known", channel)
		}
	}
	if len(sink.topics) != heard {
		t.Fatalf("the names of channels the user left changed a topic: %v", sink.topics[heard:])
	}
}

func TestATopicIsUnknownOnlyInAChannelTheUserIsIn(t *testing.T) {
	cipher, err := cipherOf(channelKey)
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{roster: roster.New(), registered: true}
	s.ciphers.keys = map[string]held{"#chat": {key: channelKey, cipher: cipher}, "#gone": {key: channelKey, cipher: cipher}}
	s.roster.Apply(roster.Event{Command: "JOIN", Nick: "silt", Me: "silt", Params: []string{"#chat"}})
	s.awaitTopic("#chat")
	if _, err := s.TopicSealed("#chat"); !errors.Is(err, ErrTopicUnknown) {
		t.Fatalf("a joined channel whose topic has not arrived gave %v, want it unknown", err)
	}
	if seen, err := s.TopicSealed("#gone"); err != nil || seen.Sealed || seen.Key != channelKey {
		t.Fatalf("a channel the user is not in gave %+v, %v, want its key and nothing more", seen, err)
	}
}

func TestOwnTopicEchoesCountInTheOrderTheTopicsWentOut(t *testing.T) {
	cipher, err := cipherOf(channelKey)
	if err != nil {
		t.Fatal(err)
	}
	sealedText := func(text string) string {
		t.Helper()
		out, err := cipher.Seal(text)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	fresh := func() *Session {
		return &Session{sink: &topicSink{}, ciphers: newCiphers(map[string]domain.CipherKey{"#chat": channelKey})}
	}
	sent := func(s *Session, channel, text string, sealed bool) func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.topicSent(channel, sealed)(moderation.Step{Command: "TOPIC", Params: []string{channel, text}})
	}
	changed := func(s *Session, text string, self bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.recordTopicLocked("#chat", text, s.echoedLocked("#chat", text, self))
	}
	onItsWay := func(s *Session, channel string) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.sealedOnItsWayLocked(domain.Fold(channel))
	}
	plan := sealedText("the plan")

	t.Run("a clear still on its way leaves the encrypted topic sent after it counted", func(t *testing.T) {
		s := fresh()
		changed(s, plan, false)
		sent(s, "#chat", "", false)
		sent(s, "#chat", plan, true)
		changed(s, "", true)
		if !onItsWay(s, "#chat") {
			t.Fatal("the echo of the clear ended the wait for the encrypted topic sent after it")
		}
		changed(s, plan, true)
		if onItsWay(s, "#chat") {
			t.Fatal("the echo of the encrypted topic left it counted")
		}
	})
	t.Run("an earlier plain topic that reads like the start of an encrypted one is matched first", func(t *testing.T) {
		s := fresh()
		secret := sealedText("secret")
		sent(s, "#chat", "+OK", false)
		sent(s, "#chat", secret, true)
		changed(s, "+OK", true)
		if !onItsWay(s, "#chat") {
			t.Fatal("the echo of a plain +OK ended the wait for the encrypted topic sent after it")
		}
		changed(s, secret, true)
		if onItsWay(s, "#chat") {
			t.Fatal("the echo of the encrypted topic left it counted")
		}
	})
	t.Run("an own change after an encrypted topic the server never echoed ends the wait", func(t *testing.T) {
		s := fresh()
		long := sealedText("a much longer plan that the server will cut short")
		changed(s, long[:30], true)
		sent(s, "#chat", long, true)
		if !onItsWay(s, "#chat") {
			t.Fatal("an encrypted topic that differs from the one kept was not counted")
		}
		sent(s, "#chat", "", false)
		changed(s, "", true)
		if onItsWay(s, "#chat") {
			t.Fatal("the echo of a later clear left the unechoed encrypted topic counted")
		}
	})
	t.Run("an echo drops the unechoed topics sent before it and keeps those sent after it", func(t *testing.T) {
		s := fresh()
		sent(s, "#chat", sealedText("never echoed"), true)
		sent(s, "#chat", "first", false)
		sent(s, "#chat", "second", false)
		changed(s, "first", true)
		if onItsWay(s, "#chat") {
			t.Fatal("an encrypted topic sent before an echoed one still counted")
		}
		if queue := s.ciphers.sent["#chat"]; len(queue) != 1 || queue[0].text != "second" {
			t.Fatalf("after the echo of the first plain topic %v is on its way, want the second", queue)
		}
	})
	t.Run("an encrypted topic equal to the current one is matched by its own echo, not by a later one", func(t *testing.T) {
		s := fresh()
		changed(s, plan, false)
		sent(s, "#chat", plan, true)
		sent(s, "#chat", "", false)
		sent(s, "#chat", plan, true)
		changed(s, plan, true)
		changed(s, "", true)
		if !onItsWay(s, "#chat") {
			t.Fatal("the echo of the first unchanged topic took the encrypted topic sent after the clear")
		}
		changed(s, plan, true)
		if onItsWay(s, "#chat") {
			t.Fatal("the echo of the last encrypted topic left it counted")
		}
	})
	t.Run("a topic the server refused no longer counts", func(t *testing.T) {
		s := fresh()
		forget := sent(s, "#chat", plan, true)
		sent(s, "#chat", "", false)
		s.mu.Lock()
		forget()
		s.mu.Unlock()
		if onItsWay(s, "#chat") {
			t.Fatal("a refused encrypted topic still counted")
		}
		if queue := s.ciphers.sent["#chat"]; len(queue) != 1 || queue[0].text != "" {
			t.Fatalf("after the refusal %v is on its way, want only the clear", queue)
		}
	})
	t.Run("an own encrypted topic the server cut below a readable length still counts as encrypted", func(t *testing.T) {
		s := fresh()
		sent(s, "#chat", plan, true)
		changed(s, plan[:12], true)
		if kept := s.ciphers.topics["#chat"]; kept != plan[:12] {
			t.Fatalf("the cut echo of an own encrypted topic is kept as %q, want it counted as encrypted", kept)
		}
		changed(s, plan[:12], false)
		if _, kept := s.ciphers.topics["#chat"]; kept {
			t.Fatal("the same short text from someone else counted as encrypted")
		}
	})
	t.Run("a long run of unechoed topics keeps an encrypted one counted and stays bounded", func(t *testing.T) {
		s := fresh()
		sent(s, "#chat", plan, true)
		for i := range 3 * sentMemory {
			sent(s, "#chat", "plain "+strconv.Itoa(i), false)
		}
		if !onItsWay(s, "#chat") {
			t.Fatal("plain topics without echoes pushed out the encrypted one")
		}
		if kept := len(s.ciphers.sent["#chat"]); kept > sentMemory {
			t.Fatalf("%d topics are remembered, want at most %d", kept, sentMemory)
		}
	})
	t.Run("a channel without a key remembers nothing", func(t *testing.T) {
		s := fresh()
		sent(s, "#open", "readable", false)
		if _, kept := s.ciphers.sent["#open"]; kept {
			t.Fatal("a topic for a channel without a key was remembered")
		}
	})
}
