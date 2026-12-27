package bouncer

import (
	"bytes"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// goesBackBeforeMarks takes the closed database back to before blabbrr saved
// how far it is caught up with soju. The next start upgrades it again.
func (s *awaySoju) goesBackBeforeMarks(t *testing.T) {
	t.Helper()
	rest(t.Context(), 1100*time.Millisecond)
	backlogtest.Alter(t, s.path, `DROP TABLE soju_marks; DELETE FROM migrations WHERE script='044_soju_marks.sql'`)
}

func (s *awaySoju) removesDeleted(t *testing.T) {
	t.Helper()
	if err := s.b.removeDeleted(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (s *awaySoju) replays(nick, text string, at time.Time) {
	s.server.SayBare(simnet.Bare{Source: nick, Target: "silt", Text: text, At: at, Replayed: true})
}

func TestAChatDeletedBeforeTheUpgradeStaysGone(t *testing.T) {
	for name, test := range map[string]struct {
		after      string
		unfinished bool
	}{"with nothing after it": {}, "with a line after it": {after: "still here"}, "with its removal unfinished": {unfinished: true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				s := sojuThatKeeps(t, archive, nil)
				s.start(t)
				s.catchesUp(t)
				lounge := []string{"before"}
				s.server.Say("zeph", "#lounge", "before")
				s.reads(t, "#lounge", lounge...)
				s.server.Say("wren", "silt", "erased")
				s.reads(t, "wren", "erased")
				s.deletes(t, "wren")
				if !test.unfinished {
					s.removesDeleted(t)
				}
				if test.after != "" {
					lounge = append(lounge, test.after)
					s.server.Say("zeph", "#lounge", test.after)
					s.reads(t, "#lounge", lounge...)
				}
				s.stop()
				s.goesBackBeforeMarks(t)

				s.start(t)
				s.catchesUp(t)
				s.hasNo(t, "wren")
				s.server.DropConnections()
				s.signsIn(t)
				s.catchesUp(t)
				s.server.Say("zeph", "#lounge", "live")
				s.reads(t, "#lounge", append(lounge, "live")...)
				s.hasNo(t, "wren")

				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("wren", "silt", "good to see you")
				s.reads(t, "wren", "good to see you")
				for range 2 {
					s.stop()
					s.start(t)
					s.catchesUp(t)
				}
				s.reads(t, "wren", "good to see you")
			})
		})
	}
}

func TestAnUpgradeBringsWhatWasMissedAlthoughAChatWasDeleted(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "before")
		s.reads(t, "#lounge", "before")
		s.server.Say("moss", "silt", "closed")
		s.reads(t, "moss", "closed")
		if _, err := s.b.CloseChats(t.Context(), []domain.ChatState{s.buffer(t, "moss").ChatState()}); err != nil {
			t.Fatal(err)
		}
		s.server.Say("wren", "silt", "erased")
		s.reads(t, "wren", "erased")
		s.deletes(t, "wren")
		s.removesDeleted(t)
		s.stop()
		s.goesBackBeforeMarks(t)
		s.server.Say("zeph", "#lounge", "missed")
		s.server.Say("moss", "silt", "missed")
		s.server.Notice("oak", "silt", "a missed notice")
		at := time.Now().Truncate(time.Second)
		for _, nick := range []string{"lark", "wren"} {
			s.server.Keep(nick, simnet.Archived{At: at, Nick: nick, Text: "missed"})
		}

		s.server.HoldArchive()
		s.start(t)
		s.signsIn(t)
		s.replays("lark", "missed", at)
		s.server.ReleaseArchive()
		s.catchesUp(t)
		s.replays("wren", "missed", at)
		for range 2 {
			s.reads(t, "#lounge", "before", "missed")
			s.reads(t, "moss", "closed", "missed")
			s.reads(t, "lark", "missed")
			s.reads(t, "wren", "missed")
			s.reads(t, domain.ServerBufferName, "a missed notice")
			s.stop()
			s.start(t)
			s.catchesUp(t)
		}
	})
}

func TestAnUpgradeBringsAMissedChatWhenNothingWasDeleted(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "before")
		s.reads(t, "#lounge", "before")
		s.stop()
		s.goesBackBeforeMarks(t)
		s.server.Say("oak", "silt", "missed")
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "oak", "missed")
		buffers, err := s.b.reader.Buffers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(buffers, func(each domain.Buffer) bool { return each.Name == "oak" && each.Unread == 1 }) {
			t.Errorf("the missed chat is not unread: %+v", buffers)
		}
	})
}

func TestAnUpgradeCountsWhatItCannotTellFromADeletedMessage(t *testing.T) {
	for _, deletes := range []bool{false, true} {
		t.Run(map[bool]string{false: "nothing deleted", true: "a chat deleted"}[deletes], func(t *testing.T) {
			t.Parallel()
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				s := sojuThatKeeps(t, archive, nil)
				var logged bytes.Buffer
				s.log = zerolog.New(zerolog.SyncWriter(&logged)).Level(zerolog.InfoLevel)
				s.start(t)
				s.catchesUp(t)
				s.server.Say("zeph", "#lounge", "before")
				s.reads(t, "#lounge", "before")
				if deletes {
					s.server.Say("wren", "silt", "erased")
					s.reads(t, "wren", "erased")
					s.deletes(t, "wren")
					s.removesDeleted(t)
				}
				s.stop()
				s.goesBackBeforeMarks(t)
				logged.Reset()
				for _, text := range []string{"hello there", "anyone home?"} {
					s.server.Say("oak", "silt", text)
				}
				s.start(t)
				s.catchesUp(t)
				want := []string{"hello there", "anyone home?"}
				if deletes {
					s.hasNo(t, "oak")
					s.hasNo(t, "wren")
					want = nil
				} else {
					s.reads(t, "oak", want...)
				}
				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("oak", "silt", "are you there?")
				s.reads(t, "oak", append(want, "are you there?")...)
				s.stop()
				counted := 0
				for line := range strings.Lines(logged.String()) {
					var entry struct {
						Message  string `json:"message"`
						Messages int    `json:"messages"`
					}
					if err := json.Unmarshal([]byte(line), &entry); err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(entry.Message, "could have been deleted here before the upgrade") {
						continue
					}
					counted += entry.Messages
					for _, private := range []string{"oak", "wren", "hello", "home", "erased"} {
						if strings.Contains(line, private) {
							t.Errorf("the log tells %q: %s", private, line)
						}
					}
				}
				// The deleted message counts too. Nothing tells it from the others.
				if left := map[bool]int{true: 3}[deletes]; counted != left {
					t.Errorf("the log counts %d messages, want %d:\n%s", counted, left, logged.String())
				}
			})
		})
	}
}
