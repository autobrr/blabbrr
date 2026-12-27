package bouncer

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (s *awaySoju) keepsTheLast(t *testing.T, count int) {
	t.Helper()
	s.limits(t, count)
	if err := s.expires(t); err != nil {
		t.Fatal(err)
	}
}

func (s *awaySoju) limits(t *testing.T, count int) {
	t.Helper()
	preview, err := s.b.PreviewRetention(t.Context(), history.RetentionChange{Rule: &history.Retention{Count: count}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.b.ConfirmRetention(t.Context(), preview.Confirmation); err != nil {
		t.Fatal(err)
	}
}

func (s *awaySoju) expires(t *testing.T) (err error) {
	for err = history.ErrStaleRetention; errors.Is(err, history.ErrStaleRetention); {
		err = s.b.expire(t.Context(), time.Now())
	}
	return err
}

func (s *awaySoju) connects(t *testing.T, connected bool) {
	t.Helper()
	if _, err := s.b.SetConnected(t.Context(), s.id, connected); err != nil {
		t.Fatal(err)
	}
}

func TestWhatExpiresWhileDisconnectedStaysGone(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		for _, text := range []string{"one", "two", "three", "four"} {
			s.server.Say("zeph", "#lounge", text)
			rest(t.Context(), 5*time.Millisecond)
		}
		s.reads(t, "#lounge", "one", "two", "three", "four")
		s.connects(t, false)
		s.keepsTheLast(t, 1)
		s.reads(t, "#lounge", "four")
		if archive.TextLogs {
			rest(t.Context(), 1100*time.Millisecond)
		}
		s.server.Say("wren", "#lounge", "missed")
		s.connects(t, true)
		s.catchesUp(t)
		s.reads(t, "#lounge", "four", "missed")
		s.stop()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "four", "missed")
	})
}

func TestWhatExpiresAroundYourOwnMessageStaysGone(t *testing.T) {
	for name, connected := range map[string]bool{"connected": true, "disconnected": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
			s.start(t)
			s.catchesUp(t)
			if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "#lounge").ID, Text: "mine", ClientTag: "mine"}); err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{"one", "two", "three"} {
				rest(t.Context(), 5*time.Millisecond)
				s.server.Say("zeph", "#lounge", text)
			}
			s.reads(t, "#lounge", "mine", "one", "two", "three")
			s.connects(t, connected)
			s.keepsTheLast(t, 1)
			s.reads(t, "#lounge", "mine", "three")
			s.stop()
			s.start(t)
			s.connects(t, true)
			s.catchesUp(t)
			s.reads(t, "#lounge", "mine", "three")
		})
	}
}

func TestExpiryHidesNoMessageThatWasNeverHere(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	for _, text := range []string{"one", "two", "three"} {
		s.server.Say("zeph", "#lounge", text)
		rest(t.Context(), 20*time.Millisecond)
	}
	s.reads(t, "#lounge", "one", "two", "three")
	late := time.UnixMilli(int64(s.room(t, "#lounge")[1].Time) + 5)
	s.connects(t, false)
	s.keepsTheLast(t, 1)
	s.server.Keep("#lounge", simnet.Archived{At: late, Nick: "wren", Text: "late"})
	s.connects(t, true)
	s.catchesUp(t)
	s.reads(t, "#lounge", "three", "late")
}

func TestYourOwnMessageToTheOpsWithoutAnEchoGoesWithItsChannel(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, func(network *domain.NetworkConfig) {
			network.Channels = append(network.Channels, domain.ChannelConfig{Name: "#dock"})
		})
		lag := 300 * time.Millisecond
		if archive.TextLogs {
			lag = 2 * time.Second
		}
		sent := s.sendsWithoutEcho(t, "#dock", "/msg @#dock ops", "@#dock: ops")
		s.archive.Chats["#dock"][0].At = sent.Add(lag)
		s.deletes(t, "#dock")
		if !archive.TextLogs {
			s.server.Keep("#dock", simnet.Archived{At: sent.Add(2 * lag), Nick: "silt", Target: "#dock", Text: "ops"})
		}
		s.connects(t, true)
		s.catchesUp(t)
		if archive.TextLogs {
			s.hasNo(t, "#dock")
		} else {
			s.reads(t, "#dock", "ops")
		}
	})
}

func (s *awaySoju) sendsWithoutEcho(t *testing.T, name, text, shown string) time.Time {
	t.Helper()
	s.server.Join("wren", name)
	s.start(t)
	s.catchesUp(t)
	holds(t, "the channel", func() bool { return slices.Contains(s.server.Members(name), "silt") })
	s.server.HoldAnswers()
	if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, name).ID, Text: text, ClientTag: "one"}); err != nil {
		t.Fatal(err)
	}
	s.reads(t, name, shown)
	sent := s.room(t, name)[0]
	if !sent.Unconfirmed {
		t.Fatal("the message had an echo")
	}
	s.connects(t, false)
	s.server.ReleaseAnswers()
	return time.UnixMilli(int64(sent.Time))
}

func TestExpiryOnAnotherSojuHidesNothingFromTheFirst(t *testing.T) {
	for name, returned := range map[string]bool{"on the second": false, "after the return": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			both := inChannels("#quiet")
			first := sojuThatKeeps(t, &simnet.Archive{Live: true}, both)
			s := &awaySoju{server: first.server, archive: first.archive, path: first.path, network: first.network}
			s.start(t)
			s.catchesUp(t)
			s.server.Say("zeph", "#lounge", "seen")
			s.reads(t, "#lounge", "seen")
			now := time.Now()
			s.do(t, func(c *catchUp) {
				c.mark.Floor = domain.UnixMilli(now.Add(-time.Hour).UnixMilli())
				c.mark.Chats.Short = map[string]domain.UnixMilli{"#quiet": c.mark.Floor}
				c.write()
			})

			s.moves(t, sojuThatKeeps(t, nil, both))
			s.signsIn(t)
			s.isIn(t, "#quiet")
			first.server.Keep("#quiet", simnet.Archived{At: now.Add(-10 * time.Second), Nick: "wren", Text: "missed"})
			for _, text := range []string{"one", "two"} {
				s.server.Say("wren", "#quiet", text)
				rest(t.Context(), 5*time.Millisecond)
			}
			s.reads(t, "#quiet", "one", "two")
			if returned {
				first.server.HoldArchive()
				s.moves(t, first)
				s.signsIn(t)
			}
			s.keepsTheLast(t, 1)
			s.reads(t, "#quiet", "two")
			if returned {
				first.server.ReleaseArchive()
			} else {
				s.moves(t, first)
			}
			s.catchesUp(t)
			s.reads(t, "#quiet", "two", "missed")
		})
	}
}

func TestWhatExpiresStaysGoneWhenNothingIsSavedAfterIt(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		for _, text := range []string{"one", "two", "three", "four"} {
			s.server.Say("zeph", "#lounge", text)
			rest(t.Context(), 5*time.Millisecond)
		}
		s.reads(t, "#lounge", "one", "two", "three", "four")
		backlogtest.Alter(t, s.path, `CREATE TRIGGER crash BEFORE UPDATE ON soju_marks WHEN (SELECT expired FROM history_settings)>0 BEGIN SELECT RAISE(ABORT,'crashed'); END`)
		s.limits(t, 1)
		// The round can begin again and meet the crash.
		_ = s.expires(t)
		s.reads(t, "#lounge", "four")
		s.stop()
		backlogtest.Alter(t, s.path, `DROP TRIGGER crash`)
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "four")
	})
}

func TestWhatExpiresBeforeANewLookStaysGone(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		for _, text := range []string{"one", "two", "three", "four"} {
			s.server.Say("zeph", "#lounge", text)
			rest(t.Context(), 5*time.Millisecond)
		}
		s.reads(t, "#lounge", "one", "two", "three", "four")
		if archive.TextLogs {
			rest(t.Context(), 1100*time.Millisecond)
		}
		s.server.HoldArchive()
		backlogtest.Alter(t, s.path, `CREATE TRIGGER refuse BEFORE INSERT ON message_log WHEN NEW.text='five' BEGIN SELECT RAISE(ABORT,'refused'); END`)
		s.server.Say("zeph", "#lounge", "five")
		holds(t, "blabbrr to be behind", func() bool { caught, _ := s.state(t); return !caught })
		backlogtest.Alter(t, s.path, `CREATE TRIGGER crash BEFORE UPDATE ON soju_marks WHEN (SELECT expired FROM history_settings)>0 BEGIN SELECT RAISE(ABORT,'crashed'); END`)
		s.limits(t, 1)
		// The round can begin again and meet the crash.
		_ = s.expires(t)
		s.reads(t, "#lounge", "four")
		s.stop()
		backlogtest.Alter(t, s.path, `DROP TRIGGER crash; DROP TRIGGER refuse`)
		s.server.ReleaseArchive()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "four", "five")
	})
}

func TestNothingExpiresUntilItsPlaceInSojuIsSaved(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	texts := []string{"one", "two", "three", "four"}
	for _, text := range texts {
		s.server.Say("zeph", "#lounge", text)
		rest(t.Context(), 5*time.Millisecond)
	}
	s.reads(t, "#lounge", texts...)
	backlogtest.Alter(t, s.path, `CREATE TRIGGER refuse BEFORE UPDATE ON soju_marks WHEN NEW.at>OLD.at BEGIN SELECT RAISE(ABORT,'refused'); END`)
	s.limits(t, 1)
	if err := s.expires(t); err == nil {
		t.Error("the round went on")
	}
	s.reads(t, "#lounge", texts...)
	backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
	if err := s.expires(t); err != nil {
		t.Fatal(err)
	}
	s.reads(t, "#lounge", "four")
}

// Until a look at soju is through, soju can have messages from before live chat
// that are missing here.
func TestWhatExpiresFromLiveChatBeforeTheLookIsThroughStaysGone(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "seen")
		s.reads(t, "#lounge", "seen")
		pause := func() {
			if archive.TextLogs {
				rest(t.Context(), 1100*time.Millisecond)
			} else {
				rest(t.Context(), 5*time.Millisecond)
			}
		}
		s.limits(t, 2)
		backlogtest.Alter(t, s.path, `CREATE TRIGGER refuse BEFORE INSERT ON message_log WHEN NEW.text='refused' BEGIN SELECT RAISE(ABORT,'refused'); END`)
		var last []string
		for _, round := range []string{"first", "second"} {
			s.stop()
			pause()
			s.server.Say("zeph", "#lounge", "missed "+round)
			pause()
			s.server.HoldArchive()
			s.start(t)
			s.signsIn(t)
			s.do(t, func(c *catchUp) { c.giveUp() })
			s.server.Say("wren", "silt", "live "+round)
			pause()
			for i := range 4 {
				s.server.Say("zeph", "#lounge", fmt.Sprint(round, " ", i))
				pause()
			}
			if round == "second" {
				s.server.Say("zeph", "#lounge", "refused")
				pause()
				s.server.Say("wren", "silt", "live again")
				pause()
				for i := range 3 {
					s.server.Say("zeph", "#lounge", fmt.Sprint("last ", i))
					pause()
				}
				last = []string{"last 1", "last 2"}
			} else {
				last = []string{"first 2", "first 3"}
			}
			holds(t, "the live messages", func() bool {
				said := textsOf(s.room(t, "#lounge"))
				return len(said) > 0 && said[len(said)-1] == last[1]
			})
			if err := s.expires(t); err != nil {
				t.Fatal(err)
			}
			s.reads(t, "#lounge", last...)
			if round == "first" {
				s.server.Say("zeph", "#lounge", "expires after the restart")
				s.reads(t, "#lounge", append(last, "expires after the restart")...)
			}
		}
		s.stop()
		backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
		s.server.ReleaseArchive()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", append(last, "missed first", "missed second", "refused")...)
	})
}

func TestExpiryFromAnotherSojuIsNotNotedForThisOne(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#lounge", "seen")
	s.reads(t, "#lounge", "seen")
	s.do(t, func(c *catchUp) {
		c.expired("#lounge", history.SojuDeletion{Source: "another", Until: c.mark.At})
		if len(c.mark.Chats.Gone) > 0 {
			t.Errorf("the mark has %v", c.mark.Chats.Gone)
		}
		c.expired("#lounge", history.SojuDeletion{Source: c.mark.Source, Until: c.mark.At})
		if len(c.mark.Chats.Gone) != 1 {
			t.Errorf("the mark has %v", c.mark.Chats.Gone)
		}
	})
}
