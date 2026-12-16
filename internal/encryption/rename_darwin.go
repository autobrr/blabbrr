package encryption

import "golang.org/x/sys/unix"

func renameNew(tmp, path string) error {
	return unix.RenamexNp(tmp, path, unix.RENAME_EXCL)
}
