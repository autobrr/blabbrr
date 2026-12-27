package bouncer

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func inChannels(names ...string) func(*domain.NetworkConfig) {
	return func(network *domain.NetworkConfig) {
		for _, name := range names {
			network.Channels = append(network.Channels, domain.ChannelConfig{Name: name})
		}
	}
}

func (s *awaySoju) isIn(t *testing.T, names ...string) {
	t.Helper()
	holds(t, "the channels", func() bool {
		return !slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(s.server.Members(name), "silt") })
	})
}

func TestDeletingAChannelLeavesTheOneWithTheSameFileName(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, inChannels("#a/b", "#a-b"))
		for _, name := range []string{"#a/b", "#a-b"} {
			s.server.Join("wren", name)
		}
		s.start(t)
		s.catchesUp(t)
		s.isIn(t, "#a/b", "#a-b")
		s.server.Say("wren", "#a/b", "slash")
		s.server.Say("wren", "#a-b", "dash")
		s.reads(t, "#a/b", "slash")
		s.reads(t, "#a-b", "dash")
		s.stop()
		want := []string{"dash"}
		if !archive.TextLogs {
			s.server.Say("wren", "#a-b", "missed")
			want = append(want, "missed")
		}
		s.server.HoldArchive()
		s.start(t)
		s.signsIn(t)
		s.isIn(t, "#a/b", "#a-b")
		s.server.Say("wren", "#a-b", "held")
		holds(t, "the held message", func() bool { _, held := s.state(t); return held > 0 })
		s.deletes(t, "#a/b")
		s.do(t, func(c *catchUp) {
			if c.hold != nil && !slices.ContainsFunc(c.hold.entries, func(each heldEntry) bool { return each.line.Text == "held" }) {
				t.Error("the held message of the other channel is gone")
			}
		})
		s.server.ReleaseArchive()
		s.catchesUp(t)
		s.reads(t, "#a-b", append(want, "held")...)
		s.hasNo(t, "#a/b")
	})
}

func TestYourOwnDeletedMessageStaysGoneUnderTheNameOfItsLog(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, inChannels("#a/b"))
	sent := s.sendsWithoutEcho(t, "#a/b", "bye", "bye")
	s.archive.Chats["#a-b"][0].At = sent.Add(2 * time.Second)
	s.deletes(t, "#a/b")
	s.connects(t, true)
	s.catchesUp(t)
	s.hasNo(t, "#a/b")
	s.hasNo(t, "#a-b")
}

func TestARawMessageStaysHiddenUnderTheNameOfItsLog(t *testing.T) {
	for _, raw := range []string{"PRIVMSG wren/off :a secret", "NOTICE wren/off :a secret", "PRIVMSG wren/off :\x01ACTION whispers\x01"} {
		inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
			staysHidden(t, archive, raw)
		})
	}
}

func staysHidden(t *testing.T, archive *simnet.Archive, raw string) {
	s := sojuThatKeeps(t, archive, nil)
	s.server.Join("wren/off", "#lounge")
	s.start(t)
	s.catchesUp(t)
	if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "#lounge").ID, Text: "/quote " + raw, ClientTag: "raw"}); err != nil {
		t.Fatal(err)
	}
	holds(t, "the hidden message", func() bool {
		hidden := 0
		s.do(t, func(c *catchUp) { hidden = len(c.mark.Chats.Hidden) })
		return hidden == 1
	})
	s.stop()
	s.start(t)
	s.catchesUp(t)
	s.hasNo(t, "wren/off")
	s.hasNo(t, "wren-off")
}

func TestAMessageFromAWrongClockHidesNoLaterOne(t *testing.T) {
	ahead := time.Now().Add(24 * time.Hour)
	for name, removes := range map[string]func(*testing.T, *awaySoju){
		"a held message": func(t *testing.T, s *awaySoju) {
			s.do(t, func(c *catchUp) {
				c.startHold()
				line := loungeLine("from tomorrow", ahead)
				line.Target, line.Nick = "wren", "wren"
				s.receives(line)
			})
			s.deletes(t, "wren")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
			s.start(t)
			s.catchesUp(t)
			s.server.Say("wren", "silt", "seen")
			s.reads(t, "wren", "seen")
			removes(t, s)
			s.stop()
			s.server.Say("wren", "silt", "missed")
			s.start(t)
			s.catchesUp(t)
			s.reads(t, "wren", "missed")
		})
	}
}

func TestAPartFromAWrongClockHidesNoLaterMessage(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, inChannels("#dock"))
	s.server.Join("wren", "#dock")
	s.start(t)
	s.catchesUp(t)
	s.isIn(t, "#dock")
	s.server.Say("wren", "#dock", "seen")
	s.reads(t, "#dock", "seen")
	s.server.HoldParts()
	s.deletes(t, "#dock")
	s.do(t, func(*catchUp) {
		s.receives(ircconn.Line{Kind: domain.KindPart, Target: "#dock", Nick: "silt", Self: true, Left: true, Time: time.Now().Add(24 * time.Hour)})
	})
	if err := s.b.Join(t.Context(), s.id, "#dock", ""); err != nil {
		t.Fatal(err)
	}
	s.stop()
	s.server.Say("wren", "#dock", "missed")
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#dock", "missed")
}

func TestAnEqualMessageFromAFullSecondIsMissedToo(t *testing.T) {
	for _, held := range []bool{true, false} {
		for _, stored := range []bool{true, false} {
			t.Run(fmt.Sprintf("held %v, live one stored %v", held, stored), func(t *testing.T) {
				t.Parallel()
				s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
				s.start(t)
				s.catchesUp(t)
				s.stop()
				second := time.Now().Add(time.Second).Truncate(time.Second)
				rest(t.Context(), time.Until(second))
				s.server.Keep("#lounge", simnet.Archived{At: second, Nick: "zeph", Text: "ok"})
				s.server.HoldArchive()
				s.start(t)
				s.signsIn(t)
				s.do(t, func(c *catchUp) {
					if !held {
						c.giveUp()
					}
					live := loungeLine("ok", second.Add(500*time.Millisecond))
					live.User = "zeph@zeph.sim"
					if stored {
						s.server.Keep("#lounge", simnet.Archived{At: live.Time, Nick: "zeph", Text: "ok"})
					}
					s.receives(live)
				})
				s.server.ReleaseArchive()
				s.catchesUp(t)
				s.reads(t, "#lounge", "ok", "ok")
			})
		}
	}
}

func TestAJoinBringsBackNoOldChat(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		for _, nick := range []string{"wren", "oak", "elm"} {
			s.server.Keep(nick, simnet.Archived{At: time.Now().AddDate(0, 0, -9), Nick: nick, Text: "old"})
		}
		s.server.Keep("#lounge", simnet.Archived{At: time.Now(), Nick: "silt", Command: "JOIN"})
		s.start(t)
		s.catchesUp(t)
		s.stop()
		s.server.Keep("wren", simnet.Archived{At: time.Now(), Nick: "wren", Text: "missed"})
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "wren", "missed")
		s.hasNo(t, "oak")
		s.hasNo(t, "elm")
	})
}

func (s *awaySoju) lacks(t *testing.T, chat string, want bool) {
	t.Helper()
	for _, when := range []string{"after the look", "after a restart"} {
		s.do(t, func(c *catchUp) {
			since, short := c.mark.Chats.Short[chat]
			if short != want || len(c.mark.Chats.Short) > 1 || short && since > c.mark.At {
				t.Errorf("%s: %+v, want %q to be incomplete: %v", when, c.mark, chat, want)
			}
		})
		s.stop()
		s.start(t)
		s.catchesUp(t)
	}
}

func TestACatchUpKnowsWhenSojuCannotNameEveryChat(t *testing.T) {
	for _, tied := range []int{999, 1001} {
		inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
			s := sojuThatKeeps(t, archive, nil)
			s.start(t)
			s.catchesUp(t)
			s.stop()
			moment := time.Now().Truncate(time.Second)
			for i := range tied {
				name := fmt.Sprint("friend", i)
				s.server.Keep(name, simnet.Archived{At: moment, Nick: name, Command: "TOPIC", Text: "no message"})
			}
			s.start(t)
			s.catchesUp(t)
			s.lacks(t, "", tied > 1000)
		})
	}
}

func TestACatchUpKnowsWhenSojuCannotHandOutAWholeSecond(t *testing.T) {
	for _, tied := range []int{90, 150, 250} {
		inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
			archive.Page = 100
			s := sojuThatKeeps(t, archive, nil)
			s.start(t)
			s.catchesUp(t)
			s.stop()
			moment := time.Now().Truncate(time.Second)
			for i := range tied {
				s.server.Keep("#lounge", simnet.Archived{At: moment, Nick: "zeph", Text: strconv.Itoa(i)})
			}
			s.server.Keep("#lounge", simnet.Archived{At: moment.Add(time.Second), Nick: "zeph", Text: "after"})
			s.start(t)
			s.catchesUp(t)
			want := make([]string, 0, tied+1)
			for i := range tied {
				if tied <= 190 || i < 90 || i >= tied-100 {
					want = append(want, strconv.Itoa(i))
				}
			}
			s.reads(t, "#lounge", append(want, "after")...)
			s.lacks(t, "#lounge", tied > archive.Page)
		})
	}
}

func TestTextLogsWithYourAddressBringNothingTwice(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true, AddsYou: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#lounge", "theirs")
	s.reads(t, "#lounge", "theirs")
	if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "#lounge").ID, Text: "yours", ClientTag: "one"}); err != nil {
		t.Fatal(err)
	}
	s.reads(t, "#lounge", "theirs", "yours")
	s.stop()
	s.server.Say("zeph", "#lounge", "missed")
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#lounge", "theirs", "yours", "missed")
}

func TestADeletedChannelStaysOutOfTheOneWithTheSameFileName(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, inChannels("#a/b", "#a-b"))
		for _, name := range []string{"#a/b", "#a-b"} {
			s.server.Join("wren", name)
		}
		s.start(t)
		s.catchesUp(t)
		s.isIn(t, "#a/b", "#a-b")
		s.server.Say("wren", "#a/b", "slash")
		s.server.Say("wren", "#a-b", "dash")
		s.reads(t, "#a/b", "slash")
		s.reads(t, "#a-b", "dash")
		said := make(map[string]time.Time)
		for _, name := range []string{"#a/b", "#a-b"} {
			for _, message := range s.room(t, name) {
				said[message.Text] = time.UnixMilli(int64(message.Time)).Truncate(time.Second)
			}
		}
		if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "#a/b").ID, Text: "/quote PRIVMSG @#a-b :a secret", ClientTag: "raw"}); err != nil {
			t.Fatal(err)
		}
		holds(t, "the hidden message", func() (hidden bool) {
			s.do(t, func(c *catchUp) { hidden = len(c.mark.Chats.Hidden) > 0 })
			return hidden
		})
		s.deletes(t, "#a-b")
		for range 2 {
			s.stop()
			s.server.HoldArchive()
			s.start(t)
			s.signsIn(t)
			if archive.TextLogs {
				for text, at := range said {
					s.server.SayBare(simnet.Bare{Source: "wren", Target: "#a/b", Text: text, At: at, Replayed: true})
				}
			}
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.reads(t, "#a/b", "slash")
			s.hasNo(t, "#a-b")
		}
		rest(t.Context(), 1100*time.Millisecond)
		s.stop()
		s.server.Say("wren", "#a/b", "missed")
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#a/b", "slash", "missed")
	})
}
