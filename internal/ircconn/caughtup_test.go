package ircconn_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestCaughtUpWaitsForEverythingTheServerSaidBefore(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Second)
	for i := range 200 {
		server.Say("zeph", "#chat", fmt.Sprintf("line %d", i))
	}
	if err := session.CaughtUp(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	said := 0
	for _, line := range sink.lines {
		if line.Nick == "zeph" && line.Text == fmt.Sprintf("line %d", said) {
			said++
		}
	}
	if said != 200 {
		t.Fatalf("%d of 200 messages had arrived", said)
	}
}

func TestCaughtUpWaitsForAMessageOfYourOwnToBeSaved(t *testing.T) {
	_, session, _ := chatting(t, modern, simnet.Options{}, time.Second)
	saving, saved := make(chan struct{}), make(chan struct{})
	sent := make(chan error, 1)
	go func() {
		_, err := session.Say(t.Context(), "#chat", "mine", savedBy(func() (func(ircconn.Line), error) {
			close(saving)
			<-saved
			return nil, nil
		}))
		select {
		case sent <- err:
		case <-t.Context().Done():
		}
	}()
	<-saving
	early, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := session.CaughtUp(early, session.Generation()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caught up before the message was saved: %v", err)
	}
	close(saved)
	if err := session.CaughtUp(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
}

func TestCaughtUpFailsOnceTheConnectionIsAnother(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Second)
	before := session.Generation()
	if err := session.CaughtUp(t.Context(), 0); !errors.Is(err, ircconn.ErrOffline) {
		t.Errorf("no connection caught up: %v", err)
	}
	server.DropConnections()
	if err := session.CaughtUp(t.Context(), before); !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("a lost connection caught up: %v", err)
	}
	sink.waitFor(t, "a new connection", func([]ircconn.Line, []ircconn.Status) bool { return session.Generation() > before })
	if err := session.CaughtUp(t.Context(), before); !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("the connection before caught up: %v", err)
	}
	if err := session.CaughtUp(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
}

func TestCaughtUpEndsWithTheConnection(t *testing.T) {
	var server *simnet.Server
	var asking atomic.Bool
	server, session, _ := chatting(t, modern, simnet.Options{Received: func(line string) {
		if asking.Load() && strings.Contains(line, "PING") {
			server.DropConnections()
		}
	}}, time.Second)
	asking.Store(true)
	began := time.Now()
	if err := session.CaughtUp(t.Context(), session.Generation()); !errors.Is(err, ircconn.ErrOffline) || time.Since(began) > time.Second {
		t.Fatalf("a lost connection gives %v after %s", err, time.Since(began))
	}
}

func savedBy(save func() (func(ircconn.Line), error)) ircconn.SayOptions {
	return ircconn.SayOptions{Sent: func(ircconn.Line) func() (func(ircconn.Line), error) { return save }}
}
