//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package encryption

import "os"

func lockFile(*os.File) error {
	return nil
}
