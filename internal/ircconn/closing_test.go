package ircconn_test

import (
	"bufio"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// closingServer answers each connection with the next of the replies, closes
// it, and stops listening after the last.
func closingServer(t *testing.T, replies ...string) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		defer func() { _ = listener.Close() }()
		for _, reply := range replies {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			for lines := bufio.NewScanner(conn); lines.Scan(); {
				if strings.HasPrefix(lines.Text(), "USER ") {
					break
				}
			}
			_, _ = conn.Write([]byte(reply))
			_ = conn.Close()
		}
	}()
	return listener.Addr().String()
}

func waitingWith(detail string) func([]ircconn.Line, []ircconn.Status) bool {
	return func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return slices.ContainsFunc(statuses, func(status ircconn.Status) bool {
			return status.Phase == domain.PhaseWaiting && strings.Contains(status.Detail, detail)
		})
	}
}

func TestSessionSaysWhyTheServerClosedTheConnection(t *testing.T) {
	const (
		banned   = ":net.example 465 silt :You are banned from this server: spam\r\nERROR :Closing Link: silt (Banned)\r\n"
		welcome  = ":net.example 001 silt :Welcome\r\n:net.example 422 silt :No message of the day\r\n"
		killed   = "ERROR :Closing Link: silt (Killed (mira (time to go)))\r\n"
		tooQuick = "ERROR :Reconnecting too fast\r\n"
	)
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: closingServer(t, banned, welcome+killed, tooQuick), Nick: "silt", Timing: fastTiming}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "the ban", waitingWith("The server said: You are banned from this server: spam"))
	sink.waitFor(t, "the kill", waitingWith("The server said: Closing Link: silt (Killed (mira (time to go)))"))
	sink.waitFor(t, "the kill in the server buffer", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindError && line.Text == "The server closed the connection: Closing Link: silt (Killed (mira (time to go)))"
	}))
	sink.waitFor(t, "a refused reconnect", waitingWith("The server said: Reconnecting too fast"))
	sink.waitFor(t, "a server that is gone", waitingWith("connection refused"))

	sink = newRecorder()
	never := ircconn.Start(t.Context(), ircconn.Config{Address: closingServer(t, banned), Nick: "silt", Timing: fastTiming}, sink)
	t.Cleanup(never.Stop)
	sink.waitFor(t, "a server that is gone after a ban", waitingWith("connection refused"))
}
