package bouncer

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestMissedMessagesSayWhenTheirAudienceIsUnknown(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "@#lounge", "live secret")
		s.server.Say("zeph", "#lounge", "live")
		s.server.Say("zeph", "silt", "live and private")
		s.reads(t, "#lounge", "@#lounge: live secret", "live")
		s.reads(t, "zeph", "live and private")
		s.stop()
		s.server.Say("zeph", "@#lounge", "missed secret")
		s.server.Say("zeph", "#lounge", "missed")
		s.server.Say("zeph", "silt", "missed and private")
		var want []string
		missed := "@#lounge: missed secret"
		if archive.TextLogs {
			missed = "missed secret"
			want = []string{missed, "missed"}
		}
		for range 2 {
			s.start(t)
			s.catchesUp(t)
			s.reads(t, "#lounge", "@#lounge: live secret", "live", missed, "missed")
			s.reads(t, "zeph", "live and private", "missed and private")
			if got := unknownAudiences(s.room(t, "#lounge")); !slices.Equal(got, want) {
				t.Errorf("the audience is unknown of %q, want %q", got, want)
			}
			if got := unknownAudiences(s.room(t, "zeph")); len(got) != 0 {
				t.Errorf("the audience of private messages is unknown: %q", got)
			}
			s.stop()
		}
		s.start(t)
		s.catchesUp(t)
		heard := hears(t, s.server)
		room := s.room(t, "#lounge")
		repliesTo(t, s.b, heard, room[0], "@#lounge")
		repliesTo(t, s.b, heard, room[1], "#lounge")
		if archive.TextLogs {
			refusesReplies(t, s.b, heard, room[2])
			refusesReplies(t, s.b, heard, room[3])
		} else {
			repliesTo(t, s.b, heard, room[2], "@#lounge")
			repliesTo(t, s.b, heard, room[3], "#lounge")
		}
	})
}
