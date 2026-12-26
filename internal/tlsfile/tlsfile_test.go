package tlsfile

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

type renewal struct {
	cert, key []byte
	expires   time.Time
}

func renewed(t *testing.T, expires time.Time) renewal {
	t.Helper()
	certificate, err := simnet.Certificate(expires)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return renewal{
		cert:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}),
		key:     pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
		expires: parsed.NotAfter,
	}
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestARenewedCertificateIsServedWithoutARestart(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "irc.crt"), filepath.Join(dir, "irc.key")
	old, fresh := renewed(t, time.Now().Add(time.Hour)), renewed(t, time.Now().Add(48*time.Hour))
	write(t, cert, old.cert)
	write(t, key, old.key)
	config, err := Config(cert, key, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.(*tls.Conn).HandshakeContext(t.Context())
			_ = conn.Close()
		}
	}()
	expect := func(when string, want renewal) {
		t.Helper()
		dialer := &tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}} //nolint:gosec // G402: the test trusts its own throwaway certificate
		conn, err := dialer.DialContext(t.Context(), "tcp", listener.Addr().String())
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		defer conn.Close()
		if got := conn.(*tls.Conn).ConnectionState().PeerCertificates[0].NotAfter; !got.Equal(want.expires) {
			t.Errorf("%s the listener served the certificate until %v, want %v", when, got, want.expires)
		}
	}
	expect("at first", old)
	write(t, cert, fresh.cert)
	expect("before the key changed", old)
	write(t, key, fresh.key)
	if err := os.Chmod(key, 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		expect("while the key cannot be read", old)
	}
	if err := os.Chmod(key, 0o600); err != nil {
		t.Fatal(err)
	}
	expect("after the renewal", fresh)
	if err := os.Remove(cert); err != nil {
		t.Fatal(err)
	}
	expect("without the file", fresh)
}

func TestAMissingCertificateIsRefusedAtTheStart(t *testing.T) {
	dir := t.TempDir()
	if _, err := Config(filepath.Join(dir, "irc.crt"), filepath.Join(dir, "irc.key"), zerolog.Nop()); err == nil {
		t.Fatal("a listener without a certificate file started")
	}
}
