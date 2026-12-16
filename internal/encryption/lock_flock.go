//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package encryption

import (
	"errors"
	"os"
	"syscall"
)

func lockFile(f *os.File) (func(), error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, ErrKeyFileLocked
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
