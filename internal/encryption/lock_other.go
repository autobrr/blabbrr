//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package encryption

import (
	"errors"
	"os"
)

func lockFile(*os.File) (func(), error) {
	return nil, errors.ErrUnsupported
}
