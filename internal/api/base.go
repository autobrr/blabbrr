package api

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrBadBase   = errors.New("api: bad base URL")
	ErrBadPublic = errors.New("api: bad public URL")
)

type Base struct {
	path string
}

func ParseBase(raw string) (Base, error) {
	inner := strings.Trim(strings.TrimSpace(raw), "/")
	if inner == "" {
		return Base{}, nil
	}
	for segment := range strings.SplitSeq(inner, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsFunc(segment, outsidePath) {
			return Base{}, fmt.Errorf("%w: %q must be a path such as /blabbrr/, made of letters, digits, - . _ and ~", ErrBadBase, raw)
		}
	}
	return Base{path: "/" + inner + "/"}, nil
}

func (b Base) Path() string {
	return cmp.Or(b.path, "/")
}

func (b Base) prefix() string {
	return strings.TrimSuffix(b.path, "/")
}

func outsidePath(letter rune) bool {
	switch {
	case letter >= 'a' && letter <= 'z', letter >= 'A' && letter <= 'Z', letter >= '0' && letter <= '9':
		return false
	}
	return !strings.ContainsRune("-._~", letter)
}

type Public struct {
	chat, files *url.URL
}

func ParsePublic(raw, uploadsURL string) (Public, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" && uploadsURL != "" {
		return Public{}, fmt.Errorf("%w: --uploads-url requires --public-url", ErrBadPublic)
	}
	if raw == "" {
		return Public{}, nil
	}
	chat, err := url.Parse(raw)
	if err != nil || (chat.Scheme != "http" && chat.Scheme != "https") || chat.Host == "" || chat.User != nil || chat.RawQuery != "" || chat.ForceQuery || chat.Fragment != "" {
		return Public{}, fmt.Errorf("%w: set --public-url to the chat address, such as https://chat.example.com/", ErrBadPublic)
	}
	public := Public{chat: chat}
	if uploadsURL == "" {
		return public, nil
	}
	files, err := url.Parse(uploadsURL)
	if err != nil || files.Scheme != "https" || !validBaseURL(files, uploadsURL) || !validBaseURL(chat, raw) || hostname(chat) == hostname(files) {
		return Public{}, fmt.Errorf("%w: --uploads-url needs an HTTPS address and a separate --public-url with a different hostname, both with plain paths", ErrBadPublic)
	}
	public.files = files
	return public, nil
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func hostname(u *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func validBaseURL(u *url.URL, raw string) bool {
	if u.User != nil || strings.ContainsAny(raw, "?#%") || strings.Contains(u.Path, "//") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if _, err := ParseBase(u.EscapedPath()); err != nil {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || port[0] == '0' {
			return false
		}
	}
	host := hostname(u)
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6() && ip.String() == host
	}
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func baseAddress(u *url.URL) string {
	if u == nil {
		return ""
	}
	return strings.TrimSuffix(u.String(), "/") + "/"
}

func (p Public) ChatAddress(fallback string) string {
	if p.files == nil {
		return fallback
	}
	return baseAddress(p.chat)
}

func (p Public) filePath() string {
	if p.files == nil {
		return "/uploads"
	}
	return strings.TrimSuffix(p.files.Path, "/") + "/uploads"
}

func (p Public) readBase() string {
	return baseAddress(cmp.Or(p.files, p.chat))
}

func authorities(u *url.URL) []string {
	defaultPort := "443"
	if u.Scheme == "http" {
		defaultPort = "80"
	}
	port := cmp.Or(u.Port(), defaultPort)
	name := hostname(u)
	hosts := []string{net.JoinHostPort(name, port)}
	if strings.Contains(name, ":") {
		if port == defaultPort {
			hosts = append(hosts, "["+name+"]")
		}
		return hosts
	}
	hosts = append(hosts, net.JoinHostPort(name+".", port))
	if port == defaultPort {
		hosts = append(hosts, name, name+".")
	}
	return hosts
}
