package ircconn

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type verifiedTLS struct{ net.Conn }

func fingerprint(der []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(der))
}

func dial(ctx context.Context, timeout time.Duration, network, address string, encrypted bool, values []string) (net.Conn, error) {
	pins, err := domain.CertificatePins(values, encrypted)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: timeout}
	if !encrypted {
		return d.DialContext(ctx, network, address)
	}
	secure := tls.Dialer{NetDialer: d, Config: &tls.Config{MinVersion: tls.VersionTLS12}}
	if len(pins) > 0 {
		secure.Config.InsecureSkipVerify = true
		secure.Config.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("missing server certificate")
			}
			pin := fingerprint(state.PeerCertificates[0].Raw)
			if !slices.Contains(pins, pin) {
				return domain.UntrustedCertificateError(pin)
			}
			return nil
		}
	}
	conn, err := secure.DialContext(ctx, network, address)
	if refusal, ok := errors.AsType[*tls.CertificateVerificationError](err); ok && len(refusal.UnverifiedCertificates) > 0 {
		return nil, domain.UntrustedCertificateError(fingerprint(refusal.UnverifiedCertificates[0].Raw))
	}
	if err != nil {
		return nil, err
	}
	return verifiedTLS{conn}, nil
}
