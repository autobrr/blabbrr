package bouncer

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (s *awaySoju) sends(t *testing.T, request SendRequest) <-chan error {
	t.Helper()
	sent := make(chan error, 2)
	go func() {
		_, err := s.b.Send(t.Context(), request)
		select {
		case sent <- err:
		default:
		}
	}()
	return sent
}

func (s *awaySoju) waiting(t *testing.T) (count int) {
	t.Helper()
	s.do(t, func(c *catchUp) {
		if c.hold == nil {
			return
		}
		for _, each := range c.hold.entries {
			if each.run != nil {
				count++
			}
		}
	})
	return count
}

func settlesOnce(t *testing.T, sent <-chan error) {
	t.Helper()
	select {
	case err := <-sent:
		if err != nil {
			t.Errorf("the message that was sent failed: %v", err)
		}
	case <-time.After(waitLimit):
		t.Fatal("the message never settled")
	}
}

func TestAMessageThatWaitsForItsPlaceGoesWithItsDeletedChat(t *testing.T) {
	for name, test := range map[string]struct{ texts, unanswered, closed, successor bool }{
		"database":                {},
		"text logs":               {texts: true},
		"without an echo":         {unanswered: true},
		"in a closed chat":        {closed: true},
		"with a chat after it":    {successor: true},
		"unechoed, chat after it": {unanswered: true, successor: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: test.texts}, nil)
			s.start(t)
			s.catchesUp(t)
			s.server.Say("wren", "silt", "hi")
			s.reads(t, "wren", "hi")
			room := s.buffer(t, "wren")
			s.stop()
			var heard atomic.Int64
			s.server.OnHeard(func(said simnet.Heard) {
				if said.Text == "bye" {
					heard.Add(1)
				}
			})
			s.server.HoldArchive()
			if test.unanswered {
				s.server.HoldAnswers()
			}
			s.start(t)
			s.signsIn(t)
			request := SendRequest{Buffer: room.ID, Text: "bye", ClientTag: "bye"}
			sent := s.sends(t, request)
			if test.unanswered {
				holds(t, "the network to hear the message", func() bool { return heard.Load() == 1 })
				s.server.DropConnections()
			}
			holds(t, "the message to wait for its place", func() bool { return s.waiting(t) > 0 })
			if test.closed {
				if err := s.b.closeQuery(t.Context(), s.buffer(t, "wren")); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.b.DeleteConversation(t.Context(), room.ID); err != nil {
				t.Fatal(err)
			}
			settlesOnce(t, sent)
			s.hasNo(t, "wren")
			if _, err := s.b.Send(t.Context(), request); !errors.Is(err, ErrInvalid) {
				t.Errorf("trying the message again gave %v", err)
			}
			if test.unanswered {
				s.server.ReleaseAnswers()
			}
			var want []string
			if test.successor {
				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("wren", "silt", "still there?")
				want = []string{"still there?"}
			}
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.reads(t, "wren", want...)
			s.stop()
			s.start(t)
			s.catchesUp(t)
			s.reads(t, "wren", want...)
			if !test.successor {
				s.hasNo(t, "wren")
			}
			if count := heard.Load(); count != 1 {
				t.Errorf("the network heard the message %d times", count)
			}
			if len(sent) != 0 {
				t.Error("the message settled again")
			}
		})
	}
}

func TestDeletingAChatLeavesMessagesToOthersInTheirPlace(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	for _, nick := range []string{"zeph", "wren"} {
		s.server.Say(nick, "silt", "hi")
		s.reads(t, nick, "hi")
	}
	s.stop()
	s.server.Say("zeph", "silt", "are you there?")
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	sent := s.sends(t, SendRequest{Buffer: s.buffer(t, "zeph").ID, Text: "yes", ClientTag: "yes"})
	holds(t, "the message to wait for its place", func() bool { return s.waiting(t) > 0 })
	s.deletes(t, "wren")
	if waiting := s.waiting(t); waiting != 1 {
		t.Errorf("%d messages wait for their place", waiting)
	}
	s.server.ReleaseArchive()
	settlesOnce(t, sent)
	s.catchesUp(t)
	s.reads(t, "zeph", "hi", "are you there?", "yes")
}

func TestAMessageThatWaitsForItsPlaceGoesWithItsDeletedChannel(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, func(network *domain.NetworkConfig) {
		network.Channels = append(network.Channels, domain.ChannelConfig{Name: "#dock"})
	})
	s.server.Join("wren", "#dock")
	s.start(t)
	s.catchesUp(t)
	s.server.Say("wren", "#dock", "hi")
	s.reads(t, "#dock", "hi")
	s.stop()
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	holds(t, "the channel", func() bool { return slices.Contains(s.server.Members("#dock"), "silt") })
	sent := s.sends(t, SendRequest{Buffer: s.buffer(t, "#dock").ID, Text: "bye", ClientTag: "bye"})
	holds(t, "the message to wait for its place", func() bool { return s.waiting(t) > 0 })
	s.deletes(t, "#dock")
	settlesOnce(t, sent)
	s.server.ReleaseArchive()
	s.catchesUp(t)
	s.hasNo(t, "#dock")
	s.stop()
	s.start(t)
	s.catchesUp(t)
	s.hasNo(t, "#dock")
}

func TestADeletionFailsWithTheMessageThatCannotBeSaved(t *testing.T) {
	for kind, name := range map[string]string{"private chat": "wren", "channel": "#dock"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true}, inChannels("#dock"))
			s.server.Join("wren", "#dock")
			s.start(t)
			s.catchesUp(t)
			s.isIn(t, "#dock")
			target := name
			if name == "wren" {
				target = "silt"
			}
			s.server.Say("wren", target, "hi")
			s.reads(t, name, "hi")
			s.stop()
			s.server.HoldArchive()
			s.start(t)
			s.signsIn(t)
			s.isIn(t, "#dock")
			s.refuses(t, "bye")
			sent := s.sends(t, SendRequest{Buffer: s.buffer(t, name).ID, Text: "bye", ClientTag: "bye"})
			holds(t, "the message to wait for its place", func() bool { return s.waiting(t) > 0 })
			if err := s.b.DeleteConversation(t.Context(), s.buffer(t, name).ID); !errors.Is(err, errUnsaved) {
				t.Errorf("deleting gave %v", err)
			}
			if err := <-sent; err == nil {
				t.Error("the message that could not be saved counts as sent")
			}
			s.reads(t, name, "hi")
			backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.reads(t, name, "hi", "bye")
			s.deletes(t, name)
			s.stop()
			s.start(t)
			s.catchesUp(t)
			s.hasNo(t, name)
		})
	}
}
