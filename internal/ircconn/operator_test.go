package ircconn_test

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOperatorStatusFollowsOurUserModesOnly(t *testing.T) {
	server := startNetwork(t, simnet.Options{MotdReplies: map[string][]string{
		"unrelated": {
			":sim.test MODE #room +o reader",
			":sim.test MODE other +o",
			":sim.test 381 other :You are now an IRC operator",
			":other!user@host 381 reader :You are now an IRC operator",
			":sim.test 351 reader :unrelated replies complete",
		},
		"confirmed": {":sim.test 381 reader :You are now an IRC operator"},
		"lost":      {":sim.test MODE reader +i-o"},
		"back":      {":sim.test MODE reader -i+o"},
		"plain":     {":sim.test 221 reader +i"},
	}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "reader"})
	sink.waitFor(t, "ready", lastNick("reader"))
	if err := session.Quote(t.Context(), "MOTD unrelated"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "unrelated replies", hasLine(func(l ircconn.Line) bool { return l.Text == "unrelated replies complete" }))
	var connection string
	sink.waitFor(t, "original connection", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		for _, status := range statuses {
			if status.Operator {
				t.Error("channel modes and replies for other people do not confer IRC operator status")
			}
			connection = status.Connection
		}
		return connection != ""
	})
	for index, command := range []string{"confirmed", "lost", "back", "plain"} {
		if err := session.Quote(t.Context(), "MOTD "+command); err != nil {
			t.Fatal(err)
		}
		sink.waitFor(t, "operator change", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
			ready := 0
			for _, status := range statuses {
				if status.Phase != domain.PhaseReady {
					continue
				}
				if status.Connection != connection || status.Operator != (ready%2 == 1) {
					t.Errorf("unexpected operator change at %s", command)
				}
				ready++
			}
			return ready == index+2
		})
	}
	sink.waitFor(t, "user mode reply", hasLine(func(l ircconn.Line) bool { return l.Text == "+i" }))
}

func TestOperatorSignInNeverRetriesOrCrossesAReconnect(t *testing.T) {
	var sent atomic.Int32
	secondRequest := make(chan struct{})
	server := startNetwork(t, simnet.Options{
		Operators: map[string]string{"simop": "loopback-only"},
		Received: func(line string) {
			if strings.HasPrefix(line, "OPER ") && sent.Add(1) == 2 {
				close(secondRequest)
			}
		},
	})
	server.HoldAnswers()
	session, sink := startSession(t, server, ircconn.Config{Nick: "reader"})
	connection := func(previous string) string {
		var current string
		sink.waitFor(t, "new connection", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
			if len(statuses) == 0 {
				return false
			}
			last := statuses[len(statuses)-1]
			current = last.Connection
			return last.Phase == domain.PhaseReady && current != "" && current != previous && !last.Operator
		})
		return current
	}
	first := connection("")
	if err := session.SignInOperator(t.Context(), first, "simop", "loopback-only"); !errors.Is(err, ircconn.ErrUnanswered) {
		t.Fatal("wanted a timeout without confirmation")
	}
	result := make(chan error, 1)
	go func() {
		select {
		case result <- session.SignInOperator(t.Context(), first, "simop", "loopback-only"):
		case <-t.Context().Done():
		}
	}()
	select {
	case <-secondRequest:
	case <-time.After(waitLimit):
		t.Fatal("operator request not sent")
	}
	if err := session.SignInOperator(t.Context(), first, "simop", "loopback-only"); !errors.Is(err, ircconn.ErrRefused) {
		t.Fatal("concurrent sign-in was not refused")
	}
	server.DropConnections()
	select {
	case err := <-result:
		if !errors.Is(err, ircconn.ErrOffline) {
			t.Fatal("wanted a disconnect while waiting for confirmation")
		}
	case <-time.After(waitLimit):
		t.Fatal("the pending request did not end on disconnect")
	}
	second := connection(first)
	server.ReleaseAnswers()
	dropped := false
	ctx := duringSend{Context: t.Context(), once: func() {
		if !dropped {
			dropped = true
			server.DropConnections()
			connection(second)
		}
	}}
	if err := session.SignInOperator(ctx, second, "simop", "loopback-only"); !dropped || !errors.Is(err, ircconn.ErrOffline) {
		t.Fatal("operator sign-in followed a different IRC connection")
	}
	if err := session.Quote(t.Context(), "VERSION"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "new connection responds", hasLine(func(l ircconn.Line) bool { return strings.Contains(l.Text, "Simnet-1.0") }))
	if sent.Load() != 2 {
		t.Fatal("a sign-in was retried")
	}
}
