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

// LoadKeyForWriting finishes any interrupted publication before a new database
// transaction can depend on the key. An externally mounted secret only needs
// read access. Rotations leave a lock file beside keys that blabbrr manages.
func LoadKeyForWriting(path string, configured bool) (*Keyring, error) {
	ring, err := LoadKeyFile(path)
	if err != nil {
		return nil, err
	}
	if configured {
		if _, err := os.Lstat(path + ".lock"); errors.Is(err, fs.ErrNotExist) {
			return ring, nil
		} else if err != nil {
			return nil, fmt.Errorf("check for a previous rotation: %w", err)
		}
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	return ring, nil
}

// CreateKeyFile publishes one complete, synced key without replacing an
// existing file. A concurrent creator gets fs.ErrExist and can load it.
func CreateKeyFile(path string) (*Keyring, error) {
	ring, err := NewKeyring(GenerateKey())
	if err != nil {
		return nil, err
	}
	if err := publish(path, ring, false); err != nil {
		return nil, err
	}
	return ring, nil
}

func checkRotationPath(path string) error {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("cannot rotate a key through a symbolic link. Use the actual key file or rotate the mounted secret separately")
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// WriteKeyFile replaces the file only after syncing the new keys. The caller
// holds LockKeyFile across loading, publishing and re-encrypting the database.
func WriteKeyFile(path string, ring *Keyring) error {
	return publish(path, ring, true)
}

func publish(path string, ring *Keyring, replace bool) error {
	tmp, err := writeTemp(path, ring)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if replace {
		if err := checkRotationPath(path); err != nil {
			return err
		}
	}
	if err := installKey(tmp, path, replace); err != nil {
		return fmt.Errorf("could not publish key file %s: %w", path, err)
	}
	return syncDir(filepath.Dir(path))
}

// writeTemp writes ring to a private file next to path and syncs it to disk.
func writeTemp(path string, ring *Keyring) (string, error) {
	tmp, err := privateTemp(path)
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
	if err := checkRotationPath(path); err != nil {
		return nil, err
	}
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

// Windows publishes with MOVEFILE_WRITE_THROUGH in installKey instead.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("could not open key file directory: %s: %w", dir, err)
	}
	defer func() { _ = d.Close() }()

	if err := d.Sync(); err != nil {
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
