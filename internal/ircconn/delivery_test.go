package ircconn_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type network struct {
	name  string
	lacks []string
	ids   bool
}

var (
	modern   = network{name: "labels and echoes", ids: true}
	echoOnly = network{name: "echoes without labels", lacks: []string{"labeled-response"}, ids: true}
	ackOnly  = network{name: "labels without echoes", lacks: []string{"echo-message"}}
	plain    = network{name: "neither labels nor echoes", lacks: []string{"echo-message", "labeled-response", "batch"}}
)

func chatting(t *testing.T, kind network, options simnet.Options, echoWait time.Duration) (*simnet.Server, *ircconn.Session, *recorder) {
	t.Helper()
	options.Lacks = kind.lacks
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
	for _, kind := range []network{modern, echoOnly, ackOnly, plain} {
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
	for _, kind := range []network{echoOnly, plain} {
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
	if err != nil || len(sent) != 1 || sent[0].MsgID != "" || len(sent[0].Style) != 2 {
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
	if err != nil || len(sent) != 1 || sent[0].Text != "from here" || sent[0].MsgID == "" {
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
	for _, kind := range []network{modern, echoOnly} {
		t.Run(kind.name, func(t *testing.T) {
			_, session, sink := chatting(t, kind, simnet.Options{}, time.Minute)
			sent, err := session.Say(t.Context(), "silt", "a note", ircconn.SayOptions{})
			if err != nil || len(sent) != 1 || sent[0].MsgID == "" || sent[0].Target != "silt" {
				t.Fatalf("sent = %+v (%v)", sent, err)
			}
			if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
				t.Fatalf("the delivered copy arrived as a second message: %+v", extra)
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
