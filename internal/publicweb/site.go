package publicweb

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var privateSuffixes = []string{"home.arpa", "onion", "i2p", "ts.net"}

func Site(host string) (string, bool) {
	host = strings.TrimSpace(host)
	if parsed, err := url.Parse(host); err == nil && parsed.Host != "" {
		host = parsed.Host
	} else if bare, _, found := strings.Cut(host, "/"); found {
		host = bare
	}
	if bare, _, err := net.SplitHostPort(host); err == nil {
		host = bare
	}
	host = strings.Trim(strings.ToLower(host), ".[]")
	if host == "" || !strings.Contains(host, ".") {
		return "", false
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return "", false
	}
	suffix, icann := publicsuffix.PublicSuffix(ascii)
	if !icann && !strings.Contains(suffix, ".") {
		return "", false
	}
	for _, private := range privateSuffixes {
		if suffix == private || strings.HasSuffix(ascii, "."+private) {
			return "", false
		}
	}
	site, err := publicsuffix.EffectiveTLDPlusOne(ascii)
	if err != nil {
		return "", false
	}
	return site, true
}
