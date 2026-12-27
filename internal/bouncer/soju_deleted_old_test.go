package bouncer

import (
	"strconv"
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

// forgetsGone lets the network go on until only the time of the deletion is
// left, as it is after a few minutes.
func (s *awaySoju) forgetsGone(t *testing.T) {
	t.Helper()
	s.do(t, func(c *catchUp) {
		c.newest += 10 * catchUpOverlap
		c.mark.At = c.newest
		clear(c.mark.Chats.Gone)
		c.write()
	})
}

func TestAMoveLeavesADeletedDetachedChannelInSoju(t *testing.T) {
	for name, test := range map[string]struct {
		crowd int
		later []string
	}{
		"nothing new":              {crowd: 1},
		"later messages":           {crowd: 1, later: []string{"later"}},
		"more than soju hands out": {crowd: 12, later: []string{"later"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				archive.Page = 4
				m := startAway(t, archive, waitLimit)
				m.server.Detach("#quiet")
				old := time.Now().Add(-time.Hour).Truncate(time.Second)
				for i := range test.crowd {
					m.server.Keep("#quiet", simnet.Archived{At: old, Nick: "fern", Text: strconv.Itoa(i)})
				}
				m.bringsOldMessages(t)
				m.hasOldMessages(t)
				if len(m.room(t, "#quiet")) == 0 {
					t.Fatal("the detached channel has no old messages")
				}
				m.deletes(t, "#quiet")
				rest(t.Context(), 1100*time.Millisecond)
				m.forgetsGone(t)
				m.stop()
				for _, text := range test.later {
					m.server.Say("fern", "#quiet", text)
				}
				m.start(t)
				m.catchesUp(t)
				m.moves(t)
				if len(test.later) == 0 {
					m.hasNo(t, "#quiet")
				}
				m.reads(t, "#quiet", test.later...)
			})
		})
	}
}

func TestAMoveKeepsADeletedChannelOutOfTheDetachedOneInItsFile(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		archive.Detached = []string{"#a/b"}
		m := startAway(t, archive, waitLimit, "#a-b")
		m.isIn(t, "#a-b")
		m.bringsOldMessages(t)
		m.hasOldMessages(t)
		m.server.Join("wren", "#a-b")
		m.server.Say("wren", "#a/b", "missed")
		m.server.Say("wren", "#a-b", "seen")
		m.reads(t, "#a-b", "seen")
		m.deletes(t, "#a-b")
		rest(t.Context(), 1100*time.Millisecond)
		m.forgetsGone(t)
		m.server.Say("wren", "#a/b", "after")
		m.moves(t)
		m.hasNo(t, "#a-b")
		want := []string{"missed", "after"}
		if archive.TextLogs {
			want = want[1:]
		}
		m.reads(t, "#a/b", want...)
		job, err := m.b.reader.SojuJob(t.Context(), m.id)
		if err != nil || job.Partial != archive.TextLogs {
			t.Errorf("the job ended as %+v, %v", job, err)
		}
	})
}
