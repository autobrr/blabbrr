package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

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
)

var (
	currentCost = hashCost{memoryKiB: 64 << 10, passes: 3, threads: 2}
	highestCost = hashCost{memoryKiB: 1 << 20, passes: 16, threads: 16}
)

var errBadHash = errors.New("auth: the stored password hash cannot be read")

func hashPassword(password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: make a salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, currentCost.passes, currentCost.memoryKiB, currentCost.threads, keyBytes)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		currentCost.memoryKiB, currentCost.passes, currentCost.threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func passwordMatches(password, encoded string) (bool, error) {
	cost, salt, key, err := decodeHash(encoded)
	if err != nil {
		return false, err
	}
	given := argon2.IDKey([]byte(password), salt, cost.passes, cost.memoryKiB, cost.threads, uint32(len(key)))
	return subtle.ConstantTimeCompare(given, key) == 1, nil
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
