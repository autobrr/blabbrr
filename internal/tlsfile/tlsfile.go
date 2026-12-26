// Package tlsfile serves a TLS certificate from files that another program
// renews.
package tlsfile

import (
	"crypto/tls"
	"os"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/guard"
)

// Config is a server configuration that reads the certificate again once its
// files change. While they cannot be used, it keeps the last one that worked.
func Config(cert, key string, log zerolog.Logger) (*tls.Config, error) {
	served := &certificate{cert: cert, key: key, log: log, seen: versions(cert, key)}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	served.pair = &pair
	return &tls.Config{GetCertificate: served.current, MinVersion: tls.VersionTLS12}, nil
}

type certificate struct {
	cert, key string
	log       zerolog.Logger

	mu   guard.Mutex
	pair *tls.Certificate
	// seen is what the files looked like when they last worked, and refused
	// when they last did not.
	seen, refused [2]version
}

type version struct {
	changed time.Time
	size    int64
}

func versions(cert, key string) (seen [2]version) {
	for index, path := range []string{cert, key} {
		if info, err := os.Stat(path); err == nil {
			seen[index] = version{changed: info.ModTime(), size: info.Size()}
		}
	}
	return seen
}

func (c *certificate) current(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := versions(c.cert, c.key)
	if now == c.seen {
		return c.pair, nil
	}
	// The two files change one after the other, and their permissions may
	// follow later. Each connection tries again until the pair works.
	pair, err := tls.LoadX509KeyPair(c.cert, c.key)
	if err != nil {
		if now == c.refused {
			return c.pair, nil
		}
		c.refused = now
		c.log.Warn().Err(err).Str("cert", c.cert).Msg("could not read the renewed TLS certificate, so the previous one stays in use")
		return c.pair, nil
	}
	c.seen, c.pair = now, &pair
	c.log.Info().Str("cert", c.cert).Msg("using the renewed TLS certificate")
	return c.pair, nil
}
