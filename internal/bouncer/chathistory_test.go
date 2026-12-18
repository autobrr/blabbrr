package bouncer

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// A page the limit would end partway through one millisecond stops before
// it, so paging on by the time of the last line brings the rest.
func TestHistoryPagesKeepMillisecondsWhole(t *testing.T) {
	at := func(times ...domain.UnixMilli) []domain.Message {
		messages := make([]domain.Message, len(times))
		for i, time := range times {
			messages[i] = domain.Message{ID: domain.MessageID(i + 1), Time: time}
		}
		return messages
	}
	times := func(messages []domain.Message) []domain.UnixMilli {
		out := make([]domain.UnixMilli, len(messages))
		for i, m := range messages {
			out[i] = m.Time
		}
		return out
	}
	for _, tc := range []struct {
		name       string
		read       []domain.Message
		limit      int
		nearBefore bool
		want       []domain.UnixMilli
	}{
		{"a short page stays", at(1, 2), 3, true, []domain.UnixMilli{1, 2}},
		{"a cut between milliseconds stays", at(1, 2, 3), 2, true, []domain.UnixMilli{2, 3}},
		{"a cut inside a millisecond going back", at(2, 2, 2, 3), 3, true, []domain.UnixMilli{3}},
		{"a cut inside a millisecond going forward", at(1, 2, 2, 2), 3, false, []domain.UnixMilli{1}},
		{"a millisecond that fills the page going back", at(2, 2, 2, 2), 3, true, []domain.UnixMilli{2, 2, 2}},
		{"a millisecond that fills the page going forward", at(2, 2, 2, 2), 3, false, []domain.UnixMilli{2, 2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := times(wholeMilliseconds(tc.read, tc.limit, tc.nearBefore)); !slices.Equal(got, tc.want) {
				t.Fatalf("the page kept %v, want %v", got, tc.want)
			}
		})
	}
}
