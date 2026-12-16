package encryption

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const keyFileHeader = `# blabbrr encryption keys. Back this file up, apart from your database backups.
# The first key seals new values. Keys below it only open values sealed before a rotation.
`

var (
	// ErrKeyFileNotFound is returned when the key file doesn't exist.
	ErrKeyFileNotFound = errors.New("key file not found")

	// ErrKeyFileLocked is returned when another process holds the key file lock.
	ErrKeyFileLocked = errors.New("key file is locked by another process")
)

// LoadKeyFile reads the keyring from path.
func LoadKeyFile(path string) (*Keyring, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrKeyFileNotFound, path)
		}
		return nil, fmt.Errorf("could not read key file: %s: %w", path, err)
	}
	ring, err := ParseKeyFile(data)
	if err != nil {
		return nil, fmt.Errorf("could not parse key file: %s: %w", path, err)
	}
	return ring, nil
}

// ParseKeyFile reads one base64 key per line. Blank lines and lines starting
// with # are skipped. Errors name the line but never echo it.
func ParseKeyFile(data []byte) (*Keyring, error) {
	var raw [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(data))
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			return nil, fmt.Errorf("line %d is not a base64 key", line)
		}
		if len(decoded) != KeySize {
			return nil, fmt.Errorf("line %d holds %d bytes, a key is %d", line, len(decoded), KeySize)
		}
		raw = append(raw, decoded)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("could not read keys: %w", err)
	}
	if len(raw) == 0 {
		return nil, errors.New("no keys found")
	}
	return NewKeyring(raw...)
}

// CreateKeyFile writes a key file holding one new key. It fails with
// fs.ErrExist when path already exists, so two processes starting at once end
// up with one key file between them. The key is written to a temporary file
// that is then linked to path when the filesystem supports hard links.
func CreateKeyFile(path string) (*Keyring, error) {
	ring, err := NewKeyring(GenerateKey())
	if err != nil {
		return nil, err
	}
	tmp, err := writeTemp(path, ring)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmp) }()

	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%w: %s", fs.ErrExist, path)
		}
		// Some filesystems, such as SMB shares and some FUSE mounts, have no
		// hard links. There the file is created under its final name and
		// written in place.
		if err := createInPlace(path, ring); err != nil {
			return nil, err
		}
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	return ring, nil
}

func createInPlace(path string, ring *Keyring) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("could not create key file: %s: %w", path, err)
	}
	return writeAndClose(f, ring.encode())
}

// WriteKeyFile replaces the key file at path with ring. It writes a temporary
// file next to it and renames it over the old one, so a crash leaves either
// the old file or the new one. It returns once the rename is on disk, because
// callers go on to seal values with the new key.
func WriteKeyFile(path string, ring *Keyring) error {
	tmp, err := writeTemp(path, ring)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()

	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("could not replace key file: %s: %w", path, err)
	}
	return syncDir(filepath.Dir(path))
}

// writeTemp writes ring to a new temporary file with mode 0600 next to path,
// synced to disk, and returns its name.
func writeTemp(path string, ring *Keyring) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return "", fmt.Errorf("could not create temporary key file next to: %s: %w", path, err)
	}
	if err := writeAndClose(tmp, ring.encode()); err != nil {
		return "", err
	}
	return tmp.Name(), nil
}

func writeAndClose(f *os.File, data []byte) (err error) {
	file, statErr := f.Stat()
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("could not close key file: %w", closeErr)
		}
		if err == nil {
			return
		}
		if current, e := os.Lstat(f.Name()); e == nil && statErr == nil && os.SameFile(file, current) {
			if e := os.Remove(f.Name()); e != nil {
				err = errors.Join(err, fmt.Errorf("could not remove incomplete key file: %w", e))
			}
		}
	}()
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("could not set key file permissions: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("could not write key file: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("could not sync key file: %w", err)
	}
	return nil
}

// LockKeyFile takes an exclusive lock for the key file at path, so a second
// rotation can't read the keys while the first one replaces them. It returns
// ErrKeyFileLocked right away when another process holds the lock. The lock
// is held on path.lock, which stays on disk.
func LockKeyFile(path string) (unlock func(), err error) {
	lockPath := path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("could not open key file lock: %s: %w", lockPath, err)
	}
	release, err := lockFile(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("could not lock key file: %s: %w", lockPath, err)
	}
	return release, nil
}

// syncDir makes a create or rename in dir durable. Windows can't sync a
// directory handle.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("could not open key file directory: %s: %w", dir, err)
	}
	defer func() { _ = d.Close() }()

	// Some filesystems, FUSE mounts among them, answer fsync on a directory
	// with EINVAL. There is nothing more to do on those.
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return fmt.Errorf("could not sync key file directory: %s: %w", dir, err)
	}
	return nil
}

// EncodeKey returns raw as a key file entry, a comment with its id and the key.
func EncodeKey(raw []byte) []byte {
	return []byte("# key " + KeyID(raw) + "\n" + base64.StdEncoding.EncodeToString(raw) + "\n")
}

func (k *Keyring) encode() []byte {
	buf := bytes.NewBufferString(keyFileHeader)
	for _, key := range k.keys {
		buf.WriteString("\n")
		buf.Write(EncodeKey(key.raw))
	}
	return buf.Bytes()
}

// CheckKeyFilePermissions returns an error when others can read the key file
// or anyone but its owner can write it. Group read is allowed: Kubernetes
// mounts Secrets owned by root, and a non-root pod reads them through its
// fsGroup.
func CheckKeyFilePermissions(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("could not stat key file: %s: %w", path, err)
	}
	if mode := info.Mode().Perm(); mode&0o026 != 0 {
		return fmt.Errorf("key file %s has mode %#o, others can read it or someone besides its owner can write it. Use chmod 600 or 640", path, mode)
	}
	return nil
}
