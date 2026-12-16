// Package encryption seals the credentials blabbrr stores to use again, such
// as network passwords, invite commands and the push signing key.
package encryption

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	// KeySize is the length of a key in the key file.
	KeySize = 32

	keyIDLength = 8

	// Prefix marks a sealed value and names its format. A new cipher or
	// encoding gets a new prefix and is read next to this one.
	Prefix = "enc:v1:"

	// hkdfInfo binds the derived AES key to this one purpose, so the same file
	// key can later feed other purposes without reusing a key. Changing it
	// orphans every sealed value.
	hkdfInfo = "blabbrr stored credentials v1"
)

// ErrUnreadable is returned for a stored value that can't be opened: sealed
// under a key the keyring doesn't have, tampered with, malformed or never
// sealed at all.
var ErrUnreadable = errors.New("stored secret is unreadable")

// Scope names where a value is stored. It is bound into the ciphertext, so a
// value only opens in the column and row it was sealed for.
type Scope struct {
	Table  string
	Column string
	Row    string
}

func (s Scope) validate() error {
	if s.Table == "" || s.Column == "" || s.Row == "" {
		return fmt.Errorf("incomplete encryption scope: table %s column %s row %s", s.Table, s.Column, s.Row)
	}
	return nil
}

type key struct {
	id   string
	raw  []byte
	aead cipher.AEAD
}

func newKey(raw []byte) (*key, error) {
	if len(raw) != KeySize {
		return nil, fmt.Errorf("encryption key must be %d bytes, got %d", KeySize, len(raw))
	}
	derived, err := hkdf.Key(sha256.New, raw, nil, hkdfInfo, KeySize)
	if err != nil {
		return nil, fmt.Errorf("could not derive encryption key: %w", err)
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, fmt.Errorf("could not create cipher: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("could not create gcm: %w", err)
	}
	return &key{id: KeyID(raw), raw: raw, aead: aead}, nil
}

// KeyID names a key without revealing it: the first 8 hex characters of its
// SHA-256.
func KeyID(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:keyIDLength]
}

// GenerateKey returns a new random key.
func GenerateKey() []byte {
	raw := make([]byte, KeySize)
	_, _ = rand.Read(raw)
	return raw
}

// Keyring seals with its first key and opens with any of its keys. The other
// keys are left over from rotations, so values sealed before one still open.
type Keyring struct {
	keys []*key
}

// NewKeyring builds a keyring from raw keys, the sealing key first. A key
// listed twice is kept once, in its first position. Two different keys with
// the same id are an error, because a sealed value names its key by id.
func NewKeyring(raw ...[]byte) (*Keyring, error) {
	if len(raw) == 0 {
		return nil, errors.New("keyring needs at least one key")
	}
	k := &Keyring{}
	for _, r := range raw {
		next, err := newKey(r)
		if err != nil {
			return nil, err
		}
		if existing := k.find(next.id); existing != nil {
			if !bytes.Equal(existing.raw, next.raw) {
				return nil, fmt.Errorf("two different keys have the id %s", next.id)
			}
			continue
		}
		k.keys = append(k.keys, next)
	}
	return k, nil
}

// WithNewKey returns a keyring that seals with a new key and still opens
// everything k opens.
func (k *Keyring) WithNewKey() (*Keyring, error) {
	next := GenerateKey()
	for k.Has(KeyID(next)) {
		next = GenerateKey()
	}
	raw := [][]byte{next}
	for _, existing := range k.keys {
		raw = append(raw, existing.raw)
	}
	return NewKeyring(raw...)
}

// CurrentKeyID is the id of the key new values are sealed with.
func (k *Keyring) CurrentKeyID() string {
	return k.keys[0].id
}

// KeyIDs lists every key id, the sealing key first.
func (k *Keyring) KeyIDs() []string {
	ids := make([]string, 0, len(k.keys))
	for _, key := range k.keys {
		ids = append(ids, key.id)
	}
	return ids
}

// Has reports whether the keyring holds the key with id.
func (k *Keyring) Has(id string) bool {
	return k.find(id) != nil
}

func (k *Keyring) find(id string) *key {
	for _, key := range k.keys {
		if key.id == id {
			return key
		}
	}
	return nil
}

// Seal encrypts plaintext for scope with the current key. An empty plaintext
// stays empty, so whether a credential is set reads the same as before.
func (k *Keyring) Seal(scope Scope, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if err := scope.validate(); err != nil {
		return "", err
	}
	current := k.keys[0]
	header := Prefix + current.id
	sealed := current.aead.Seal(nil, nil, []byte(plaintext), additionalData(header, scope)) //nolint:gosec // G407: NewGCMWithRandomNonce draws a fresh nonce for every call and takes none
	return header + ":" + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open decrypts a value Seal returned for the same scope. Every failure wraps
// ErrUnreadable, and no error carries the value or the key.
func (k *Keyring) Open(scope Scope, stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if err := scope.validate(); err != nil {
		return "", err
	}
	id, payload, ok := parse(stored)
	if !ok {
		return "", fmt.Errorf("%w: value is not in the encrypted format", ErrUnreadable)
	}
	key := k.find(id)
	if key == nil {
		return "", fmt.Errorf("%w: value is sealed with key %s, which is not in the key file", ErrUnreadable, id)
	}
	sealed, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("%w: value is malformed", ErrUnreadable)
	}
	plaintext, err := key.aead.Open(nil, nil, sealed, additionalData(Prefix+id, scope))
	if err != nil {
		return "", fmt.Errorf("%w: value does not authenticate with key %s", ErrUnreadable, id)
	}
	return string(plaintext), nil
}

// SealedKeyID returns the id of the key stored was sealed with, and false when
// stored isn't in the encrypted format.
func SealedKeyID(stored string) (string, bool) {
	id, _, ok := parse(stored)
	return id, ok
}

func parse(stored string) (id, payload string, ok bool) {
	rest, found := strings.CutPrefix(stored, Prefix)
	if !found {
		return "", "", false
	}
	id, payload, found = strings.Cut(rest, ":")
	if !found || len(id) != keyIDLength || payload == "" {
		return "", "", false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", "", false
	}
	return id, payload, true
}

func additionalData(header string, scope Scope) []byte {
	return []byte(header + "|" + scope.Table + "." + scope.Column + "|" + scope.Row)
}
