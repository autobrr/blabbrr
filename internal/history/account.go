package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Store) Account(ctx context.Context) (domain.Account, bool, error) {
	var account domain.Account
	err := s.reader.QueryRowContext(ctx, `SELECT username, password_hash, stamp FROM account WHERE id = 1`).
		Scan(&account.Username, &account.PasswordHash, &account.Stamp)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domain.Account{}, false, nil
	case err != nil:
		return domain.Account{}, false, fmt.Errorf("load the account: %w", err)
	}
	return account, true, nil
}

func (s *Store) CreateAccount(ctx context.Context, account domain.Account) (bool, error) {
	result, err := s.writer.ExecContext(ctx,
		`INSERT INTO account (id, username, password_hash, stamp) VALUES (1, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		account.Username, account.PasswordHash, account.Stamp)
	if err != nil {
		return false, fmt.Errorf("create the account: %w", err)
	}
	return changedOne(result, "create the account")
}

func (s *Store) ReplacePassword(ctx context.Context, fromStamp, hash, stamp string) (bool, error) {
	result, err := s.writer.ExecContext(ctx,
		`UPDATE account SET password_hash = ?, stamp = ? WHERE id = 1 AND stamp = ?`, hash, stamp, fromStamp)
	if err != nil {
		return false, fmt.Errorf("replace the password: %w", err)
	}
	return changedOne(result, "replace the password")
}

func changedOne(result sql.Result, doing string) (bool, error) {
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: count the changed rows: %w", doing, err)
	}
	return changed == 1, nil
}
