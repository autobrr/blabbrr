package main

import "golang.org/x/sys/unix"

func renameDatabase(old, target string) error {
	return unix.RenamexNp(old, target, unix.RENAME_EXCL)
}
