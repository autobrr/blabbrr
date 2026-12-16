package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

const cipherTable = "cipher_keys"

func cipherScope(network domain.NetworkID, folded string) encryption.Scope {
	return encryption.Scope{Table: cipherTable, Column: "secret", Row: strconv.FormatInt(int64(network), 10) + " " + folded}
}

type storedCipher struct {
	network domain.NetworkID
	owner   string
	folded  string
	secret  string
}

func hasCiphers(ctx context.Context, db queryer) (bool, error) {
	var known bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'cipher_keys')`).Scan(&known); err != nil {
		return false, fmt.Errorf("look for the Blowfish keys: %w", err)
	}
	return known, nil
}

func storedCiphers(ctx context.Context, db queryer) ([]storedCipher, error) {
	if known, err := hasCiphers(ctx, db); err != nil || !known {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT c.network_id, n.name, c.folded, c.secret FROM cipher_keys c JOIN networks n ON n.id = c.network_id ORDER BY c.network_id, c.folded`)
	if err != nil {
		return nil, fmt.Errorf("read the Blowfish keys: %w", err)
	}
	stored, err := collect(rows, func(rows *sql.Rows) (storedCipher, error) {
		var each storedCipher
		return each, rows.Scan(&each.network, &each.owner, &each.folded, &each.secret)
	})
	if err != nil {
		return nil, fmt.Errorf("read the Blowfish keys: %w", err)
	}
	return stored, nil
}

func (s *Store) CipherKeys(ctx context.Context, network domain.NetworkID) (map[string]domain.CipherKey, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT folded, secret, mode, exchanged FROM cipher_keys WHERE network_id = ?`, network)
	if err != nil {
		return nil, fmt.Errorf("list the cipher keys of network %d: %w", network, err)
	}
	type held struct {
		folded string
		key    domain.CipherKey
	}
	found, err := collect(rows, func(rows *sql.Rows) (held, error) {
		var each held
		return each, rows.Scan(&each.folded, &each.key.Secret, &each.key.Mode, &each.key.Exchanged)
	})
	if err != nil {
		return nil, fmt.Errorf("list the cipher keys of network %d: %w", network, err)
	}
	keys := make(map[string]domain.CipherKey, len(found))
	for _, each := range found {
		secret, err := s.keys.Open(cipherScope(network, each.folded), each.key.Secret)
		each.key.Secret, each.key.Unreadable = secret, err != nil || secret == ""
		keys[each.folded] = each.key
	}
	return keys, nil
}

func (s *Store) SaveCipherKey(ctx context.Context, network domain.NetworkID, target string, key domain.CipherKey) error {
	if key.Unreadable {
		return errors.New("save a cipher key: the key was never read")
	}
	folded := domain.Fold(target)
	sealed, err := s.keys.Seal(cipherScope(network, folded), key.Secret)
	if err != nil {
		return fmt.Errorf("encrypt the cipher key of %s: %w", target, err)
	}
	_, err = s.writer.ExecContext(ctx,
		`INSERT INTO cipher_keys (network_id, folded, secret, mode, exchanged) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (network_id, folded) DO UPDATE SET secret = excluded.secret, mode = excluded.mode, exchanged = excluded.exchanged`,
		network, folded, sealed, string(key.Mode), key.Exchanged)
	if err != nil {
		return fmt.Errorf("save the cipher key of %s: %w", target, err)
	}
	return nil
}

func (s *Store) DropCipherKey(ctx context.Context, network domain.NetworkID, target string) error {
	if _, err := s.writer.ExecContext(ctx, `DELETE FROM cipher_keys WHERE network_id = ? AND folded = ?`, network, domain.Fold(target)); err != nil {
		return fmt.Errorf("drop the cipher key of %s: %w", target, err)
	}
	return nil
}
