package ircconn_test

import (
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func tlsNetwork(t *testing.T, expires time.Time) (*simnet.Server, string) {
	t.Helper()
	cert, err := simnet.Certificate(expires)
	if err != nil {
		t.Fatal(err)
	}
	server := startNetwork(t, simnet.Options{
		TLS:      &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		Accounts: map[string]string{"reader": "fixture"}, Upstreams: []simnet.Upstream{{Name: "Example", Host: "irc.example.test"}},
	})
	return server, fmt.Sprintf("%x", sha256.Sum256(cert.Certificate[0]))
}

func TestUntrustedCertificateReportsLeafFingerprint(t *testing.T) {
	server, pin := tlsNetwork(t, time.Now().Add(time.Hour))
	_, r := startSession(t, server, ircconn.Config{Nick: "reader", TLS: true})
	r.waitFor(t, "certificate refusal", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		for _, s := range statuses {
			if s.Phase == domain.PhaseWaiting {
				if !strings.Contains(s.Detail, pin) {
					t.Fatalf("expected %s in %q", pin, s.Detail)
				}
				return true
			}
		}
		return false
	})
}

func TestOnlyPinnedCertificatesConnectAndList(t *testing.T) {
	normal, one := tlsNetwork(t, time.Now().Add(time.Hour))
	expired, two := tlsNetwork(t, time.Now().Add(-time.Hour))
	var bytes []string
	for i := 0; i < len(one); i += 2 {
		bytes = append(bytes, one[i:i+2])
	}
	for _, tc := range []struct {
		name    string
		server  *simnet.Server
		pins    []string
		refused string
	}{
		{"no pins", normal, nil, one},
		{"wrong", normal, []string{two}, one},
		{"matching", normal, []string{one}, ""},
		{"colon", normal, []string{strings.ToUpper(strings.Join(bytes, ":"))}, ""},
		{"first", normal, []string{one, two}, ""},
		{"expired", expired, []string{one, two}, ""},
		{"changed", expired, []string{one}, two},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, r := startSession(t, tc.server, ircconn.Config{Nick: "guest", TLS: true, Pins: tc.pins})
			r.waitFor(t, "ready or rejected", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
				for _, s := range statuses {
					if s.Phase == domain.PhaseReady || s.Phase == domain.PhaseWaiting {
						if (s.Phase == domain.PhaseReady) != (tc.refused == "") || string(s.Untrusted) != tc.refused {
							t.Fatalf("unexpected status %+v", s)
						}
						return true
					}
				}
				return false
			})
			networks, err := ircconn.ListBouncerNetworks(t.Context(), ircconn.BouncerLogin{Address: tc.server.Addr(), TLS: true, Pins: tc.pins, Username: "reader", Password: "fixture"})
			if tc.refused == "" {
				if err != nil || len(networks) != 1 {
					t.Fatalf("listing %v: %v", networks, err)
				}
			} else if pin, ok := errors.AsType[domain.UntrustedCertificateError](err); !ok || string(pin) != tc.refused {
				t.Fatalf("listing: %v", err)
			}
		})
	}
}

func TestCertificateWarningSurvivesRetry(t *testing.T) {
	server, pin := tlsNetwork(t, time.Now().Add(time.Hour))
	_, r := startSession(t, server, ircconn.Config{Nick: "guest", TLS: true})
	r.waitFor(t, "two refusals", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		seen := 0
		for _, s := range statuses {
			if string(s.Untrusted) == pin {
				seen++
			} else if seen > 0 {
				t.Fatalf("certificate disappeared during retry: %+v", s)
			}
		}
		return seen >= 2
	})
}

func TestAutomaticReconnectRefusesRotatedLeaf(t *testing.T) {
	var active atomic.Pointer[tls.Certificate]
	rotate := func() string {
		cert, err := simnet.Certificate(time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		active.Store(&cert)
		return fmt.Sprintf("%x", sha256.Sum256(cert.Certificate[0]))
	}
	pin := rotate()
	server := startNetwork(t, simnet.Options{TLS: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return active.Load(), nil }}})
	_, r := startSession(t, server, ircconn.Config{Nick: "guest", TLS: true, Pins: []string{pin}})
	r.waitFor(t, "initial pinned login", lastNick("guest"))
	next := rotate()
	server.DropConnections()
	r.waitFor(t, "changed certificate", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return string(statuses[len(statuses)-1].Untrusted) == next
	})
}
