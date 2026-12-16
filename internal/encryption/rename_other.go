//go:build !linux && !darwin && !windows

package encryption

import "errors"

func renameNew(_, _ string) error {
	return errors.New("key file creation requires a filesystem with hard links on this platform")
}
