package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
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
	address string
}

func ParsePublic(raw string) (Public, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Public{}, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return Public{}, fmt.Errorf("%w: %q must be the address other people open blabbrr at, such as https://chat.example.com/", ErrBadPublic, raw)
	}
	return Public{address: strings.TrimSuffix(parsed.String(), "/") + "/"}, nil
}

func (p Public) link(path string) string {
	return p.address + path
}
