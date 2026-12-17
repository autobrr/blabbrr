package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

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

func (s *Store) CreateSession(ctx context.Context, token, id, stamp string, method domain.SignInMethod, identity domain.SignInIdentity, data []byte, expiry time.Time) error {
	_, err := s.writer.ExecContext(ctx, `INSERT INTO sessions (token, sign_in_id, stamp, method, issuer, subject, verified_email, data, expiry)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, julianday(? / 1000.0, 'unixepoch'))`,
		token, id, stamp, method, identity.Issuer, identity.Subject, identity.VerifiedEmail, data, expiry.UnixMilli())
	return err
}

func (s *Store) BindSession(ctx context.Context, token, id, stamp string) error {
	_, err := s.writer.ExecContext(ctx, `UPDATE sessions SET sign_in_id = ?, stamp = ?
		WHERE token = ? AND sign_in_id IS NULL`, id, stamp, token)
	return err
}

func (s *Store) SignInSession(ctx context.Context, id string) (domain.SignInSession, bool, error) {
	return signInSession(ctx, s.reader, id)
}

func signInSession(ctx context.Context, db queryer, id string) (domain.SignInSession, bool, error) {
	var session domain.SignInSession
	err := db.QueryRowContext(ctx, `SELECT s.method, s.stamp, CAST(round(unixepoch(s.expiry, 'subsec') * 1000) AS INTEGER),
		a.username, a.stamp, a.has_password, s.issuer, s.subject, s.verified_email FROM sessions s JOIN account a ON a.id = 1 WHERE s.sign_in_id = ?`, id).
		Scan(&session.Method, &session.Stamp, &session.Expires, &session.Username, &session.AccountStamp, &session.HasPassword,
			&session.Identity.Issuer, &session.Identity.Subject, &session.Identity.VerifiedEmail)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SignInSession{}, false, nil
	}
	return session, err == nil, err
}

func (s *Store) RevokeSession(ctx context.Context, id string, identify func(string) string) error {
	rows, err := s.reader.QueryContext(ctx, `SELECT token FROM sessions WHERE sign_in_id = ?
        UNION ALL SELECT token FROM sessions WHERE sign_in_id IS NULL`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return err
		}
		if identify(token) == id {
			return s.logins.DeleteCtx(ctx, token)
		}
	}
	return rows.Err()
}

func (s *Store) RetainSessions(ctx context.Context, keep func(domain.SignInMethod, domain.SignInIdentity) bool) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	rows, err := tx.QueryContext(ctx, "SELECT rowid, method, issuer, subject, verified_email FROM sessions")
	if err != nil {
		return err
	}
	defer rows.Close()
	var ended []int64
	for rows.Next() {
		var row int64
		var method domain.SignInMethod
		var id domain.SignInIdentity
		if err := rows.Scan(&row, &method, &id.Issuer, &id.Subject, &id.VerifiedEmail); err != nil {
			return err
		}
		if !keep(method, id) {
			ended = append(ended, row)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, row := range ended {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE rowid = ?", row); err != nil {
			return err
		}
	}
	return tx.Commit()
}
