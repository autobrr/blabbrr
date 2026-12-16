//go:build !linux && !darwin

package main

import "os"

func renameDatabase(old, target string) error {
	if err := os.Link(old, target); err != nil {
		return err
	}
	return os.Remove(old)
}
