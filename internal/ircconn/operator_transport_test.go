package ircconn

import (
	"errors"
	"net"
	"testing"

	"golang.org/x/time/rate"
)

type operatorTransport struct {
	net.Conn
	peer net.Addr
}

func (c operatorTransport) RemoteAddr() net.Addr { return c.peer }

func TestOperatorSignInRefusesUnprotectedPeersBeforeWriting(t *testing.T) {
	for _, transport := range []net.Conn{
		operatorTransport{peer: &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 6667}},
		operatorTransport{peer: &net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 6667}},
		operatorTransport{peer: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 6667}},
		operatorTransport{peer: &net.TCPAddr{}},
		operatorTransport{},
		nil,
	} {
		session := &Session{
			config:     Config{Address: "127.0.0.1:6667"},
			registered: true,
			connection: "active",
			transport:  transport,
			limiter:    rate.NewLimiter(rate.Inf, 1),
		}
		session.conn = session.newConnection(t.Context())
		err := session.SignInOperator(t.Context(), "active", "simop", "fixture")
		if !errors.Is(err, ErrOperatorTLS) {
			t.Errorf("unprotected transport %v returned %v, want the TLS requirement", transport, err)
		}
	}
}

func TestOperatorTransportUsesTheConnectedPeer(t *testing.T) {
	session := &Session{config: Config{Address: "irc.example.invalid:6697", TLS: true}}
	session.conn = session.newConnection(t.Context())
	remote := operatorTransport{peer: &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 6697}}
	session.transport = verifiedTLS{remote}
	if !session.operatorTransportAllowed() {
		t.Fatal("a remote IRC connection with certificate verification should allow operator sign-in")
	}
	session.transport = remote
	if session.operatorTransportAllowed() {
		t.Fatal("the saved TLS preference must not override a plaintext connection")
	}
	session.transport = operatorTransport{peer: &net.TCPAddr{IP: net.IPv6loopback, Port: 6667}}
	if !session.operatorTransportAllowed() {
		t.Fatal("an IPv6 loopback connection should allow operator sign-in")
	}
}
