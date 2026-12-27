package bouncer

import (
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (s *awaySoju) bringsOld(t *testing.T) {
	t.Helper()
	if _, err := s.b.BringOldMessages(t.Context(), s.id); err != nil {
		t.Fatal(err)
	}
}

func (s *awaySoju) hasOld(t *testing.T) {
	t.Helper()
	holds(t, "the old messages", func() bool {
		job, err := s.b.reader.SojuJob(t.Context(), s.id)
		if err != nil {
			t.Fatal(err)
		}
		return job.State == domain.SojuDone
	})
}

func TestOldMessagesOfADeletedChatStayInSoju(t *testing.T) {
	for name, test := range map[string]struct{ before, restarts bool }{
		"deleted long before":                {before: true},
		"deleted long before, restarted":     {before: true, restarts: true},
		"deleted before its turn":            {},
		"deleted before its turn, restarted": {restarts: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				s := sojuThatKeeps(t, archive, nil)
				for _, chat := range []string{"wren", "zeph"} {
					s.server.Keep(chat, simnet.Archived{At: time.Now().Add(-time.Hour), Nick: chat, Text: "old"})
				}
				s.start(t)
				s.catchesUp(t)
				s.server.Say("wren", "silt", "seen")
				s.reads(t, "wren", "seen")
				if test.before {
					s.deletes(t, "wren")
					rest(t.Context(), 1100*time.Millisecond)
					s.do(t, func(c *catchUp) {
						c.newest += 10 * catchUpOverlap
						c.mark.At = c.newest
						c.write()
					})
				} else {
					s.server.HoldArchive()
				}
				if test.restarts && test.before {
					s.stop()
					s.start(t)
					s.catchesUp(t)
				}
				s.bringsOld(t)
				if !test.before {
					holds(t, "the job to ask", func() bool {
						job, err := s.b.reader.SojuJob(t.Context(), s.id)
						return err == nil && job.State == domain.SojuFetching
					})
					s.deletes(t, "wren")
					if test.restarts {
						s.stop()
						s.start(t)
					}
					s.server.ReleaseArchive()
				}
				s.hasOld(t)
				s.hasNo(t, "wren")
				s.reads(t, "zeph", "old")
				rest(t.Context(), 1100*time.Millisecond)
				s.server.Say("wren", "silt", "new")
				s.reads(t, "wren", "new")
			})
		})
	}
}

func TestOldMessagesOfADeletedChannelStayOutOfTheOneInItsFile(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, inChannels("#a/b", "#a-b"))
		for _, name := range []string{"#a/b", "#a-b"} {
			s.server.Join("wren", name)
			s.server.Keep(name, simnet.Archived{At: time.Now().Add(-time.Hour), Nick: "wren", Text: "old " + name})
		}
		s.start(t)
		s.catchesUp(t)
		s.isIn(t, "#a/b", "#a-b")
		s.server.Say("wren", "#a-b", "seen")
		s.reads(t, "#a-b", "seen")
		s.deletes(t, "#a-b")
		rest(t.Context(), 1100*time.Millisecond)
		s.server.Say("wren", "#a/b", "after")
		s.reads(t, "#a/b", "after")
		s.bringsOld(t)
		s.hasOld(t)
		s.hasNo(t, "#a-b")
		want := []string{"old #a/b", "after"}
		if archive.TextLogs {
			want = want[1:]
		}
		s.reads(t, "#a/b", want...)
		job, err := s.b.reader.SojuJob(t.Context(), s.id)
		if err != nil || job.Partial != archive.TextLogs {
			t.Errorf("the job ended as %+v, %v", job, err)
		}
	})
}

func TestAMoveWithOldMessagesLeavesADeletedChatInSoju(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		archive.Chats = map[string][]simnet.Archived{
			"wren": oldLines(2, "wren", time.Now().Add(-90*24*time.Hour), "old %d"),
			"zeph": oldLines(2, "zeph", time.Now().Add(-90*24*time.Hour), "old %d"),
		}
		m := startAway(t, archive, waitLimit)
		m.server.Say("wren", "silt", "seen")
		m.reads(t, "wren", "seen")
		m.deletes(t, "wren")
		m.old = true
		m.moves(t)
		m.hasNo(t, "wren")
		m.reads(t, "zeph", "old 0", "old 1")
	})
}
