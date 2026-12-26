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
					asked := guardNick(conn, test.signIn)
					select {
					case connections <- asked:
					case <-t.Context().Done():
						return
					}
				}
			}()
			timing := fastTiming
			timing.Timeout, timing.KeepAlive = time.Second, time.Second
			session := ircconn.Start(t.Context(), ircconn.Config{Address: listener.Addr().String(), Nick: "mira", Timing: timing}, newRecorder())
			t.Cleanup(session.Stop)
			for _, connection := range []string{"first", "second"} {
				select {
				case asked := <-connections:
					wanted := slices.DeleteFunc(asked, func(nick string) bool { return nick != "mira" })
					if len(wanted) != test.want {
						t.Errorf("the %s connection asked for the nick %d times, want %d", connection, len(wanted), test.want)
					}
				case <-time.After(3 * waitLimit):
					t.Fatalf("the %s connection did not end", connection)
				}
			}
		})
	}
}
