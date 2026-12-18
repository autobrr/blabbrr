package domain

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
)

func CertificatePins(values []string, encrypted bool) ([]string, error) {
	if len(values) > 0 && !encrypted {
		return nil, errors.New("turn on TLS to use certificate fingerprints")
	}
	var pins []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if len(value) == 95 {
			for i := 2; i < len(value); i += 3 {
				if value[i] != ':' {
					return nil, errFingerprint
				}
			}
			value = strings.ReplaceAll(value, ":", "")
		}
		if len(value) != 64 {
			return nil, errFingerprint
		}
		if _, err := hex.DecodeString(value); err != nil {
			return nil, errFingerprint
		}
		pin := strings.ToLower(value)
		if !slices.Contains(pins, pin) {
			pins = append(pins, pin)
		}
	}
	return pins, nil
}

var errFingerprint = errors.New("use 64 hex characters per SHA-256 fingerprint, with optional colons")

type UntrustedCertificateError string

func (pin UntrustedCertificateError) Error() string {
	return "The TLS certificate is not trusted.\nSHA-256 fingerprint\n" + string(pin)
}
