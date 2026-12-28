package bouncer

import (
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (s *awaySoju) moves(t *testing.T, to *awaySoju) {
	t.Helper()
	s.server, s.archive = to.server, to.archive
	s.edit(t, to.server.Addr(), nil)
}

func TestADeletionLeavesOutTheTimesOfAnotherSoju(t *testing.T) {
	for name, caughtUp := range map[string]bool{"before the first look": false, "after the first look": true} {
		t.Run(name, func(t *testing.T) {
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				s := sojuThatKeeps(t, archive, nil)
				s.start(t)
				s.catchesUp(t)
				s.stop()
				fast := time.Now().Add(5 * time.Minute).Truncate(time.Second)
				s.server.Keep("wren", simnet.Archived{At: fast, Nick: "wren", Text: "from a fast clock"})
				s.start(t)
				s.catchesUp(t)
				s.reads(t, "wren", "from a fast clock")

				other := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: archive.TextLogs}, nil)
				other.server.Say("zeph", "#lounge", "old")
				if !caughtUp {
					other.server.HoldArchive()
				}
				s.moves(t, other)
				s.signsIn(t)
				if caughtUp {
					s.catchesUp(t)
				}
				s.deletes(t, "wren")
				s.server.ReleaseArchive()
				s.catchesUp(t)
				s.stop()
				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("wren", "silt", "missed")
				s.start(t)
				s.catchesUp(t)
				s.reads(t, "wren", "missed")
			})
		})
	}
}

func TestAMessageHeldForOneSojuSaysNothingAboutTheNext(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.stop()
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	s.server.SayBare(simnet.Bare{Source: "wren!wren@wren.sim", Target: "silt", Text: "from a fast clock", At: time.Now().Add(5 * time.Minute)})
	holds(t, "the message to wait for its place", func() bool {
		held := false
		s.do(t, func(c *catchUp) {
			held = c.hold != nil && slices.ContainsFunc(c.hold.entries, func(each heldEntry) bool { return each.chat == "wren" })
		})
		return held
	})
	s.moves(t, sojuThatKeeps(t, &simnet.Archive{Live: true}, nil))
	s.catchesUp(t)
	s.reads(t, "wren", "from a fast clock")
	s.deletes(t, "wren")
	s.stop()
	s.server.Say("wren", "silt", "missed")
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "wren", "missed")
}

func TestADeletionOnAnotherSojuHidesNothingFromTheFirst(t *testing.T) {
	for name, restarted := range map[string]bool{"connected": false, "restarted": true} {
		t.Run(name, func(t *testing.T) {
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				first := sojuThatKeeps(t, archive, nil)
				s := &awaySoju{server: first.server, archive: first.archive, path: first.path, network: first.network}
				s.start(t)
				s.catchesUp(t)
				s.server.Say("wren", "silt", "seen")
				s.reads(t, "wren", "seen")

				s.moves(t, sojuThatKeeps(t, nil, nil))
				s.signsIn(t)
				rest(t.Context(), 1100*time.Millisecond)
				first.server.Say("wren", "silt", "missed")
				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("wren", "silt", "on the second")
				s.reads(t, "wren", "seen", "on the second")
				if restarted {
					s.stop()
					s.start(t)
					s.signsIn(t)
				}
				s.deletes(t, "wren")

				s.moves(t, first)
				s.catchesUp(t)
				s.reads(t, "wren", "missed")

				s.deletes(t, "wren")
				s.stop()
				s.start(t)
				s.catchesUp(t)
				s.hasNo(t, "wren")
			})
		})
	}
}

func TestWhatWasDeletedStaysGoneAfterAVisitToAnotherSoju(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		first := sojuThatKeeps(t, archive, nil)
		s := &awaySoju{server: first.server, archive: first.archive, path: first.path, network: first.network}
		s.start(t)
		s.catchesUp(t)
		s.server.HoldArchive()
		s.server.DropConnections()
		s.signsIn(t)
		s.goesOnLive(t)
		rest(t.Context(), 1100*time.Millisecond)
		s.server.Say("wren", "silt", "seen before the look")
		s.reads(t, "wren", "seen before the look")
		var mark domain.UnixMilli
		s.do(t, func(c *catchUp) { mark = c.mark.At })
		if newest := s.room(t, "wren")[0].Time; mark >= newest {
			t.Fatalf("the mark %d is not behind %d", mark, newest)
		}
		s.moves(t, sojuThatKeeps(t, nil, nil))
		s.signsIn(t)
		s.deletes(t, "wren")
		first.server.ReleaseArchive()
		s.moves(t, first)
		s.catchesUp(t)
		s.hasNo(t, "wren")
	})
}

func TestAMessageDeletedBeforeTheFirstLookStaysGone(t *testing.T) {
	for name, moves := range map[string]bool{"on the first soju": false, "after a move": true} {
		t.Run(name, func(t *testing.T) {
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				s := sojuThatKeeps(t, archive, nil)
				if moves {
					next := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: archive.TextLogs}, nil)
					next.server.HoldArchive()
					s.start(t)
					s.catchesUp(t)
					s.moves(t, next)
				} else {
					s.server.HoldArchive()
					s.start(t)
				}
				s.signsIn(t)
				s.server.Say("zeph", "#lounge", "before")
				s.reads(t, "#lounge", "before")
				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("wren", "silt", "erased")
				s.reads(t, "wren", "erased")
				s.deletes(t, "wren")
				s.server.ReleaseArchive()
				s.catchesUp(t)
				s.hasNo(t, "wren")
				s.stop()
				s.start(t)
				s.catchesUp(t)
				s.hasNo(t, "wren")
				s.reads(t, "#lounge", "before")
			})
		})
	}
}
