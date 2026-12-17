package ircconn

import (
	"errors"
	"testing"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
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
