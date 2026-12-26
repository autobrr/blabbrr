package ircconn

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type awaySink struct {
	Sink

	lines []Line
}

func (s *awaySink) Line(line Line) { s.lines = append(s.lines, line) }

func TestOnlyAWhoisOfTheSamePersonKeepsAnAwayReplyBack(t *testing.T) {
	long := strings.Repeat("a", 2*maxAwayReply)
	for name, test := range map[string]struct {
		pending *inquiry
		reasons []string
		want    int
	}{
		"nothing pending":      {nil, []string{"lunch", "lunch"}, 1},
		"a channel list":       {&inquiry{}, []string{"lunch"}, 1},
		"a whois of another":   {&inquiry{whois: domain.Fold("zeph")}, []string{"lunch"}, 1},
		"a whois of Mira":      {&inquiry{whois: domain.Fold("mira")}, []string{"lunch"}, 0},
		"a change after a lot": {nil, []string{long + "1", long + "2"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			sink := &awaySink{}
			s := &Session{sink: sink, wroteTo: map[string]*correspondent{domain.Fold("mira"): {wrote: time.Now()}}}
			if test.pending != nil {
				s.inquiries = []*inquiry{test.pending}
			}
			for _, reason := range test.reasons {
				s.onAwayReply(ircmsg.MakeMessage(nil, "irc.example", "301", "silt", "Mira", reason))
			}
			if len(sink.lines) != test.want || slices.ContainsFunc(sink.lines, func(line Line) bool { return len(line.Text) > maxAwayReply+len("…") }) {
				t.Errorf("%d replies gave %d lines, want %d: %+v", len(test.reasons), len(sink.lines), test.want, sink.lines)
			}
		})
	}
}
