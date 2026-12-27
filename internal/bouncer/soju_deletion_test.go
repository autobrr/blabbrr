package bouncer

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (s *awaySoju) deletes(t *testing.T, name string) {
	t.Helper()
	if err := s.b.DeleteConversation(t.Context(), s.buffer(t, name).ID); err != nil {
		t.Fatal(err)
	}
}

func (s *awaySoju) hasNo(t *testing.T, name string) {
	t.Helper()
	buffers, err := s.b.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if buffer.Name == name {
			t.Errorf("the deleted chat came back with %q", textsOf(s.room(t, name)))
		}
	}
}

func TestAnUnseenMessageOutlivesTheDeletionOfItsChat(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("wren", "silt", "seen")
		s.reads(t, "wren", "seen")
		s.stop()
		rest(t.Context(), 1100*time.Millisecond)
		s.server.Say("wren", "silt", "unseen")
		s.server.HoldArchive()
		s.start(t)
		s.signsIn(t)
		s.server.Say("zeph", "#lounge", "live")
		s.reads(t, "#lounge", "live")
		s.deletes(t, "wren")
		s.stop()
		s.server.ReleaseArchive()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "wren", "unseen")
	})
}

func (s *awaySoju) goesOnLive(t *testing.T) {
	t.Helper()
	holds(t, "live chat to go on", func() bool {
		held := true
		s.do(t, func(c *catchUp) { held = c.registration == 0 || c.hold != nil })
		return !held
	})
}

func TestAChannelThatWasLeftAndDeletedStaysGoneWithWhatItMissed(t *testing.T) {
	for name, test := range map[string]struct{ restart, unlogged bool }{
		"connected": {}, "restarted": {restart: true}, "without its joins": {unlogged: true}, "restarted without its joins": {restart: true, unlogged: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true}, func(network *domain.NetworkConfig) {
				network.Channels = append(network.Channels, domain.ChannelConfig{Name: "#dock"})
			})
			s.server.Join("wren", "#dock")
			s.start(t)
			s.catchesUp(t)
			if test.unlogged {
				if err := s.b.SetLogging(t.Context(), history.LoggingChange{Rule: history.EventRule{"join": "skip", "part": "skip"}}); err != nil {
					t.Fatal(err)
				}
			}
			s.server.Say("wren", "#dock", "seen")
			s.reads(t, "#dock", "seen")
			s.stop()
			s.server.Say("wren", "#dock", "missed")
			s.server.HoldArchive()
			s.start(t)
			s.signsIn(t)
			holds(t, "the channel", func() bool { return len(s.server.Members("#dock")) == 2 })
			s.goesOnLive(t)
			s.deletes(t, "#dock")
			holds(t, "leaving the channel", func() bool {
				left := false
				s.do(t, func(*catchUp) { left = len(s.b.networks[s.id].leaving) == 0 })
				return left
			})
			if test.restart {
				s.stop()
				s.start(t)
			}
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.hasNo(t, "#dock")
		})
	}
}

func TestAChatDeletedBetweenTwoPagesKeepsOnlyWhatIsNew(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		began := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
		s.server.Keep("#lounge", simnet.Archived{At: began, Nick: "zeph", Text: "old"})
		s.start(t)
		s.catchesUp(t)
		s.stop()
		var want []string
		for i := range 1500 {
			text := fmt.Sprint("missed ", i)
			s.server.Keep("wren", simnet.Archived{At: began.Add(time.Duration(i+1) * time.Second), Nick: "wren", Text: text})
			if want = append(want, text); i < 900 {
				want = nil
			}
		}
		var refuses atomic.Bool
		refuses.Store(true)
		second := "timestamp=" + began.Add(600*time.Second).UTC().Format(time.RFC3339)
		archive.Refuses = func(request []string) string {
			if refuses.Load() && request[0] == "BETWEEN" && request[1] == "wren" && min(request[2], request[3]) > second {
				return "not now"
			}
			return ""
		}
		s.start(t)
		holds(t, "the first page", func() bool { return len(s.room(t, "wren")) >= 900 })
		here := textsOf(s.room(t, "wren"))
		s.deletes(t, "wren")
		s.stop()
		refuses.Store(false)
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "wren", want...)
		if last := here[len(here)-1]; last != "missed 899" {
			t.Errorf("the first page ended at %q", last)
		}
	})
}

func TestAChatDeletedWhileDisconnectedStaysGone(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("wren", "silt", "seen")
	s.reads(t, "wren", "seen")
	if _, err := s.b.SetConnected(t.Context(), s.id, false); err != nil {
		t.Fatal(err)
	}
	s.deletes(t, "wren")
	if _, err := s.b.SetConnected(t.Context(), s.id, true); err != nil {
		t.Fatal(err)
	}
	s.catchesUp(t)
	s.hasNo(t, "wren")
}

func TestYourOwnMessageWithoutAnEchoGoesWithItsChat(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		for _, reconnected := range []bool{false, true} {
			s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: archive.TextLogs}, nil)
			s.start(t)
			s.catchesUp(t)
			s.server.Say("wren", "silt", "hi")
			s.reads(t, "wren", "hi")
			s.server.HoldAnswers()
			if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "wren").ID, Text: "bye", ClientTag: "bye"}); err != nil {
				t.Fatal(err)
			}
			s.reads(t, "wren", "hi", "bye")
			sent := s.room(t, "wren")[1]
			if !sent.Unconfirmed {
				t.Fatal("the message had an echo")
			}
			s.stop()
			s.server.ReleaseAnswers()
			answered := time.UnixMilli(int64(sent.Time)).Add(300 * time.Millisecond)
			s.archive.Chats["wren"][1].At = answered
			if reconnected {
				s.start(t)
				s.catchesUp(t)
			} else {
				s.server.HoldArchive()
				s.start(t)
			}
			s.deletes(t, "wren")
			s.stop()
			s.server.ReleaseArchive()
			rest(t.Context(), time.Until(answered.Truncate(time.Second).Add(time.Second)))
			s.server.Say("wren", "silt", "good to see you")
			s.start(t)
			s.catchesUp(t)
			s.reads(t, "wren", "good to see you")
		}
	})
}

func TestADeletedMessageWithoutAnEchoHidesNoOther(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: archive.TextLogs}, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("wren", "silt", "hi")
		s.reads(t, "wren", "hi")
		s.server.HoldAnswers()
		if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "wren").ID, Text: "bye", ClientTag: "bye"}); err != nil {
			t.Fatal(err)
		}
		s.reads(t, "wren", "hi", "bye")
		s.stop()
		s.server.ReleaseAnswers()
		s.server.HoldArchive()
		s.start(t)
		s.deletes(t, "wren")
		s.stop()
		s.server.ReleaseArchive()
		s.server.Keep("wren", simnet.Archived{At: time.Now().Add(2 * time.Second), Nick: "silt", Text: "yes"})
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "wren", "yes")
	})
}

func TestAHiddenActionStaysHiddenAfterAnAbsence(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		for _, text := range []string{"\x01ACTION waves\x01", "knock knock"} {
			if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "#lounge").ID, Text: "/quote PRIVMSG wren :" + text, ClientTag: text}); err != nil {
				t.Fatal(err)
			}
		}
		holds(t, "both hidden messages", func() bool {
			hidden := 0
			s.do(t, func(c *catchUp) { hidden = len(c.mark.Chats.Hidden["wren"]) })
			return hidden == 2
		})
		s.stop()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "wren")
	})
}

func TestAHiddenMessageStaysHiddenWhenTheLogOnlyKeepsItsSecond(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.start(t)
	s.catchesUp(t)
	second := time.Now().Truncate(time.Second)
	s.do(t, func(c *catchUp) {
		c.hides("wren", history.HiddenMessage{At: domain.UnixMilli(second.Add(700 * time.Millisecond).UnixMilli()), Length: len("a secret")})
	})
	s.stop()
	for _, said := range []simnet.Archived{{At: second, Nick: "silt", Text: "a secret"}, {At: second.Add(-time.Second), Nick: "silt", Text: "a second"}} {
		s.server.Keep("wren", said)
	}
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "wren", "a second")
}
