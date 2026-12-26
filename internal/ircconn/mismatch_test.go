package ircconn_test

import (
	"crypto/tls"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// replyAndClose accepts connections, reads the first bytes, sends reply and closes.
func replyAndClose(t *testing.T, listener net.Listener, reply string) string {
	t.Helper()
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Read(make([]byte, 512))
			_, _ = io.WriteString(conn, reply)
			_ = conn.Close()
		}
	}()
	return listener.Addr().String()
}

func TestAWrongTLSSettingIsNamed(t *testing.T) {
	listen := func() net.Listener {
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return listener
	}
	certificate, err := simnet.Certificate(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	secure := tls.NewListener(listen(), &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
	for _, row := range []struct {
		name, address string
		tls           bool
		want          string
	}{
		{"TLS on for a plain port", replyAndClose(t, listen(), ":net.example NOTICE * :*** Looking up your hostname\r\n"), true, "the server does not use TLS on this port. Turn TLS off, or use the port for TLS, which is usually 6697"},
		{"TLS off for a TLS port", replyAndClose(t, secure, ""), false, "the server closed the connection without an answer. If this port uses TLS, turn TLS on"},
		{"a plain server that answers and closes", replyAndClose(t, listen(), ":net.example NOTICE * :Try again later\r\n"), false, "Disconnected by server"},
	} {
		t.Run(row.name, func(t *testing.T) {
			sink := newRecorder()
			session := ircconn.Start(t.Context(), ircconn.Config{Address: row.address, TLS: row.tls, Nick: "silt", Timing: fastTiming}, sink)
			t.Cleanup(session.Stop)
			sink.waitFor(t, "the reason", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
				return slices.ContainsFunc(statuses, func(status ircconn.Status) bool {
					return status.Phase == domain.PhaseWaiting && status.Detail == row.want
				})
			})
		})
	}
}
