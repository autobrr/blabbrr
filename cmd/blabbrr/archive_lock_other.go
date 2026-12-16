//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package main

import (
	"errors"
	"os"
)

func lockDirectory(_ *os.File, resume bool) error {
	if resume {
		return errors.New("this platform cannot lock an interrupted import. Choose a new output directory")
	}
	return nil
}
