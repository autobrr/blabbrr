package ircconn_test

import (
	"bufio"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// guardNick serves one connection as a network whose services rename anyone
// who takes the nick without signing in. It signs the client in on the PING
// numbered signIn, hangs up on the fourth and returns the nicks the client
// asked for.
func guardNick(conn net.Conn, signIn int) []string {
	defer conn.Close()
	var asked []string
	current, pings := "", 0
	for lines := bufio.NewScanner(conn); lines.Scan(); {
		command, rest, _ := strings.Cut(lines.Text(), " ")
		switch command {
		case "PING":
			if pings++; pings == 4 {
				return asked
			}
			if pings == signIn {
				_, _ = fmt.Fprintf(conn, ":net.example 900 %[1]s %[1]s!u@h mira :You are now logged in as mira\r\n", current)
			}
			_, _ = fmt.Fprintf(conn, ":net.example PONG net.example %s\r\n", rest)
		case "NICK":
			asked = append(asked, rest)
			if rest == current {
				continue
			}
			if current == "" {
				_, _ = fmt.Fprintf(conn, ":net.example 001 %[1]s :Welcome\r\n:net.example 422 %[1]s :No MOTD\r\n", rest)
			} else {
				_, _ = fmt.Fprintf(conn, ":%s!u@h NICK %s\r\n", current, rest)
			}
			if current = rest; signIn > 0 && pings >= signIn {
				continue
			}
			current = fmt.Sprintf("Guest%d", len(asked))
			_, _ = fmt.Fprintf(conn, ":%s!u@h NICK %s\r\n", rest, current)
		}
	}
	return asked
}

// guardedSession starts a session as mira against guardNick, and returns the
// nicks asked for on each of its first two connections.
func guardedSession(t *testing.T, signIn int) (*ircconn.Session, *recorder, <-chan []string) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	connections := make(chan []string, 2)
	go func() {
		for range cap(connections) {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			asked := guardNick(conn, signIn)
			select {
			case connections <- asked:
			case <-t.Context().Done():
				return
			}
		}
	}()
	timing := fastTiming
	timing.Timeout, timing.KeepAlive = time.Second, time.Second
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: listener.Addr().String(), Nick: "mira", Timing: timing}, sink)
	t.Cleanup(session.Stop)
	return session, sink, connections
}

func nextConnection(t *testing.T, connections <-chan []string) []string {
	t.Helper()
	select {
	case asked := <-connections:
		return asked
	case <-time.After(3 * waitLimit):
		t.Fatal("the connection did not end")
		return nil
	}
}

func TestANickTheNetworkTakesTwiceIsLeftAlone(t *testing.T) {
	for _, test := range []struct {
		name   string
		signIn int
		want   int
	}{
		{"until the next connection", 0, 2},
		{"until sign-in", 2, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, _, connections := guardedSession(t, test.signIn)
			for range 2 {
				asked := nextConnection(t, connections)
				wanted := slices.DeleteFunc(slices.Clone(asked), func(nick string) bool { return nick != "mira" })
				if len(wanted) != test.want {
					t.Errorf("a connection asked for %v, want mira %d times", asked, test.want)
				}
			}
		})
	}
}

func TestAGivenNickThePersonPicksIsKept(t *testing.T) {
	t.Parallel()
	session, sink, connections := guardedSession(t, 0)
	sink.waitFor(t, "the second given nick", lastNick("Guest2"))
	if _, err := session.Rename(t.Context(), "Guest2"); err != nil {
		t.Fatal(err)
	}
	nextConnection(t, connections)
	if asked := nextConnection(t, connections); len(asked) == 0 || asked[0] != "Guest2" {
		t.Errorf("the next connection asked for %v, want Guest2 first", asked)
	}
}
