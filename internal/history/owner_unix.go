//go:build !windows

package history

import (
	"os"
	"syscall"
)

func keepOwner(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	copied, err := os.Stat(to)
	if err != nil {
		return err
	}
	owner, known := info.Sys().(*syscall.Stat_t)
	current, alsoKnown := copied.Sys().(*syscall.Stat_t)
	if known && alsoKnown && (owner.Uid != current.Uid || owner.Gid != current.Gid) {
		if err := os.Chown(to, int(owner.Uid), int(owner.Gid)); err != nil {
			return err
		}
	}
	return os.Chmod(to, info.Mode().Perm())
}
