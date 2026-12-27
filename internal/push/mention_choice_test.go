package push_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (r *relayRun) announce(t *testing.T, event domain.Event) {
	t.Helper()
	select {
	case r.events <- event:
	case <-t.Context().Done():
		t.Fatal("the push service stopped reading events")
	}
	synctest.Wait()
}

func (r *relayRun) choose(t *testing.T, buffer domain.Buffer, announced bool) {
	t.Helper()
	r.mu.Lock()
	r.buffers[buffer.ID] = buffer
	r.mu.Unlock()
	if announced {
		r.announce(t, domain.BufferChanged{Buffer: buffer})
	}
}

func (r *relayRun) received(t *testing.T, owner phone) []string {
	t.Helper()
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	var bodies []string
	for _, request := range r.requests {
		bodies = append(bodies, owner.read(t, request.body).Body)
	}
	r.requests = nil
	return bodies
}

func TestAChangedMentionChoiceStopsPendingAlertsForGood(t *testing.T) {
	invite := mention(5, 2, "mira", "You are invited to #attic.")
	invite.Message.Origin.Command = "INVITE"
	for name, tc := range map[string]struct {
		kind    domain.BufferKind
		pending []domain.MessageAppended
		want    string
	}{
		"private chat":                      {domain.BufferQuery, []domain.MessageAppended{mention(6, 2, "zeph", "hi")}, ""},
		"network notice":                    {domain.BufferServer, []domain.MessageAppended{mention(6, 2, "HelpServ", "reader: a memo")}, ""},
		"network notice after an invite":    {domain.BufferServer, []domain.MessageAppended{invite, mention(6, 2, "HelpServ", "reader: a memo")}, invite.Message.Text},
		"network notice before the invite":  {domain.BufferServer, []domain.MessageAppended{mention(4, 2, "HelpServ", "reader: a memo"), invite}, invite.Message.Text},
		"network notices around the invite": {domain.BufferServer, []domain.MessageAppended{mention(4, 2, "HelpServ", "reader: a memo"), invite, mention(6, 2, "HelpServ", "reader: again")}, invite.Message.Text},
	} {
		for _, announced := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := relay(t, 201, 201, 201)
					defer r.stop()
					owner := newPhone(t)
					if err := r.notifier.Register(t.Context(), owner.device(relayAddress)); err != nil {
						t.Fatal(err)
					}
					room := domain.Buffer{ID: 2, Name: "zeph", Kind: tc.kind}
					r.choose(t, room, false)
					began := time.Now()
					for _, line := range tc.pending {
						r.announce(t, line)
					}
					advance(t, time.Second)
					room.MentionsThrough, room.MentionsExcluded = 6, true
					r.choose(t, room, announced)
					advance(t, time.Second)
					room.MentionsExcluded = false
					r.choose(t, room, announced)
					advance(t, 10*time.Second)
					got := r.received(t, owner)
					if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || got[0] != tc.want || r.times[0].Sub(began) != 3*time.Second) {
						t.Fatalf("the phone got %q, want %q", got, tc.want)
					}
					r.say(t, mention(7, 2, "zeph", "a fresh line"))
					if got := r.received(t, owner); len(got) != 1 || got[0] != "a fresh line" {
						t.Fatalf("after the change the phone got %q", got)
					}
				})
			})
		}
	}
}

func TestALineSentWhileAChatIsExcludedNeverAlertsLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 201)
		defer r.stop()
		owner := newPhone(t)
		if err := r.notifier.Register(t.Context(), owner.device(relayAddress)); err != nil {
			t.Fatal(err)
		}
		desktop, stop := r.notifier.Listen()
		defer stop()
		room := domain.Buffer{ID: 2, Name: "zeph", Kind: domain.BufferQuery, MentionsExcluded: true}
		r.choose(t, room, true)
		hidden := mention(3, 2, "zeph", "hi")
		hidden.Message.Highlight = false
		r.announce(t, hidden)
		room.MentionsExcluded, room.MentionsThrough = false, 3
		r.choose(t, room, true)
		advance(t, 10*time.Second)
		if got := r.received(t, owner); len(got) != 0 || len(desktop) != 0 {
			t.Fatalf("an old line alerted: %q and %d on the desktop", got, len(desktop))
		}
	})
}

func TestAnInvitationOutlivesAFailedPushForAnExcludedNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 503, 201)
		defer r.stop()
		owner := newPhone(t)
		if err := r.notifier.Register(t.Context(), owner.device(relayAddress)); err != nil {
			t.Fatal(err)
		}
		room := domain.Buffer{ID: 2, Name: "*", Kind: domain.BufferServer}
		r.choose(t, room, false)
		invite := mention(5, 2, "mira", "You are invited to #attic.")
		invite.Message.Origin.Command = "INVITE"
		r.announce(t, invite)
		r.say(t, mention(6, 2, "HelpServ", "reader: a memo"))
		room.MentionsExcluded, room.MentionsThrough = true, 6
		r.choose(t, room, true)
		advance(t, 30*time.Second)
		if got := r.received(t, owner); len(got) != 2 || got[0] != "reader: a memo" || got[1] != invite.Message.Text {
			t.Fatalf("the phone got %q", got)
		}
	})
}
