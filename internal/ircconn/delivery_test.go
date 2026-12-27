package ircconn_test

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type network struct {
	name      string
	lacks     []string
	withdraws []string
	ids       bool
}

var (
	withdrawn = network{name: "labels and tags withdrawn", withdraws: []string{"labeled-response", "message-tags"}}
	modern    = network{name: "labels and echoes", ids: true}
	echoOnly  = network{name: "echoes without labels", lacks: []string{"labeled-response"}, ids: true}
	ackOnly   = network{name: "labels without echoes", lacks: []string{"echo-message"}}
	plain     = network{name: "neither labels nor echoes", lacks: []string{"echo-message", "labeled-response", "batch"}}
)

func chatting(t *testing.T, kind network, options simnet.Options, echoWait time.Duration) (*simnet.Server, *ircconn.Session, *recorder) {
	t.Helper()
	options.Lacks = kind.lacks
	options.Withdraws = kind.withdraws
	server := startNetwork(t, options)
	server.Join("zeph", "#chat")
	timing := fastTiming
	timing.EchoWait = echoWait
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}, Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
	return server, session, sink
}

func ownTalk(lines []ircconn.Line) []ircconn.Line {
	return slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return !line.Self || !line.Kind.Conversational() })
}

func (r *recorder) settled(t *testing.T, session *ircconn.Session) []ircconn.Line {
	t.Helper()
	r.mu.Lock()
	already := noticesFrom("NickServ")(r.lines)
	r.mu.Unlock()
	settleWithNickServ(t, session, r, already)
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.lines)
}

func TestSayShowsTheMessageOnceAndKeepsWhatTheServerSaidAboutIt(t *testing.T) {
	for _, kind := range []network{modern, echoOnly, ackOnly, plain, withdrawn} {
		t.Run(kind.name, func(t *testing.T) {
			_, session, sink := chatting(t, kind, simnet.Options{}, time.Minute)
			before := time.Now().Add(-time.Second)
			sent, err := session.Say(t.Context(), "#chat", "hello \x02there\x02", ircconn.SayOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(sent) != 1 || !sent[0].Self || sent[0].Target != "#chat" || sent[0].Nick != "silt" || sent[0].Text != "hello there" ||
				len(sent[0].Style) != 2 || !sent[0].Style[1].Bold || sent[0].Time.Before(before) {
				t.Fatalf("sent = %+v", sent)
			}
			if got := sent[0].MsgID != ""; got != kind.ids {
				t.Fatalf("the sent line has the id %q, want an id: %t", sent[0].MsgID, kind.ids)
			}
			waved, err := session.Say(t.Context(), "#chat", "waves", ircconn.SayOptions{Action: true})
			if err != nil || len(waved) != 1 || waved[0].Kind != domain.KindAction || waved[0].Text != "waves" || (waved[0].MsgID != "") != kind.ids {
				t.Fatalf("action = %+v (%v)", waved, err)
			}
			if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
				t.Fatalf("the server's copy arrived as a second message: %+v", extra)
			}
		})
	}
}

func TestSayPinsARefusalToTheMessageThatWasRefused(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("mira")
	type result struct {
		lines []ircconn.Line
		err   error
	}
	targets := []string{"#closed", "#chat", "nobody", "mira"}
	results := make([]result, len(targets))
	var flights sync.WaitGroup
	for index, target := range targets {
		flights.Go(func() {
			results[index].lines, results[index].err = session.Say(t.Context(), target, "to "+target, ircconn.SayOptions{})
		})
	}
	flights.Wait()
	for index, want := range []string{"Cannot send to channel", "", "No such nick/channel", ""} {
		got := results[index]
		if want == "" {
			if got.err != nil || len(got.lines) != 1 || got.lines[0].MsgID == "" || got.lines[0].Text != "to "+targets[index] {
				t.Fatalf("the message to %s: %+v (%v), want it confirmed", targets[index], got.lines, got.err)
			}
			continue
		}
		refused, ok := errors.AsType[ircconn.RefusedError](got.err)
		if !ok || refused.Reason != want || !errors.Is(got.err, ircconn.ErrRefused) || len(got.lines) != 0 {
			t.Fatalf("the message to %s: %+v (%v), want the refusal %q and no line", targets[index], got.lines, got.err, want)
		}
	}
	for _, line := range sink.settled(t, session) {
		if line.Kind == domain.KindError {
			t.Fatalf("the refusal also arrived as a line in the conversation: %+v", line)
		}
	}
}

func TestWithoutLabelsARefusalStaysInTheConversation(t *testing.T) {
	for _, kind := range []network{echoOnly, plain, withdrawn} {
		t.Run(kind.name, func(t *testing.T) {
			_, session, sink := chatting(t, kind, simnet.Options{}, time.Minute)
			started := time.Now()
			sent, err := session.Say(t.Context(), "#closed", "anyone", ircconn.SayOptions{})
			if err != nil || len(sent) != 1 || sent[0].Text != "anyone" || sent[0].MsgID != "" {
				t.Fatalf("sent = %+v (%v), want the line as typed with nothing known about it", sent, err)
			}
			if waited := time.Since(started); waited > 30*time.Second {
				t.Fatalf("the send waited %s for an echo after the server had refused it", waited)
			}
			lines := sink.settled(t, session)
			if !slices.ContainsFunc(lines, func(line ircconn.Line) bool {
				return line.Kind == domain.KindError && line.Target == "#closed" && line.Text == "Cannot send to channel"
			}) {
				t.Fatalf("the refusal never reached the conversation: %+v", lines)
			}
		})
	}
}

func TestWithoutLabelsARefusedPrivateMessageSaysSoBelowIt(t *testing.T) {
	for _, kind := range []network{echoOnly, plain, withdrawn} {
		t.Run(kind.name, func(t *testing.T) {
			_, session, sink := chatting(t, kind, simnet.Options{}, time.Minute)
			atSend := -1
			sent, err := session.Say(t.Context(), "nobody", "are you there", ircconn.SayOptions{Sent: func(ircconn.Line) func() (func(ircconn.Line), error) {
				sink.mu.Lock()
				defer sink.mu.Unlock()
				atSend = len(sink.lines)
				return func() (func(ircconn.Line), error) { return nil, nil }
			}})
			if err != nil {
				t.Fatal(err)
			}
			if known := kind.name != plain.name; len(sent) != 1 || sent[0].Refused != known || sent[0].Unconfirmed == known {
				t.Errorf("the refused message was saved as %+v", sent)
			}
			lines := sink.settled(t, session)
			index := slices.IndexFunc(lines, func(line ircconn.Line) bool { return line.Kind == domain.KindError })
			if index < 0 || lines[index].Target != "nobody" || lines[index].Text != "No such nick/channel" {
				t.Fatalf("the private chat never said that nobody is there: %+v", lines)
			}
			if kind.name == echoOnly.name && index < atSend {
				t.Fatal("the refusal came before the message it is about")
			}
		})
	}
}

func TestEveryRefusedPrivateMessageSaysWhy(t *testing.T) {
	for answer, want := range map[string]string{
		"439 tester ivy :Message target change too fast. Please wait 5 seconds.":      "Message target change too fast. Please wait 5 seconds.",
		"486 tester ivy :You must log in with services to message this user":          "You must log in with services to message this user",
		"494 tester ivy :cannot answer you while you are +g":                          "cannot answer you while you are +g",
		"531 tester ivy :You are not permitted to send private messages to this user": "You are not permitted to send private messages to this user",
		"707 tester ivy :Targets changing too fast, message dropped":                  "Targets changing too fast, message dropped",
		"716 tester ivy :is in +g mode (server-side ignore.)":                         "ivy is in +g mode (server-side ignore.)",
	} {
		t.Run(answer[:3], func(t *testing.T) {
			session, sink := refusingSession(t, func(line string, _ int) string {
				switch {
				case strings.HasPrefix(line, "PRIVMSG ivy "):
					return ":server " + answer + "\r\n" + marker("answered")
				case strings.HasPrefix(line, "JOIN "):
					return ":tester!u@host JOIN #announce\r\n"
				}
				return pong(line)
			})
			sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
			if _, err := session.Say(t.Context(), "ivy", "hello", ircconn.SayOptions{}); err != nil {
				t.Fatal(err)
			}
			sink.waitFor(t, "the answer", hasLine(func(line ircconn.Line) bool { return line.Text == "answered" }))
			sink.mu.Lock()
			defer sink.mu.Unlock()
			if !slices.ContainsFunc(sink.lines, func(line ircconn.Line) bool {
				return line.Kind == domain.KindError && line.Target == "ivy" && line.Text == want
			}) {
				t.Errorf("the private chat does not say %q", want)
			}
		})
	}
}

func TestAnAnswerThatComesLateDoesNotShowTheMessageTwice(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, time.Second)
			server.HoldAnswers()
			started := time.Now()
			sent, err := session.Say(t.Context(), "#chat", "one\ntwo\nthree", ircconn.SayOptions{})
			if err != nil || len(sent) != 3 || sent[0].Text != "one" || sent[2].Text != "three" || sent[0].MsgID != "" || sent[2].MsgID != "" {
				t.Fatalf("sent = %+v (%v), want the lines as typed with nothing known about them", sent, err)
			}
			if waited := time.Since(started); waited > 2500*time.Millisecond {
				t.Fatalf("the send waited %s, want it to stop waiting after the first line went unanswered", waited)
			}
			server.ReleaseAnswers()
			if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
				t.Fatalf("the late answers arrived as more messages: %+v", extra)
			}
		})
	}
}

func TestAnAnswerThatComesLateConfirmsTheMessage(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, _ := chatting(t, kind, simnet.Options{}, 30*time.Millisecond)
			server.HoldAnswers()
			late := make(chan ircconn.Line, 2)
			options := savedBy(func() (func(ircconn.Line), error) {
				return func(echo ircconn.Line) {
					select {
					case late <- echo:
					case <-t.Context().Done():
					}
				}, nil
			})
			if sent, err := session.Say(t.Context(), "#chat", "one", options); err != nil || !sent[0].Unconfirmed {
				t.Fatalf("the send answered %+v: %v", sent, err)
			}
			server.ReleaseAnswers()
			select {
			case echo := <-late:
				if echo.Text != "one" || echo.MsgID == "" || echo.Unconfirmed {
					t.Errorf("the late answer is %+v", echo)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the late answer never confirmed the message")
			}
		})
	}
}

func TestYourOwnMessageKeepsItsPlaceAmongTheOthers(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, 5*time.Second)
			heard := make(chan struct{}, 1)
			server.OnHeard(func(line simnet.Heard) {
				if strings.HasPrefix(line.Text, "mine") {
					select {
					case heard <- struct{}{}:
					default:
					}
				}
			})
			options := ircconn.SayOptions{Sent: func(line ircconn.Line) func() (func(ircconn.Line), error) {
				sink.Line(line)
				return func() (func(ircconn.Line), error) { return nil, nil }
			}}
			const rounds = 100
			for i := range rounds {
				server.HoldAnswers()
				sent := make(chan error, 1)
				go func() {
					_, err := session.Say(t.Context(), "#chat", "mine "+strconv.Itoa(i), options)
					select {
					case sent <- err:
					case <-t.Context().Done():
					}
				}()
				<-heard
				server.ReleaseAnswers()
				server.Say("zeph", "#chat", "next "+strconv.Itoa(i))
				if err := <-sent; err != nil {
					t.Fatal(err)
				}
			}
			lines := slices.DeleteFunc(sink.settled(t, session), func(line ircconn.Line) bool { return line.Kind != domain.KindMessage })
			for i := range rounds {
				if mine, next := lines[2*i].Text, lines[2*i+1].Text; mine != "mine "+strconv.Itoa(i) || next != "next "+strconv.Itoa(i) {
					t.Fatalf("message %d and the one after it arrived as %q and %q", i, mine, next)
				}
			}
		})
	}
}

func TestARefusedMessageNoLongerWaitsForAnAnswer(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, 30*time.Millisecond)
			server.HoldAnswers()
			late := make(chan ircconn.Line, 1)
			sent, err := session.Say(t.Context(), "#closed", "anyone", savedBy(func() (func(ircconn.Line), error) {
				return func(answer ircconn.Line) {
					select {
					case late <- answer:
					case <-t.Context().Done():
					}
				}, nil
			}))
			if err != nil || !sent[0].Unconfirmed {
				t.Fatalf("the send answered %+v: %v", sent, err)
			}
			server.ReleaseAnswers()
			select {
			case answer := <-late:
				if !answer.Refused {
					t.Fatalf("the late answer is %+v", answer)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the message still waits for its answer")
			}
			session.Join(ircconn.Channel{Name: "#closed"})
			sink.waitFor(t, "the join", hasLine(func(line ircconn.Line) bool {
				return line.Kind == domain.KindJoin && line.Self && line.Target == "#closed"
			}))
			server.Say("silt", "#closed", "anyone")
			if got := ownTalk(sink.settled(t, session)); len(got) != 1 || got[0].Target != "#closed" || got[0].Text != "anyone" {
				t.Fatalf("the same words from another client arrived as %+v", got)
			}
		})
	}
}

func TestALateRefusalStillReachesTheConversation(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, 30*time.Millisecond)
	server.HoldAnswers()
	sent, err := session.Say(t.Context(), "#closed", "anyone", ircconn.SayOptions{})
	if err != nil || len(sent) != 1 {
		t.Fatalf("sent = %+v (%v), want the line as typed", sent, err)
	}
	server.ReleaseAnswers()
	lines := sink.settled(t, session)
	if !slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.Kind == domain.KindError && line.Target == "#closed" }) {
		t.Fatalf("the late refusal was dropped: %+v", lines)
	}
}

func TestTheFinalTextOfTheServerReplacesWhatWasTyped(t *testing.T) {
	for _, check := range []struct {
		kind        network
		rewrite     func(string) string
		typed, want string
	}{
		{modern, strings.ToUpper, "quiet words", "QUIET WORDS"},
		{echoOnly, ircconn.Plain, "quiet \x02words\x02", "quiet words"},
	} {
		t.Run(check.kind.name, func(t *testing.T) {
			_, session, sink := chatting(t, check.kind, simnet.Options{Rewrite: check.rewrite}, time.Minute)
			sent, err := session.Say(t.Context(), "#chat", check.typed, ircconn.SayOptions{})
			if err != nil || len(sent) != 1 || sent[0].Text != check.want || sent[0].Style != nil || sent[0].MsgID == "" {
				t.Fatalf("sent = %+v (%v), want the text the others saw", sent, err)
			}
			if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
				t.Fatalf("the rewritten copy arrived as a second message: %+v", extra)
			}
		})
	}
}

func TestALateEchoWithoutItsFormattingIsStillRecognised(t *testing.T) {
	server, session, sink := chatting(t, echoOnly, simnet.Options{Rewrite: ircconn.Plain}, 30*time.Millisecond)
	server.HoldAnswers()
	sent, err := session.Say(t.Context(), "#chat", "quiet \x02words\x02", ircconn.SayOptions{})
	if err != nil || len(sent) != 1 || sent[0].MsgID != "" || !sent[0].Unconfirmed || len(sent[0].Style) != 2 {
		t.Fatalf("sent = %+v (%v), want the line as typed", sent, err)
	}
	server.ReleaseAnswers()
	if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
		t.Fatalf("the late copy without its formatting arrived as a second message: %+v", extra)
	}
}

func hearing(t *testing.T, server *simnet.Server) func(what string) {
	t.Helper()
	heard := make(chan struct{}, 16)
	server.OnHeard(func(simnet.Heard) {
		select {
		case heard <- struct{}{}:
		default:
		}
	})
	return func(what string) {
		t.Helper()
		deadline := time.NewTimer(waitLimit)
		defer deadline.Stop()
		select {
		case <-heard:
		case <-deadline.C:
			t.Fatalf("the server never heard %s", what)
		}
	}
}

func TestAnotherMessageOfYoursIsNotTakenForTheEcho(t *testing.T) {
	server, session, sink := chatting(t, echoOnly, simnet.Options{}, time.Minute)
	heard := hearing(t, server)
	server.HoldAnswers()
	var (
		flight sync.WaitGroup
		sent   []ircconn.Line
		err    error
	)
	flight.Go(func() { sent, err = session.Say(t.Context(), "#chat", "from here", ircconn.SayOptions{}) })
	heard("the message")
	server.Say("silt", "#chat", "from the phone")
	sink.waitFor(t, "the line of the other client", hasLine(func(line ircconn.Line) bool { return line.Self && line.Text == "from the phone" }))
	server.ReleaseAnswers()
	flight.Wait()
	if err != nil || len(sent) != 1 || sent[0].Text != "from here" || sent[0].MsgID == "" || sent[0].Unconfirmed {
		t.Fatalf("sent = %+v (%v), want the message with its own echo", sent, err)
	}
	if own := ownTalk(sink.settled(t, session)); len(own) != 1 || own[0].Text != "from the phone" {
		t.Fatalf("own lines beside the send = %+v, want only the line of the other client", own)
	}
}

func TestAnEchoGoesToTheSendThatWaitsForIt(t *testing.T) {
	server, session, sink := chatting(t, echoOnly, simnet.Options{}, 2*time.Second)
	if err := session.Quote(t.Context(), "PRIVMSG mira :knock"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "the refusal of the raw line", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindError && strings.HasPrefix(line.Text, "mira: ")
	}))
	server.Hold("mira")
	sent, err := session.Say(t.Context(), "mira", "knock", ircconn.SayOptions{})
	if err != nil || len(sent) != 1 || sent[0].MsgID == "" {
		t.Fatalf("sent = %+v (%v), want the echo to confirm this send, not the raw line that was refused before it", sent, err)
	}
}

type onRefusal struct {
	*recorder
	then func()
}

func (r onRefusal) Line(line ircconn.Line) {
	r.recorder.Line(line)
	if line.Kind == domain.KindError {
		r.then()
	}
}

func TestASendMadeTheMomentARefusalShowsStillWaitsForItsOwnEcho(t *testing.T) {
	server := startNetwork(t, simnet.Options{Lacks: echoOnly.lacks})
	heard, tried := make(chan struct{}, 1), make(chan struct{})
	server.OnHeard(func(simnet.Heard) {
		select {
		case heard <- struct{}{}:
		default:
		}
	})
	within := func(what string, done <-chan struct{}) bool {
		deadline := time.NewTimer(waitLimit)
		defer deadline.Stop()
		select {
		case <-done:
			return true
		case <-deadline.C:
			t.Errorf("gave up waiting for %s", what)
			return false
		}
	}
	timing := fastTiming
	timing.EchoWait = 2 * time.Second
	var (
		session *ircconn.Session
		again   sync.WaitGroup
		sent    []ircconn.Line
		err     error
	)
	sink := onRefusal{recorder: newRecorder(), then: sync.OnceFunc(func() {
		defer close(tried)
		server.Hold("mira")
		again.Go(func() { sent, err = session.Say(t.Context(), "mira", "knock", ircconn.SayOptions{}) })
		within("the server to hear the second try", heard)
	})}
	session = ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}, Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
	if err := session.Quote(t.Context(), "PRIVMSG mira :knock"); err != nil {
		t.Fatal(err)
	}
	if !within("the refusal of the raw line", tried) {
		return
	}
	if again.Wait(); err != nil || len(sent) != 1 || sent[0].MsgID == "" {
		t.Fatalf("sent = %+v (%v), want the second try confirmed by its echo, not ended by the refusal of the first", sent, err)
	}
}

func TestARefusedRawLineDoesNotHideWhatAnotherClientOfYoursSaysNext(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Access: map[string]string{"boss": "o"}}}}, time.Minute)
			boss, watching := startSession(t, server, ircconn.Config{Nick: "boss", Channels: []ircconn.Channel{{Name: "#chat"}}})
			watching.waitFor(t, "op for boss", func([]ircconn.Line, []ircconn.Status) bool {
				return slices.ContainsFunc(boss.Members("#chat"), func(member domain.Member) bool { return member.Nick == "boss" && member.Role == domain.RoleOp })
			})
			if err := boss.Moderate(t.Context(), "#chat", moderation.Action{Kind: moderation.Moderated, On: true}); err != nil {
				t.Fatal(err)
			}
			if err := session.Quote(t.Context(), "PRIVMSG #chat :knock"); err != nil {
				t.Fatal(err)
			}
			sink.waitFor(t, "the refusal of the raw line", hasLine(func(line ircconn.Line) bool {
				return line.Kind == domain.KindError && line.Target == "#chat"
			}))
			server.Mode("ChanServ", "#chat", "+v", "silt")
			server.Say("silt", "#chat", "from the phone")
			sink.waitFor(t, "the line of the other client", hasLine(func(line ircconn.Line) bool { return line.Self && line.Text == "from the phone" }))
		})
	}
}

func TestASendThatLosesItsConnectionStopsWaiting(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, _ := chatting(t, kind, simnet.Options{}, time.Minute)
			heard := hearing(t, server)
			server.HoldAnswers()
			var (
				flight sync.WaitGroup
				sent   []ircconn.Line
				err    error
			)
			flight.Go(func() { sent, err = session.Say(t.Context(), "#chat", "anyone", ircconn.SayOptions{}) })
			heard("the message")
			dropped := time.Now()
			server.DropConnections()
			flight.Wait()
			if err != nil || len(sent) != 1 || sent[0].Text != "anyone" || sent[0].MsgID != "" {
				t.Fatalf("sent = %+v (%v), want the line as typed with nothing known about it", sent, err)
			}
			if waited := time.Since(dropped); waited > 30*time.Second {
				t.Fatalf("the send waited %s after the connection was gone", waited)
			}
		})
	}
}

func TestAMessageToYourselfShowsOnce(t *testing.T) {
	for _, kind := range []network{modern, echoOnly, withdrawn, {name: "labels without ids", lacks: []string{"message-tags"}}} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, 2*time.Second)
			sent, err := session.Say(t.Context(), "silt", "a note", ircconn.SayOptions{})
			if err != nil || len(sent) != 1 || (sent[0].MsgID != "") != kind.ids || sent[0].Target != "silt" {
				t.Fatalf("sent = %+v (%v)", sent, err)
			}
			if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
				t.Fatalf("the delivered copy arrived as a second message: %+v", extra)
			}
			server.Say("silt", "silt", "a note")
			if other := ownTalk(sink.settled(t, session)); len(other) != 1 || other[0].Text != "a note" || kind.ids && other[0].MsgID == sent[0].MsgID {
				t.Fatalf("want the other client's identical note, got %+v", other)
			}
		})
	}
}

func TestAnAwayReplyAloneConfirmsTheSend(t *testing.T) {
	for _, kind := range []network{ackOnly, {name: "labels added after sign-in", lacks: []string{"echo-message", "labeled-response"}}} {
		t.Run(kind.name, func(t *testing.T) {
			var labeled atomic.Bool
			server, session, sink := chatting(t, kind, simnet.Options{Received: func(line string) {
				if strings.Contains(line, "PRIVMSG mira ") && strings.Contains(line, "label=") {
					labeled.Store(true)
				}
			}}, 2*time.Second)
			if slices.Contains(kind.lacks, "labeled-response") {
				server.Offer("labeled-response")
				server.Say("zeph", "#chat", "ready")
				sink.waitFor(t, "new capabilities", hasLine(func(l ircconn.Line) bool { return l.Text == "ready" }))
				sink.settled(t, session)
			}
			server.Hold("mira")
			server.Away("mira", "gone fishing")
			start := time.Now()
			sent, err := session.Say(t.Context(), "mira", "hello", ircconn.SayOptions{})
			took := time.Since(start)
			extra := ownTalk(sink.settled(t, session))
			if !labeled.Load() {
				t.Fatal("the server never received a labeled message for mira")
			}
			if err != nil || len(sent) != 1 || sent[0].Target != "mira" || sent[0].Text != "hello" || took > time.Second || len(extra) != 0 {
				t.Fatalf("send returned %+v (%v) after %v, extra copies: %+v", sent, err, took, extra)
			}
		})
	}
}

func TestAnAnswerInABatchStillConfirmsTheMessage(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("mira")
	server.Away("mira", "gone fishing")
	sent, err := session.Say(t.Context(), "mira", "are you there", ircconn.SayOptions{})
	if err != nil || len(sent) != 1 || sent[0].MsgID == "" || sent[0].Target != "mira" {
		t.Fatalf("sent = %+v (%v), want the echo out of the batch", sent, err)
	}
	if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
		t.Fatalf("the batch left a second message: %+v", extra)
	}
}

func TestEchoesOfSignInAndInviteCommandsStayOutOfTheChat(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server := startNetwork(t, simnet.Options{
				Accounts: map[string]string{"silt": "hunter2"}, InviteBot: "Drone", InviteKey: "irckey123", Lacks: kind.lacks,
				Channels: []simnet.ChannelOptions{{Name: "#vip", InviteOnly: true}},
			})
			server.Join("zeph", "#chat")
			session, sink := startSession(t, server, ircconn.Config{
				Nick: "silt", AccountPassword: "hunter2", InviteCommands: []string{"Drone,zeph enter #vip silt irckey123"},
				Channels: []ircconn.Channel{{Name: "#vip"}, {Name: "#chat"}},
			})
			sink.waitFor(t, "join of the invite-only channel", hasLine(func(line ircconn.Line) bool {
				return line.Kind == domain.KindJoin && line.Self && line.Target == "#vip"
			}))
			sink.waitFor(t, "join of the open channel", hasLine(func(line ircconn.Line) bool {
				return line.Kind == domain.KindJoin && line.Self && line.Target == "#chat"
			}))
			if err := session.Quote(t.Context(), "PRIVMSG NickServ,zeph :IDENTIFY hunter2"); err != nil {
				t.Fatal(err)
			}
			if own := ownTalk(sink.settled(t, session)); len(own) != 0 {
				t.Fatalf("what blabbrr sent on its own came back as chat: %+v", own)
			}
		})
	}
}

func TestARewrittenEchoOfARawLineStaysOutOfTheChat(t *testing.T) {
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{Rewrite: strings.ToUpper}, time.Minute)
			server.Hold("mira")
			if err := session.Quote(t.Context(), "PRIVMSG mira :the pass phrase"); err != nil {
				t.Fatal(err)
			}
			if own := ownTalk(sink.settled(t, session)); len(own) != 0 {
				t.Fatalf("the raw line came back as chat in the words of the server: %+v", own)
			}
		})
	}
}

func TestRepliesGoOutUnderBothTagsAndComeInUnderEither(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	var heard guard.Mutex
	var tags map[string]string
	server.OnHeard(func(said simnet.Heard) {
		heard.Lock()
		defer heard.Unlock()
		tags = said.Tags
	})
	if _, err := session.Say(t.Context(), "#chat", "zeph: yes", ircconn.SayOptions{ReplyMsgID: "sim-original"}); err != nil {
		t.Fatal(err)
	}
	sink.settled(t, session)
	heard.Lock()
	sentTags := tags
	heard.Unlock()
	if sentTags["+reply"] != "sim-original" || sentTags["+draft/reply"] != "sim-original" {
		t.Fatalf("the reply went out with the tags %v, want the message id under +reply and +draft/reply", sentTags)
	}
	server.SayTagged("zeph", "#chat", "current", map[string]string{"+reply": "one"})
	server.SayTagged("zeph", "#chat", "draft", map[string]string{"+draft/reply": "two"})
	server.SayTagged("zeph", "#chat", "both", map[string]string{"+reply": "three", "+draft/reply": "older"})
	server.Say("zeph", "#chat", "neither")
	lines := sink.settled(t, session)
	for text, want := range map[string]string{"current": "one", "draft": "two", "both": "three", "neither": ""} {
		index := slices.IndexFunc(lines, func(line ircconn.Line) bool { return line.Text == text })
		if index < 0 || lines[index].ReplyTo != want {
			t.Fatalf("the line %q replies to %q, want %q (%+v)", text, lines[max(index, 0)].ReplyTo, want, lines)
		}
	}
}

func TestSayConfirmsOnThePlainEchoAfterLabelsDisappear(t *testing.T) {
	for name, silent := range map[string]bool{"silent": true, "CAP DEL": false} {
		t.Run(name, func(t *testing.T) {
			_, session, sink := chatting(t, withdrawn, simnet.Options{SilentDel: silent}, 2*time.Second)
			start := time.Now()
			sent, err := session.Say(t.Context(), "#chat", "hello", ircconn.SayOptions{})
			took := time.Since(start)
			extra := ownTalk(sink.settled(t, session))
			if err != nil || len(sent) != 1 || sent[0].Text != "hello" || took > time.Second || len(extra) != 0 {
				t.Fatalf("send returned %+v (%v) after %v, extra copies: %+v", sent, err, took, extra)
			}
		})
	}
}

func TestSayTracksLabelsAndReplyTagsAcrossUpstreamChanges(t *testing.T) {
	var wire guard.Mutex
	var messages []string
	server, session, sink := chatting(t, withdrawn, simnet.Options{Received: func(line string) {
		if strings.Contains(line, "PRIVMSG #chat") {
			wire.Lock()
			messages = append(messages, line)
			wire.Unlock()
		}
	}}, 2*time.Second)
	server.Hold("mira")
	for _, say := range []struct {
		target, text string
		options      ircconn.SayOptions
		kind         domain.MessageKind
	}{
		{"#chat", "heads up", ircconn.SayOptions{Notice: true}, domain.KindNotice},
		{"mira", "hello", ircconn.SayOptions{}, domain.KindMessage},
		{"#chat", "one\ntwo", ircconn.SayOptions{ReplyMsgID: "original"}, domain.KindMessage},
	} {
		sent, err := session.Say(t.Context(), say.target, say.text, say.options)
		parts := strings.Split(say.text, "\n")
		if err != nil || len(sent) != len(parts) {
			t.Fatalf("send: %+v (%v)", sent, err)
		}
		for i, line := range sent {
			if !line.Self || line.Target != say.target || line.Kind != say.kind || line.Text != parts[i] || line.ReplyTo != "" {
				t.Fatalf("unexpected line: %+v", line)
			}
		}
	}
	if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
		t.Fatalf("extra copies: %+v", extra)
	}
	wire.Lock()
	got := slices.Clone(messages)
	wire.Unlock()
	if len(got) != 2 || strings.HasPrefix(got[0], "@") || strings.HasPrefix(got[1], "@") {
		t.Fatalf("wanted two untagged lines after CAP DEL, got %q", got)
	}
	server.HoldAnswers()
	server.Offer("labeled-response", "message-tags")
	server.Say("zeph", "#chat", "offered")
	sink.waitFor(t, "CAP NEW", hasLine(func(l ircconn.Line) bool { return l.Text == "offered" }))
	heard := hearing(t, server)
	var flight sync.WaitGroup
	flight.Go(func() {
		if _, err := session.Say(t.Context(), "#chat", "before ack", ircconn.SayOptions{ReplyMsgID: "original"}); err != nil {
			t.Error(err)
		}
	})
	heard("a reply before CAP ACK")
	server.ReleaseAnswers()
	flight.Wait()
	wire.Lock()
	beforeACK := messages[len(messages)-1]
	wire.Unlock()
	if strings.HasPrefix(beforeACK, "@") {
		t.Fatalf("sent tags before CAP ACK: %q", beforeACK)
	}
	sink.settled(t, session)
	sent, err := session.Say(t.Context(), "#chat", "again", ircconn.SayOptions{ReplyMsgID: "original"})
	if err != nil || len(sent) != 1 || sent[0].ReplyTo != "original" || sent[0].MsgID == "" {
		t.Fatalf("reply after CAP NEW: %+v (%v)", sent, err)
	}
	if _, err := session.Say(t.Context(), "#closed", "again", ircconn.SayOptions{}); !errors.Is(err, ircconn.ErrRefused) {
		t.Fatalf("wanted a labeled refusal, got %v", err)
	}
}

func TestSayCanUseLabelsFirstOfferedAfterSignIn(t *testing.T) {
	for _, kind := range []network{echoOnly, {name: "no batch or labels", lacks: []string{"batch", "labeled-response"}}} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{Rewrite: strings.ToUpper, MessageReplies: func(target, label string) []string {
				if target != "#blocked" {
					return nil
				}
				return []string{
					"@label=" + label + " :irc.test BATCH +bad labeled-response",
					"@batch=bad :irc.test NOTE PRIVMSG RULES #blocked :read the rules",
					"@batch=bad :irc.test FAIL PRIVMSG CANNOT_SEND #blocked :blocked",
					":irc.test BATCH -bad",
				}
			}}, 2*time.Second)
			server.Offer(kind.lacks...)
			server.Say("zeph", "#chat", "ready")
			sink.waitFor(t, "new capabilities", hasLine(func(l ircconn.Line) bool { return l.Text == "ready" }))
			sink.settled(t, session)
			sent, err := session.Say(t.Context(), "#chat", "hello", ircconn.SayOptions{})
			if err != nil || len(sent) != 1 || sent[0].Text != "HELLO" {
				t.Fatalf("newly labeled echo: %+v (%v)", sent, err)
			}
			server.Hold("mira")
			server.Away("mira", "away")
			sent, err = session.Say(t.Context(), "mira", "hello", ircconn.SayOptions{})
			if err != nil || len(sent) != 1 || sent[0].Text != "HELLO" {
				t.Fatalf("newly batched echo: %+v (%v)", sent, err)
			}
			for target, reason := range map[string]string{"#closed": "Cannot send to channel", "#blocked": "blocked"} {
				start := time.Now()
				sent, err := session.Say(t.Context(), target, "again", ircconn.SayOptions{})
				refused, ok := errors.AsType[ircconn.RefusedError](err)
				if took := time.Since(start); took > time.Second || !ok || !errors.Is(err, ircconn.ErrRefused) ||
					refused.Target != target || refused.Reason != reason || len(sent) != 0 {
					t.Fatalf("wanted only a pinned refusal for %s, got %+v (%v) after %v", target, sent, err, took)
				}
			}
			lines := sink.settled(t, session)
			for _, line := range lines {
				if line.Kind == domain.KindError {
					t.Fatalf("the pinned refusal also appeared in chat: %+v", line)
				}
			}
			if extra := ownTalk(lines); len(extra) != 0 {
				t.Fatalf("extra copies: %+v", extra)
			}
		})
	}
}

func TestOverlappingNotesToYourselfKeepTheirOwnIDs(t *testing.T) {
	first := make(chan struct{})
	var earlier string
	_, session, sink := chatting(t, modern, simnet.Options{MessageReplies: func(target, label string) []string {
		if target != "silt" || label == "" {
			return nil
		}
		if earlier == "" {
			earlier = label
			close(first)
			return []string{}
		}
		const note = " :silt!u@host PRIVMSG silt :note"
		return []string{
			"@label=" + label + ";msgid=B" + note, "@msgid=B" + note,
			"@label=" + earlier + ";msgid=A" + note, "@msgid=A" + note,
		}
	}}, 2*time.Second)
	var flight sync.WaitGroup
	var a []ircconn.Line
	var errA error
	flight.Go(func() { a, errA = session.Say(t.Context(), "silt", "note", ircconn.SayOptions{}) })
	select {
	case <-first:
	case <-time.After(waitLimit):
		t.Fatal("the first note never reached the server")
	}
	b, errB := session.Say(t.Context(), "silt", "note", ircconn.SayOptions{})
	flight.Wait()
	extra := ownTalk(sink.settled(t, session))
	if errA != nil || errB != nil || len(a) != 1 || len(b) != 1 || a[0].MsgID != "A" || b[0].MsgID != "B" || len(extra) != 0 {
		t.Fatalf("wanted A and B once each, got %+v (%v), %+v (%v) and %+v", a, errA, b, errB, extra)
	}
}

func TestIdenticalMessagesFromTwoClientsKeepBothLines(t *testing.T) {
	for _, kind := range []network{modern, ackOnly, withdrawn} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, 2*time.Second)
			heard := hearing(t, server)
			server.HoldAnswers()
			var sent []ircconn.Line
			var err error
			var flight sync.WaitGroup
			flight.Go(func() { sent, err = session.Say(t.Context(), "#chat", "same", ircconn.SayOptions{}) })
			heard("our message")
			server.Say("silt", "#chat", "same")
			server.ReleaseAnswers()
			flight.Wait()
			other := ownTalk(sink.settled(t, session))
			if err != nil || len(sent) != 1 || len(other) != 1 || other[0].Text != "same" || kind.ids && other[0].MsgID == sent[0].MsgID {
				t.Fatalf("wanted two distinct messages, got %+v (%v) and %+v", sent, err, other)
			}
		})
	}
}

func TestOnlyATimeoutWithAnUnclaimedSelfLineWarns(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.HoldAnswers()
	heard := hearing(t, server)
	timing := fastTiming
	timing.EchoWait = time.Second
	sink := newRecorder()
	var warnings atomic.Int32
	session := ircconn.Start(t.Context(), ircconn.Config{
		Address: server.Addr(), Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}, Timing: timing,
		OnMissedEcho: func() { warnings.Add(1) },
	}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join", hasLine(func(l ircconn.Line) bool { return l.Kind == domain.KindJoin && l.Self }))
	var flight sync.WaitGroup
	for _, text := range []string{"same", "different"} {
		flight.Go(func() {
			if _, err := session.Say(t.Context(), "#chat", text, ircconn.SayOptions{}); err != nil {
				t.Error(err)
			}
		})
		heard("the send")
	}
	server.Notice("silt", "#chat", "same")
	server.Notice("silt", "#chat", "same")
	server.Notice("zeph", "#chat", "different")
	flight.Wait()
	if got := warnings.Load(); got != 1 {
		t.Fatalf("got %d warnings, want one for the matching self notices", got)
	}
}

func TestASecondConfirmationDoesNotRepeatTheSend(t *testing.T) {
	for _, kind := range []network{modern, ackOnly} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, 2*time.Second)
			sent, err := session.Say(t.Context(), "#chat", "once", ircconn.SayOptions{})
			if err != nil || len(sent) != 1 {
				t.Fatalf("send: %+v (%v)", sent, err)
			}
			if kind.ids {
				server.SayTagged("silt", "#chat", "once", map[string]string{"msgid": sent[0].MsgID})
			}
			server.Say("silt", "#chat", "once")
			if own := ownTalk(sink.settled(t, session)); len(own) != 1 || own[0].MsgID == sent[0].MsgID {
				t.Fatalf("want only the other client's line, got %+v", own)
			}
		})
	}
}

func TestAnUnlabeledErrorCannotSettleALabeledSend(t *testing.T) {
	queued := make(chan struct{})
	server, session, sink := chatting(t, modern, simnet.Options{Received: func(line string) {
		if strings.Contains(line, "PRIVMSG #closed") && strings.Contains(line, "second") {
			close(queued)
		}
	}}, 2*time.Second)
	server.HoldAnswers()
	if err := session.Quote(t.Context(), "PRIVMSG #closed :first"); err != nil {
		t.Fatal(err)
	}
	var flight sync.WaitGroup
	var err error
	flight.Go(func() { _, err = session.Say(t.Context(), "#closed", "second", ircconn.SayOptions{}) })
	select {
	case <-queued:
	case <-time.After(waitLimit):
		t.Fatal("the labeled send never arrived")
	}
	server.ReleaseAnswers()
	flight.Wait()
	if !errors.Is(err, ircconn.ErrRefused) {
		t.Fatalf("wanted the labeled refusal, got %v", err)
	}
	var failures int
	for _, line := range sink.settled(t, session) {
		if line.Kind == domain.KindError {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("got %d errors, want only the raw command's refusal", failures)
	}
}

func TestAFailedSignInDoesNotEnableLabelsOnTheNextConnection(t *testing.T) {
	end := make(chan struct{})
	first := startNetwork(t, simnet.Options{Received: func(line string) {
		if line == "CAP END" {
			select {
			case end <- struct{}{}:
			case <-t.Context().Done():
			}
			<-t.Context().Done()
		}
	}})
	address := first.Addr()
	session, sink := startSession(t, first, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	select {
	case <-end:
	case <-time.After(waitLimit):
		t.Fatal("first sign-in never finished negotiating capabilities")
	}
	first.Close()
	received := make(chan string, 1)
	_, err := simnet.Listen(t.Context(), address, simnet.Options{Lacks: []string{"message-tags", "labeled-response", "echo-message"}, Received: func(line string) {
		if strings.Contains(line, "PRIVMSG #chat") {
			select {
			case received <- line:
			case <-t.Context().Done():
			}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "join on retry", hasLine(func(l ircconn.Line) bool { return l.Kind == domain.KindJoin && l.Self }))
	if _, err := session.Say(t.Context(), "#chat", "hello", ircconn.SayOptions{ReplyMsgID: "original"}); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-received:
		if strings.HasPrefix(line, "@") {
			t.Fatalf("tags from the failed connection: %q", line)
		}
	case <-time.After(waitLimit):
		t.Fatal("no send on retry")
	}
}

func TestAMessageKeepsItsNickAndRoleWhenTheConnectionDropsBeforeTheAnswer(t *testing.T) {
	server, session, _ := chatting(t, modern, simnet.Options{}, 5*time.Second)
	server.Mode("zeph", "#chat", "+o", "silt")
	eventually(t, "the role", func() bool { return roleIn(session, "silt") == "op" })
	server.HoldAnswers()
	const waiting = 5
	heard := make(chan struct{}, waiting)
	server.OnHeard(func(simnet.Heard) {
		select {
		case heard <- struct{}{}:
		default:
		}
	})
	var sending sync.WaitGroup
	for i := range waiting {
		sending.Go(func() {
			target, label, aside := "#chat", "", ""
			if i%2 == 1 {
				target, label, aside = "@#chat", "@#chat: ", "@#chat"
			}
			text := fmt.Sprintf("message %d", i)
			lines, err := session.Say(t.Context(), target, text, ircconn.SayOptions{Ranked: aside != ""})
			if err != nil || len(lines) != 1 || lines[0].Nick != "silt" || lines[0].Role != "op" || !lines[0].Unconfirmed ||
				lines[0].Target != "#chat" || lines[0].Aside != aside || lines[0].Text != label+text {
				t.Errorf("a message was saved as %+v: %v", lines, err)
			}
		})
	}
	for range waiting {
		<-heard
	}
	server.DropConnections()
	sending.Wait()
}

func roleIn(session *ircconn.Session, nick string) string {
	for _, member := range session.Members("#chat") {
		if member.Nick == nick {
			return string(member.Role)
		}
	}
	return ""
}
