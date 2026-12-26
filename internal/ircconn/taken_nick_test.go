package ircconn_test

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// cutNicks serves one connection as solanum does: it cuts a nick to nine
// characters and then looks for it among the held and the taken ones. It hangs
// up when the client asks for more than 20 nicks.
func cutNicks(conn net.Conn, taken, held []string) {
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
		if slices.Contains(held, asked) {
			_, _ = fmt.Fprintf(conn, ":net.example 437 * %s :Nick/channel is temporarily unavailable\r\n", asked)
			continue
		}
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
		held  []string
		want  string
	}{
		{"wanderer", []string{"wanderer"}, nil, "wanderer_"},
		{"wanderers", []string{"wanderers"}, nil, "wandere_1"},
		{"wanderers", []string{"wanderers", "wandere_1", "wandere_2"}, nil, "wandere_3"},
		{"wanderers-home", []string{"wanderers"}, nil, "wandere_0"},
		{"wanderer", nil, []string{"wanderer"}, "wanderer_"},
		{"wanderers", nil, []string{"wanderers"}, "wandere_1"},
		{"wanderers", []string{"wandere_1"}, []string{"wanderers"}, "wandere_2"},
	} {
		t.Run(fmt.Sprintf("%s taken %v held %v", test.nick, test.taken, test.held), func(t *testing.T) {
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
					go cutNicks(conn, test.taken, test.held)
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

func TestAHeldChannelStillSaysWhyItRefuses(t *testing.T) {
	const reason = "Nick/channel is temporarily unavailable"
	session, sink := refusingSession(t, func(line string, _ int) string {
		if strings.HasPrefix(line, "JOIN #held") {
			return ":server 437 tester #held :" + reason + "\r\n"
		}
		return pong(line)
	})
	sink.waitFor(t, "a connection", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return slices.ContainsFunc(statuses, func(status ircconn.Status) bool { return status.Nick == "tester" })
	})
	_, err := session.Follow(t.Context(), "#held")
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != reason {
		t.Fatalf("following a held channel gave %v", err)
	}
}
