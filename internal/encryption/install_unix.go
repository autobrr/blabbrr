//go:build !windows

package encryption

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func privateTemp(path string) (*os.File, error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, fmt.Errorf("could not set key file permissions: %w", err)
	}
	return f, nil
}

// CheckKeyFilePermissions allows group read for mounted Kubernetes secrets.
func CheckKeyFilePermissions(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("could not stat key file: %s: %w", path, err)
	}
	if mode := info.Mode().Perm(); mode&0o026 != 0 {
		return fmt.Errorf("key file %s has mode %#o, others can read it or someone besides its owner can write it. Use chmod 600 or 640", path, mode)
	}
	return nil
}

func installKey(tmp, path string, replace bool) error {
	if replace {
		return os.Rename(tmp, path)
	}
	// A hard link exposes only the finished file. On volumes without hard
	// links, an exclusive rename gives readers the same guarantee.
	err := os.Link(tmp, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	return renameNew(tmp, path)
}
