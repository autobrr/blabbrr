package ircconn_test

import (
	"bufio"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// cutNicks serves one connection as solanum does: it cuts a nick to nine
// characters and then looks for it among the taken ones. It hangs up when the
// client asks for more than 20 nicks.
func cutNicks(conn net.Conn, taken []string) {
	defer conn.Close()
	nick, asks := "", 0
	for lines := bufio.NewScanner(conn); lines.Scan(); {
		asked, found := strings.CutPrefix(lines.Text(), "NICK ")
		if !found {
			continue
		}
		if asks++; asks > 20 {
			return
		}
		asked = asked[:min(len(asked), 9)]
		if slices.Contains(taken, asked) {
			_, _ = fmt.Fprintf(conn, ":net.example 433 * %s :Nickname is already in use.\r\n", asked)
			continue
		}
		if nick == "" {
			nick = asked
			_, _ = fmt.Fprintf(conn, ":net.example 001 %[1]s :Welcome\r\n:net.example 422 %[1]s :No MOTD\r\n", nick)
		}
	}
}

func TestATakenNickOfFullLengthGetsAShorterStandIn(t *testing.T) {
	for _, test := range []struct {
		nick  string
		taken []string
		want  string
	}{
		{"wanderer", []string{"wanderer"}, "wanderer_"},
		{"wanderers", []string{"wanderers"}, "wandere_1"},
		{"wanderers", []string{"wanderers", "wandere_1", "wandere_2"}, "wandere_3"},
		{"wanderers-home", []string{"wanderers"}, "wandere_0"},
	} {
		t.Run(test.want, func(t *testing.T) {
			listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					go cutNicks(conn, test.taken)
				}
			}()
			sink := newRecorder()
			session := ircconn.Start(t.Context(), ircconn.Config{Address: listener.Addr().String(), Nick: test.nick, Timing: fastTiming}, sink)
			t.Cleanup(session.Stop)
			sink.waitFor(t, "a connection as "+test.want, func(_ []ircconn.Line, statuses []ircconn.Status) bool {
				return slices.ContainsFunc(statuses, func(status ircconn.Status) bool {
					return status.Phase == domain.PhaseReady && status.Nick == test.want
				})
			})
		})
	}
}
