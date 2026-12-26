package ircconn_test

import (
	"bufio"
	"io"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

func TestARefusedNickIsNamedAtOnce(t *testing.T) {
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
			// The server keeps waiting for a nick it can take.
			for lines := bufio.NewScanner(conn); lines.Scan(); {
				if nick, asked := strings.CutPrefix(lines.Text(), "NICK "); asked {
					_, _ = io.WriteString(conn, ":net.example 432 * "+nick+" :Erroneous Nickname\r\n")
				}
			}
			_ = conn.Close()
		}
	}()
	timing := fastTiming
	timing.Timeout, timing.KeepAlive = 2*waitLimit, 4*waitLimit
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: listener.Addr().String(), Nick: "bjørn", Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "the reason", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return slices.ContainsFunc(statuses, func(status ircconn.Status) bool {
			return status.Phase == domain.PhaseWaiting && status.Detail == "the server refused the nick bjørn: Erroneous Nickname"
		})
	})
}
