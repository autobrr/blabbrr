package ircconn_test

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// throttlingServer welcomes the first connection, closes it a moment later and
// refuses every one after it. It returns when each connection came in.
func throttlingServer(t *testing.T) (string, <-chan time.Time) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	opened := make(chan time.Time, 100)
	go func() {
		for first := true; ; first = false {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			select {
			case opened <- time.Now():
			case <-t.Context().Done():
				return
			}
			for lines := bufio.NewScanner(conn); lines.Scan(); {
				if strings.HasPrefix(lines.Text(), "USER ") {
					break
				}
			}
			if first {
				_, _ = conn.Write([]byte(":net.example 001 silt :Welcome\r\n:net.example 422 silt :No message of the day\r\n"))
				select {
				case <-time.After(30 * time.Millisecond):
				case <-t.Context().Done():
				}
			}
			_, _ = conn.Write([]byte("ERROR :Reconnecting too fast\r\n"))
			_ = conn.Close()
		}
	}()
	return listener.Addr().String(), opened
}

func reconnects(t *testing.T, timing ircconn.Timing, count int) []time.Duration {
	t.Helper()
	address, opened := throttlingServer(t)
	session := ircconn.Start(t.Context(), ircconn.Config{Address: address, Nick: "silt", Timing: timing}, newRecorder())
	t.Cleanup(session.Stop)
	gaps := make([]time.Duration, 0, count)
	for last := <-opened; len(gaps) < count; {
		select {
		case next := <-opened:
			gaps = append(gaps, next.Sub(last))
			last = next
		case <-time.After(10 * time.Second):
			t.Fatalf("no reconnect after %v", gaps)
		}
	}
	return gaps
}

func TestReconnectsSlowDownWhenTheServerKeepsClosingTheConnection(t *testing.T) {
	timing := fastTiming
	timing.MaxBackoff = 400 * time.Millisecond
	gaps := reconnects(t, timing, 5)
	if gaps[0] >= 90*time.Millisecond+timing.ReconnectDelay {
		t.Errorf("the first reconnect waited %v, want the usual %v", gaps[0], timing.ReconnectDelay)
	}
	for index, least := range []time.Duration{100, 200, 400, 400} {
		if gap := gaps[index+1]; gap < (least-20)*time.Millisecond {
			t.Errorf("reconnect %d waited %v, want at least %v", index+2, gap, least*time.Millisecond)
		}
	}
}

func TestReconnectsStayQuickAfterAConnectionThatLasted(t *testing.T) {
	timing := fastTiming
	timing.MaxBackoff = 5 * time.Second
	timing.Settled = time.Millisecond
	for index, gap := range reconnects(t, timing, 6) {
		if gap > time.Second {
			t.Errorf("reconnect %d waited %v, want about %v", index+1, gap, timing.ReconnectDelay)
		}
	}
}

func TestStoppingEndsTheWaitBeforeAReconnect(t *testing.T) {
	timing := fastTiming
	timing.ReconnectDelay = 100 * time.Millisecond
	timing.MaxBackoff = time.Hour
	address, opened := throttlingServer(t)
	session := ircconn.Start(t.Context(), ircconn.Config{Address: address, Nick: "silt", Timing: timing}, newRecorder())
	for range 5 {
		<-opened
	}
	<-time.After(timing.ReconnectDelay * 2)
	began := time.Now()
	session.Stop()
	if took := time.Since(began); took > 500*time.Millisecond {
		t.Errorf("stopping took %v while a reconnect waited", took)
	}
}
