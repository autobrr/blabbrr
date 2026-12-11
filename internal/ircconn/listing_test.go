package ircconn_test

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func startBouncer(t *testing.T) *simnet.Server {
	t.Helper()
	return startNetwork(t, simnet.Options{
		Accounts: map[string]string{"reader": "hunter2"},
		Upstreams: []simnet.Upstream{
			{Name: "Upload.cx", Host: "irc.upload.test", Port: 6697, TLS: true, Nick: "pip7", State: "connected"},
			{Name: "bits; and bobs", Host: "irc.bits.test", Port: 6667, Nick: "reader", State: "disconnected"},
		},
	})
}

func TestListingBouncerNetworksReturnsEachNetworkWithItsAddressAndNick(t *testing.T) {
	server := startBouncer(t)
	networks, err := ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: server.Addr(), Username: "reader", Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	want := []ircconn.BouncerNetwork{
		{ID: "2", Name: "bits; and bobs", Host: "irc.bits.test", Port: 6667, Nick: "reader", State: "disconnected"},
		{ID: "1", Name: "Upload.cx", Host: "irc.upload.test", Port: 6697, TLS: true, Nick: "pip7", State: "connected"},
	}
	if len(networks) != len(want) {
		t.Fatalf("want %d networks, got %+v", len(want), networks)
	}
	for index := range want {
		if networks[index] != want[index] {
			t.Errorf("network %d: want %+v, got %+v", index, want[index], networks[index])
		}
	}
}

func TestListingBouncerNetworksSaysWhenTheLoginIsRefused(t *testing.T) {
	server := startBouncer(t)
	_, err := ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: server.Addr(), Username: "reader", Password: "wrong"})
	if !errors.Is(err, ircconn.ErrLoginRefused) {
		t.Fatalf("want ErrLoginRefused, got %v", err)
	}
}

func TestListingBouncerNetworksSaysWhenTheServerIsAPlainNetwork(t *testing.T) {
	server := startNetwork(t, simnet.Options{Accounts: map[string]string{"reader": "hunter2"}})
	_, err := ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: server.Addr(), Username: "reader", Password: "hunter2"})
	if !errors.Is(err, ircconn.ErrNotABouncer) {
		t.Fatalf("want ErrNotABouncer, got %v", err)
	}
}

func TestListingBouncerNetworksSaysWhenThePortDoesNotSpeakTLS(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = conn.Write([]byte(":plain.test NOTICE * :hello\r\n"))
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _ = conn.Read(make([]byte, 512))
	}()
	_, err = ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: listener.Addr().String(), TLS: true, Username: "reader", Password: "hunter2"})
	if !errors.Is(err, ircconn.ErrNotTLS) {
		t.Fatalf("want ErrNotTLS, got %v", err)
	}
}

func TestListingBouncerNetworksReportsAnAddressThatRefusesTheConnection(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	_, err = ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: address, Username: "reader", Password: "hunter2"})
	if _, dialFailed := errors.AsType[*net.OpError](err); !dialFailed {
		t.Fatalf("want the dial error, got %v", err)
	}
}
