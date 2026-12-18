package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// LegacyAccount is the account and sign-in sessions that a single-user
// database kept before they moved to the control plane.
type LegacyAccount struct {
	Found    bool
	Account  domain.Account
	Sessions []LegacySession
}

// LegacySession is one saved sign-in of a single-user database. Stamp is
// empty for sessions saved before sign-in stamps existed.
type LegacySession struct {
	Token    string
	Stamp    string
	Method   domain.SignInMethod
	Identity domain.SignInIdentity
	Data     []byte
	Expiry   time.Time
}

func (s *Store) hasTable(ctx context.Context, name string) (bool, error) {
	var found bool
	err := s.writer.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = ?)`, name).Scan(&found)
	return found, err
}

// LegacyAccount reads the account and the unexpired sessions that this
// database kept before the control plane, if it still has them.
func (s *Store) LegacyAccount(ctx context.Context) (LegacyAccount, error) {
	var legacy LegacyAccount
	if found, err := s.hasTable(ctx, "account"); err != nil || !found {
		return legacy, err
	}
	err := s.writer.QueryRowContext(ctx, `SELECT username, password_hash, stamp FROM account WHERE id = 1`).
		Scan(&legacy.Account.Username, &legacy.Account.PasswordHash, &legacy.Account.Stamp)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return legacy, nil
	case err != nil:
		return legacy, fmt.Errorf("read the account: %w", err)
	}
	legacy.Found = true
	if found, err := s.hasTable(ctx, "sessions"); err != nil || !found {
		return legacy, err
	}
	rows, err := s.writer.QueryContext(ctx, `SELECT token, stamp, method, issuer, subject, verified_email, data,
		CAST(round(unixepoch(expiry, 'subsec') * 1000) AS INTEGER) FROM sessions WHERE expiry >= julianday('now') ORDER BY token`)
	if err != nil {
		return legacy, fmt.Errorf("read the sessions: %w", err)
	}
	legacy.Sessions, err = collect(rows, func(rows *sql.Rows) (LegacySession, error) {
		var session LegacySession
		var expiry int64
		err := rows.Scan(&session.Token, &session.Stamp, &session.Method, &session.Identity.Issuer,
			&session.Identity.Subject, &session.Identity.VerifiedEmail, &session.Data, &expiry)
		session.Expiry = time.UnixMilli(expiry).UTC()
		return session, err
	})
	if err != nil {
		return legacy, fmt.Errorf("read the sessions: %w", err)
	}
	return legacy, nil
}

// DropLegacyAccount removes the account and session tables, which the
// control plane holds now. Dropping the account also drops the trigger that
// revoked autobrr grants when its password changed.
func (s *Store) DropLegacyAccount(ctx context.Context) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	for _, statement := range []string{`DROP TRIGGER IF EXISTS autobrr_reset`, `DROP TABLE IF EXISTS account`, `DROP TABLE IF EXISTS sessions`} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("drop the account tables: %w", err)
		}
	}
	return tx.Commit()
}

func changedOne(result sql.Result, doing string) (bool, error) {
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: count the changed rows: %w", doing, err)
	}
	return changed == 1, nil
}
