package history

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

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
		keys[each.folded] = each.key
	}
	return keys, nil
}

func (s *Store) SaveCipherKey(ctx context.Context, network domain.NetworkID, target string, key domain.CipherKey) error {
	_, err := s.writer.ExecContext(ctx,
		`INSERT INTO cipher_keys (network_id, folded, secret, mode, exchanged) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (network_id, folded) DO UPDATE SET secret = excluded.secret, mode = excluded.mode, exchanged = excluded.exchanged`,
		network, domain.Fold(target), key.Secret, string(key.Mode), key.Exchanged)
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
