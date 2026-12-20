package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type AutobrrRevision string

type AutobrrRevocationError struct {
	Network  string
	Revision AutobrrRevision
}

func (w *AutobrrRevocationError) Error() string {
	return "This change stops autobrr monitoring. Confirm it in blabbrr to continue."
}

var ErrStaleAutobrr = errors.New("autobrr access changed. Review the change and try again")

func (w AutobrrRevocationError) check(ctx context.Context, tx queryer, id domain.NetworkID, confirmed AutobrrRevision) error {
	if w.Revision != "" {
		var kept bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM autobrr_grants WHERE network_id=?)`, id).Scan(&kept); err != nil {
			return fmt.Errorf("check autobrr access after the network edit: %w", err)
		}
		if !kept {
			if confirmed != w.Revision {
				return &w
			}
			return nil
		}
	}
	if confirmed != "" {
		return ErrStaleAutobrr
	}
	return nil
}

type AutobrrGrant struct {
	Network  domain.NetworkID
	Channels []string
}

func (s *Store) GrantAutobrr(ctx context.Context, grant AutobrrGrant, verifier [32]byte, expected domain.NetworkConfig) error {
	data, err := json.Marshal(grant.Channels)
	if err != nil {
		return fmt.Errorf("encode autobrr channels: %w", err)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start an autobrr grant: %w", err)
	}
	defer rollback(tx)
	var blob string
	err = tx.QueryRowContext(ctx, "SELECT config FROM networks WHERE id=?", grant.Network).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("create a direct IRC network before issuing a grant")
	}
	if err != nil {
		return fmt.Errorf("look up the network for autobrr: %w", err)
	}
	stored, _, err := openNetwork(s.keys, grant.Network, blob)
	if err != nil {
		return fmt.Errorf("decode the network for autobrr: %w", err)
	}
	same := stored.Secrets.Equal(expected.Secrets)
	stored.Secrets, expected.Secrets = domain.NetworkSecrets{}, domain.NetworkSecrets{}
	if !same || !reflect.DeepEqual(stored, expected) {
		return errors.New("the network changed while issuing the grant, try again")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO autobrr_grants (network_id,verifier,channels) VALUES (?,?,?)
 ON CONFLICT(network_id) DO UPDATE SET verifier=excluded.verifier,channels=excluded.channels`, grant.Network, verifier[:], string(data))
	if err != nil {
		return fmt.Errorf("save the autobrr grant: %w", err)
	}
	return tx.Commit()
}

func (s *Store) RevokeAutobrr(ctx context.Context, network string) error {
	result, err := s.writer.ExecContext(ctx, `DELETE FROM autobrr_grants WHERE network_id=(SELECT id FROM networks WHERE name=?)`, network)
	if err != nil {
		return fmt.Errorf("revoke autobrr access: %w", err)
	}
	changed, err := changedOne(result, "revoke autobrr access")
	if err != nil {
		return err
	}
	if !changed {
		return ErrNotFound
	}
	return nil
}

func (s *Store) AutobrrGrant(ctx context.Context, verifier [32]byte) (AutobrrGrant, error) {
	var grant AutobrrGrant
	var data string
	err := s.reader.QueryRowContext(ctx, `SELECT network_id,channels FROM autobrr_grants WHERE verifier=?`, verifier[:]).Scan(&grant.Network, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return AutobrrGrant{}, ErrNotFound
	}
	if err != nil {
		return AutobrrGrant{}, fmt.Errorf("read the autobrr grant: %w", err)
	}
	if err := json.Unmarshal([]byte(data), &grant.Channels); err != nil {
		return AutobrrGrant{}, fmt.Errorf("read the autobrr channels: %w", err)
	}
	return grant, nil
}

func (s *Store) AutobrrActive(ctx context.Context, verifier [32]byte) (bool, error) {
	var active bool
	err := s.reader.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM autobrr_grants WHERE verifier=?)`, verifier[:]).Scan(&active)
	return active, err
}

// RevokeAllAutobrr ends every autobrr grant, as a password change does.
func (s *Store) RevokeAllAutobrr(ctx context.Context) error {
	if _, err := s.writer.ExecContext(ctx, `DELETE FROM autobrr_grants`); err != nil {
		return fmt.Errorf("revoke autobrr access: %w", err)
	}
	return nil
}
