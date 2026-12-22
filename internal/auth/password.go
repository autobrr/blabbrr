package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

type hashCost struct {
	memoryKiB uint32
	passes    uint32
	threads   uint8
}

const (
	saltBytes = 16
	keyBytes  = 32

	visitorHashes    = 2
	memberHashes     = 1
	maxWaitingHashes = 512
	longestHashWait  = 5 * time.Second
)

var (
	currentCost = hashCost{memoryKiB: 64 << 10, passes: 3, threads: 2}
	highestCost = hashCost{memoryKiB: 1 << 20, passes: 16, threads: 16}
)

var errBadHash = errors.New("auth: the stored password hash cannot be read")

type deriveKey func(password, salt []byte, passes, memoryKiB uint32, threads uint8, keyLength uint32) []byte

type hasher struct {
	derive           deriveKey
	running, waiting chan struct{}
}

func newHasher(derive deriveKey, atOnce int) *hasher {
	if derive == nil {
		derive = argon2.IDKey
	}
	return &hasher{derive: derive, running: make(chan struct{}, atOnce), waiting: make(chan struct{}, maxWaitingHashes)}
}

func (h *hasher) hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: make a salt: %w", err)
	}
	if err := h.enter(ctx); err != nil {
		return "", err
	}
	defer h.leave()
	key := h.deriveAndFree(password, salt, currentCost, keyBytes)
	return encodeHash(salt, key), nil
}

func (h *hasher) matches(ctx context.Context, password string, currentHash func() (string, error)) (bool, error) {
	if len(password) > maxPasswordBytes {
		return false, nil
	}
	if err := h.enter(ctx); err != nil {
		return false, err
	}
	defer h.leave()
	encoded, err := currentHash()
	if err != nil {
		return false, err
	}
	cost, salt, key, err := decodeHash(encoded)
	if err != nil {
		return false, err
	}
	given := h.deriveAndFree(password, salt, cost, len(key))
	return subtle.ConstantTimeCompare(given, key) == 1, nil
}

func (h *hasher) enter(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case h.running <- struct{}{}:
		return nil
	default:
	}
	select {
	case h.waiting <- struct{}{}:
		defer func() { <-h.waiting }()
	default:
		return ErrBusy
	}
	select {
	case h.running <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(longestHashWait):
		return ErrBusy
	}
}

func (h *hasher) leave() { <-h.running }

func (h *hasher) deriveAndFree(password string, salt []byte, cost hashCost, length int) []byte {
	defer runtime.GC()
	return h.derive([]byte(password), salt, cost.passes, cost.memoryKiB, cost.threads, uint32(length))
}

func encodeHash(salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		currentCost.memoryKiB, currentCost.passes, currentCost.threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func hashNoPasswordMatches() string {
	random := make([]byte, saltBytes+keyBytes)
	_, _ = rand.Read(random)
	return encodeHash(random[:saltBytes], random[saltBytes:])
}

func decodeHash(encoded string) (hashCost, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return hashCost{}, nil, nil, fmt.Errorf("%w: not an argon2id hash", errBadHash)
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return hashCost{}, nil, nil, fmt.Errorf("%w: argon2 version %q", errBadHash, parts[2])
	}
	var cost hashCost
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &cost.memoryKiB, &cost.passes, &cost.threads); err != nil {
		return hashCost{}, nil, nil, fmt.Errorf("%w: cost %q", errBadHash, parts[3])
	}
	if cost.memoryKiB == 0 || cost.passes == 0 || cost.threads == 0 ||
		cost.memoryKiB > highestCost.memoryKiB || cost.passes > highestCost.passes || cost.threads > highestCost.threads {
		return hashCost{}, nil, nil, fmt.Errorf("%w: cost %q is out of range", errBadHash, parts[3])
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < saltBytes {
		return hashCost{}, nil, nil, fmt.Errorf("%w: salt", errBadHash)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < keyBytes {
		return hashCost{}, nil, nil, fmt.Errorf("%w: key", errBadHash)
	}
	return cost, salt, key, nil
}
