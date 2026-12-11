package api

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
)

var ErrBadBase = errors.New("api: bad base URL")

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
