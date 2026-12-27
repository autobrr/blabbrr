package ircconn_test

import (
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type ledger struct {
	*recorder
	mu      guard.Mutex
	waiting []func(bool)
}

func (l *ledger) Line(line ircconn.Line) {
	if line.Settled != nil {
		l.mu.Lock()
		l.waiting = append(l.waiting, line.Settled)
		l.mu.Unlock()
	}
	l.recorder.Line(line)
}

func (l *ledger) save() { l.settle(true) }

func (l *ledger) settle(saved bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, call := range l.waiting {
		call(saved)
	}
	l.waiting = nil
}

func (l *ledger) holds(count int) func() bool {
	return func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.waiting) == count
	}
}

func throughSoju(t *testing.T, lacks ...string) (*simnet.Server, *ircconn.Session, *recorder, *ledger) {
	t.Helper()
	server := startNetwork(t, simnet.Options{Receipts: true, Lacks: lacks})
	server.Join("zeph", "#chat")
	sink := newRecorder()
	saved := &ledger{recorder: sink}
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}, Timing: fastTiming, Receipts: true}, saved)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
	return server, session, sink, saved
}

func eventually(t *testing.T, what string, happened func() bool) {
	t.Helper()
	expired := time.After(waitLimit)
	for tick := time.Tick(time.Millisecond); !happened(); {
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func confirms(server *simnet.Server, want ...string) func() bool {
	return func() bool { return slices.Equal(server.Confirmed(), want) }
}

func heardFrom(sink *recorder, nick string) []string {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	var heard []string
	for _, line := range sink.lines {
		if line.Nick == nick && line.Kind.Conversational() {
			heard = append(heard, line.Text)
		}
	}
	return heard
}

func heardLine(sink *recorder, text string) ircconn.Line {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return sink.lines[slices.IndexFunc(sink.lines, func(line ircconn.Line) bool { return line.Text == text })]
}

func TestSojuGetsAReceiptOnceTheMessageIsSaved(t *testing.T) {
	server, session, _, saved := throughSoju(t)
	server.Say("zeph", "#chat", "one")
	server.Say("zeph", "#chat", "two")
	eventually(t, "both messages", saved.holds(2))
	if err := session.CaughtUp(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
	if early := server.Confirmed(); len(early) > 0 {
		t.Fatalf("confirmed %q before they were saved", early)
	}
	saved.save()
	eventually(t, "the receipts", confirms(server, "one", "two"))
}

func TestSojuGetsAReceiptForYourOwnMessageOnceItIsSaved(t *testing.T) {
	server, session, _, saved := throughSoju(t)
	saving, release := make(chan struct{}), make(chan struct{})
	sent := make(chan error, 1)
	go func() {
		_, err := session.Say(t.Context(), "#chat", "mine", ircconn.SayOptions{Sent: func(ircconn.Line) error {
			close(saving)
			<-release
			return nil
		}})
		select {
		case sent <- err:
		case <-t.Context().Done():
		}
	}()
	<-saving
	server.Say("zeph", "#chat", "after yours")
	eventually(t, "the next message", saved.holds(1))
	saved.save()
	<-time.After(100 * time.Millisecond)
	if early := server.Confirmed(); len(early) > 0 {
		t.Fatalf("confirmed %q past a message that was not saved yet", early)
	}
	close(release)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	eventually(t, "the receipts", confirms(server, "mine", "after yours"))
}

func TestWhatSojuRepeatsAfterALostConnectionShowsOnce(t *testing.T) {
	server, session, sink, saved := throughSoju(t, "batch")
	second := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	at := func(offset time.Duration) string { return second.Add(offset).Format("2006-01-02T15:04:05.000Z") }
	say := func(text string, tags map[string]string) { server.SayTagged("zeph", "silt", text, tags) }
	say("confirmed", map[string]string{"time": at(0)})
	eventually(t, "the first message", saved.holds(1))
	saved.save()
	eventually(t, "its receipt", confirms(server, "confirmed"))
	say("ok", map[string]string{"time": at(300 * time.Millisecond)})
	eventually(t, "the second message", saved.holds(1))
	before := session.Generation()
	server.DropConnections()
	sink.waitFor(t, "a new connection", func([]ircconn.Line, []ircconn.Status) bool { return session.Generation() > before+1 })
	saved.save()
	for _, repeated := range []struct {
		text   string
		offset time.Duration
	}{{"ok", 0}, {"ok", 0}, {"confirmed", 0}, {"missed", time.Second}} {
		say(repeated.text, map[string]string{"batch": "1", "time": at(repeated.offset)})
	}
	eventually(t, "the messages after the loss", func() bool {
		return slices.Equal(heardFrom(sink, "zeph"), []string{"confirmed", "ok", "ok", "confirmed", "missed"})
	})
	saved.save()
	if err := session.CaughtUp(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
	if late := server.Confirmed(); !slices.Equal(late, []string{"confirmed"}) {
		t.Fatalf("a receipt of the lost connection went out on the new one: %q", late)
	}
}

func TestHearOutEndsWithEverythingSavedAndTakesNothingMore(t *testing.T) {
	server, session, sink, saved := throughSoju(t)
	server.Say("zeph", "#chat", "before")
	eventually(t, "the message", saved.holds(1))
	heard := make(chan error, 1)
	go func() {
		select {
		case heard <- session.HearOut(t.Context()):
		case <-t.Context().Done():
		}
	}()
	<-time.After(100 * time.Millisecond)
	server.Say("zeph", "#chat", "after")
	select {
	case err := <-heard:
		t.Fatalf("done before the message was saved: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	saved.save()
	if err := <-heard; err != nil {
		t.Fatal(err)
	}
	if got := heardFrom(sink, "zeph"); !slices.Equal(got, []string{"before"}) {
		t.Fatalf("took %q", got)
	}
	session.Stop()
	eventually(t, "the receipt", confirms(server, "before"))
}

func reconnected(t *testing.T, server *simnet.Server, session *ircconn.Session, sink *recorder) {
	t.Helper()
	before := session.Generation()
	server.DropConnections()
	sink.waitFor(t, "a new connection", func([]ircconn.Line, []ircconn.Status) bool { return session.Generation() > before+1 })
}

func TestAMessageThatWasNotSavedHoldsBackLaterReceiptsOfItsChat(t *testing.T) {
	server, session, sink, saved := throughSoju(t, "batch")
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Second).Format("2006-01-02T15:04:05.000Z")
	say := func(text string, tags map[string]string) { server.SayTagged("zeph", "silt", text, tags) }
	say("failed", map[string]string{"time": at})
	say("failed too", map[string]string{"time": at})
	eventually(t, "the first messages", saved.holds(2))
	saved.settle(false)
	say("kept", map[string]string{"time": at})
	server.Say("zeph", "#chat", "elsewhere")
	eventually(t, "the next messages", saved.holds(2))
	saved.save()
	eventually(t, "the receipt of the other chat", confirms(server, "elsewhere"))
	reconnected(t, server, session, sink)
	for _, text := range []string{"failed", "failed too", "kept", "missed"} {
		say(text, map[string]string{"batch": "1", "time": at})
	}
	eventually(t, "the repeat", func() bool {
		return slices.Equal(heardFrom(sink, "zeph"), []string{"failed", "failed too", "kept", "elsewhere", "failed", "failed too", "missed"})
	})
	say("live", nil)
	eventually(t, "the last message", saved.holds(1))
	saved.save()
	eventually(t, "its receipt", confirms(server, "elsewhere", "live"))
}

func TestYourOwnMessageThatWasNotSavedGetsNoReceipt(t *testing.T) {
	server, session, _, saved := throughSoju(t)
	refused := errors.New("disk full")
	if _, err := session.Say(t.Context(), "#chat", "mine", ircconn.SayOptions{Sent: func(ircconn.Line) error { return refused }}); !errors.Is(err, refused) {
		t.Fatalf("got %v", err)
	}
	server.Say("zeph", "#chat", "after yours")
	eventually(t, "the next message", saved.holds(1))
	saved.save()
	if err := session.CaughtUp(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
	if early := server.Confirmed(); len(early) > 0 {
		t.Fatalf("confirmed %q", early)
	}
}

func TestARepeatIsNotMistakenForTheMessageBeforeYourOwn(t *testing.T) {
	server, session, sink, saved := throughSoju(t)
	server.Say("zeph", "silt", "ok")
	eventually(t, "the message", saved.holds(1))
	saved.save()
	eventually(t, "its receipt", confirms(server, "ok"))
	second := heardLine(sink, "ok").Time
	if _, err := session.Say(t.Context(), "#chat", "mine", ircconn.SayOptions{Sent: func(ircconn.Line) error {
		server.Withdraw("batch")
		reconnected(t, server, session, sink)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	server.SayTagged("zeph", "silt", "ok", map[string]string{"batch": "1", "time": second.UTC().Format("2006-01-02T15:04:05.000Z")})
	eventually(t, "the missed message", func() bool { return slices.Equal(heardFrom(sink, "zeph"), []string{"ok", "ok"}) })
}

func TestAStopDoesNotWaitForAMessageThatIsStillBeingSaved(t *testing.T) {
	server, session, _, _ := throughSoju(t)
	saving, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_, _ = session.Say(t.Context(), "#chat", "mine", ircconn.SayOptions{Sent: func(ircconn.Line) error {
			close(saving)
			<-release
			return nil
		}})
	}()
	<-saving
	for range 200 {
		server.Say("zeph", "#chat", "more")
	}
	<-time.After(100 * time.Millisecond)
	started := time.Now()
	session.Stop()
	if took := time.Since(started); took >= fastTiming.StopWait {
		t.Fatalf("the stop took %s", took)
	}
}

func TestAFailedSaveHoldsBackOnlyTheChatItBelongsTo(t *testing.T) {
	server, session, sink, saved := throughSoju(t, "batch")
	server.Hold("chat")
	second := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	say := func(target, text string, tags map[string]string) {
		all := map[string]string{"time": second.Format("2006-01-02T15:04:05.000Z")}
		maps.Copy(all, tags)
		server.SayTagged("chat", target, text, all)
	}
	say("#chat", "failed", nil)
	eventually(t, "the message to the channel", saved.holds(1))
	saved.settle(false)
	say("@#chat", "to the ops", nil)
	say("silt", "in private", nil)
	server.SayBare(simnet.Bare{Source: "chat!chat@simnet", Target: "&chat", Text: "in the other channel", At: second})
	eventually(t, "the next messages", saved.holds(3))
	saved.save()
	eventually(t, "the receipts of the other chats", confirms(server, "in private", "in the other channel"))
	if _, err := session.Say(t.Context(), "chat", "answer", ircconn.SayOptions{Sent: func(ircconn.Line) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the receipt of your private message", confirms(server, "in private", "in the other channel", "answer"))
	reconnected(t, server, session, sink)
	eventually(t, "the channel again", func() bool { return slices.Contains(server.Members("#chat"), "silt") })
	say("#chat", "failed", map[string]string{"batch": "1"})
	say("@#chat", "to the ops", map[string]string{"batch": "1"})
	say("#chat", "missed", map[string]string{"batch": "1"})
	eventually(t, "the repeat", func() bool {
		return slices.Equal(heardFrom(sink, "chat"), []string{"failed", "@#chat: to the ops", "in private", "in the other channel", "failed", "missed"})
	})
}

func TestYourOwnPrivateMessageThatWasNotSavedHoldsBackThatPersonOnly(t *testing.T) {
	server, session, _, saved := throughSoju(t)
	server.Hold("chat")
	refused := errors.New("disk full")
	if _, err := session.Say(t.Context(), "chat", "mine", ircconn.SayOptions{Sent: func(ircconn.Line) error { return refused }}); !errors.Is(err, refused) {
		t.Fatalf("got %v", err)
	}
	server.Say("chat", "silt", "in private")
	server.Say("chat", "#chat", "in the channel")
	eventually(t, "the next messages", saved.holds(2))
	saved.save()
	eventually(t, "the receipt of the channel", confirms(server, "in the channel"))
}
