package ircconn_test

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOnConnectNeedsConfirmedLoginAndRunsOnlyOnce(t *testing.T) {
	for _, test := range []struct {
		name, account, password string
		run                     bool
	}{
		{"no account", "", "", true}, {"SASL", "reader", "disposable-login", true}, {"NickServ", "", "disposable-login", true}, {"timeout", "reader", "wrong", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sent atomic.Int32
			server := startNetwork(t, simnet.Options{Accounts: map[string]string{"reader": "disposable-login"}, Received: func(line string) {
				if strings.HasPrefix(line, "MODE ") {
					sent.Add(1)
				}
			}})
			server.Join("Gate", "#ordinary")
			session, sink := startSession(t, server, ircconn.Config{Nick: "reader", Account: test.account, AccountPassword: test.password,
				Channels: []ircconn.Channel{{Name: "#ordinary"}},
				OnConnect: []ircmsg.Message{
					ircmsg.MakeMessage(nil, "", "MODE", "ignored", "+R"),
					ircmsg.MakeMessage(nil, "", "PRIVMSG", "Gate", "disposable-marker"),
					ircmsg.MakeMessage(nil, "", "PRIVMSG", "missing", "disposable-marker"),
				}})
			sink.waitFor(t, "ordinary chat", lastNick("reader"))
			if test.run {
				sink.waitFor(t, "redacted missing bot", hasLine(func(l ircconn.Line) bool { return strings.Contains(l.Text, "On connect step 3") }))
			}
			if !test.run {
				sink.waitFor(t, "skipped after timeout", hasLine(func(l ircconn.Line) bool { return strings.Contains(l.Text, "Skipped On connect") }))
			}
			server.Say("NickServ", "reader", "You are now identified")
			session.Join(ircconn.Channel{Name: "#extra"})
			sink.waitFor(t, "a second ready event", hasLine(func(l ircconn.Line) bool { return l.Kind == domain.KindJoin && l.Self && l.Target == "#extra" }))
			want := int32(0)
			if test.run {
				want = 1
			}
			if sent.Load() != want {
				t.Fatalf("MODE sent %d times, want %d", sent.Load(), want)
			}
			sink.mu.Lock()
			defer sink.mu.Unlock()
			if slices.ContainsFunc(sink.lines, func(l ircconn.Line) bool { return strings.Contains(l.Text, "disposable-") }) {
				t.Fatal("bot credential leaked to chat")
			}
		})
	}
}

func TestOnConnectSkipsJoinsAfterRefusalTimeoutOrLoss(t *testing.T) {
	for _, cause := range []string{"refusal", "timeout", "loss", "success", "server refusal", "ignored"} {
		t.Run(cause, func(t *testing.T) {
			var joined, ordinary atomic.Int32
			options := simnet.Options{IgnoreSAJoin: cause == "ignored", Operators: map[string]string{"alex": "disposable-password"}, Received: func(line string) {
				if strings.HasPrefix(line, "SAJOIN ") {
					joined.Add(1)
				}
				if strings.HasPrefix(line, "JOIN #only") {
					ordinary.Add(1)
				}
			}}
			server := startNetwork(t, options)
			if cause == "timeout" {
				server.HoldAnswers()
			}
			password := "disposable-password"
			if cause == "refusal" {
				password = "disposable-wrong"
			}
			commands := []ircmsg.Message{ircmsg.MakeMessage(nil, "", "OPER", "alex", password)}
			if cause == "loss" {
				commands = append(commands, ircmsg.MakeMessage(nil, "", "MODE", "reader", "-o"))
				for range 4 {
					commands = append(commands, ircmsg.MakeMessage(nil, "", "MODE", "reader", "+i"))
				}
			}
			if cause == "server refusal" {
				commands = append(commands, ircmsg.MakeMessage(nil, "", "SAJOIN", "another", "#only"))
			} else {
				commands = append(commands, ircmsg.MakeMessage(nil, "", "SAJOIN", "#only"))
			}
			timing := fastTiming
			timing.SendInterval = 30 * time.Millisecond
			sink := newRecorder()
			session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Timing: timing, Nick: "reader", Channels: []ircconn.Channel{{Name: "#only"}}, OnConnect: commands}, sink)
			defer session.Stop()
			if cause != "success" {
				sink.waitFor(t, "redacted step failure", hasLine(func(l ircconn.Line) bool {
					return l.Kind == domain.KindError && strings.Contains(l.Text, "On connect step") && !strings.Contains(l.Text, "disposable-")
				}))
			}
			sink.waitFor(t, "ordinary chat still available", hasLine(func(l ircconn.Line) bool { return l.Kind == domain.KindJoin && l.Self && l.Target == "#only" }))
			server.ReleaseAnswers()
			if _, err := session.Say(t.Context(), "#only", "still here", ircconn.SayOptions{}); err != nil {
				t.Fatal(err)
			}
			wantJoin, wantOrdinary := int32(0), int32(1)
			if cause == "success" || cause == "server refusal" || cause == "ignored" {
				wantJoin = 1
			}
			if cause == "success" {
				wantOrdinary = 0
			}
			if joined.Load() != wantJoin || ordinary.Load() != wantOrdinary {
				t.Fatalf("SAJOIN and JOIN counts %d %d, want %d %d", joined.Load(), ordinary.Load(), wantJoin, wantOrdinary)
			}
		})
	}
}

func TestOnConnectModeTargetsTheNickGrantedAtRegistration(t *testing.T) {
	modes := make(chan string, 1)
	server := startNetwork(t, simnet.Options{Received: func(line string) {
		if strings.HasPrefix(line, "MODE ") {
			select {
			case modes <- line:
			case <-t.Context().Done():
			}
		}
	}})
	server.Join("reader", "#taken")
	_, sink := startSession(t, server, ircconn.Config{Nick: "reader", OnConnect: []ircmsg.Message{ircmsg.MakeMessage(nil, "", "MODE", "reader", "+R")}})
	var nick string
	sink.waitFor(t, "a different nick", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		if len(statuses) == 0 {
			return false
		}
		latest := statuses[len(statuses)-1]
		nick = latest.Nick
		return latest.Phase == domain.PhaseReady && nick != "" && nick != "reader"
	})
	select {
	case line := <-modes:
		if line != "MODE "+nick+" +R" {
			t.Fatal("mode used the configured nick")
		}
	case <-time.After(waitLimit):
		t.Fatal("missing user mode")
	}
}

func TestPartDuringOperatorSignInCancelsTheDeferredJoin(t *testing.T) {
	var joined atomic.Int32
	pending := make(chan struct{})
	server := startNetwork(t, simnet.Options{Operators: map[string]string{"alex": "disposable"}, Received: func(line string) {
		if strings.HasPrefix(line, "OPER ") {
			close(pending)
		}
		if strings.HasPrefix(line, "SAJOIN ") || strings.HasPrefix(line, "JOIN ") {
			joined.Add(1)
		}
	}})
	server.HoldAnswers()
	session, sink := startSession(t, server, ircconn.Config{Nick: "reader", Channels: []ircconn.Channel{{Name: "#only"}}, OnConnect: []ircmsg.Message{
		ircmsg.MakeMessage(nil, "", "OPER", "alex", "disposable"),
		ircmsg.MakeMessage(nil, "", "SAJOIN", "#only"),
		ircmsg.MakeMessage(nil, "", "PRIVMSG", "missing", "hello"),
	}})
	select {
	case <-pending:
	case <-time.After(waitLimit):
		t.Fatal("missing sign-in")
	}
	session.Part("#only", "")
	server.ReleaseAnswers()
	sink.waitFor(t, "last step", hasLine(func(l ircconn.Line) bool { return strings.Contains(l.Text, "On connect step 3") }))
	if joined.Load() != 0 {
		t.Fatal("the sequence rejoined a channel after Part")
	}
}
