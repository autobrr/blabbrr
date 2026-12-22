package control

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed migrations/sqlite/*.sql
var sqliteMigrations embed.FS

// FileName is the control database inside the data folder.
const FileName = "auth.db"

// SQLite is the ControlStore for self-hosted installations.
type SQLite struct {
	writer *sql.DB
	reader *sql.DB
	now    func() time.Time
}

var _ ControlStore = (*SQLite)(nil)

// OpenSQLite opens or creates the control database at path.
func OpenSQLite(ctx context.Context, path string) (*SQLite, error) {
	writer, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, fmt.Errorf("open the control database: %w", err)
	}
	writer.SetMaxOpenConns(1)
	if err := migrate(ctx, writer); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the control database: %w", err), writer.Close())
	}
	reader.SetMaxOpenConns(4)
	return &SQLite{writer: writer, reader: reader, now: time.Now}, nil
}

func dsn(path string, write bool) string {
	query := url.Values{}
	for _, pragma := range []string{"busy_timeout(5000)", "foreign_keys(ON)", "journal_mode(WAL)", "synchronous(NORMAL)"} {
		query.Add("_pragma", pragma)
	}
	if write {
		query.Set("_txlock", "immediate")
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: query.Encode()}).String()
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS migrations (name TEXT PRIMARY KEY)`); err != nil {
		return fmt.Errorf("create the control migrations table: %w", err)
	}
	names, err := fs.Glob(sqliteMigrations, "migrations/sqlite/*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if err := applyMigration(ctx, db, name); err != nil {
			return err
		}
	}
	return nil
}

func applyMigration(ctx context.Context, db *sql.DB, name string) error {
	filename := filepath.Base(name)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin control migration %s: %w", filename, err)
	}
	defer rollback(tx)
	var applied bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM migrations WHERE name = ?)`, filename).Scan(&applied); err != nil {
		return fmt.Errorf("check control migration %s: %w", filename, err)
	}
	if applied {
		return nil
	}
	body, err := sqliteMigrations.ReadFile(name)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, string(body)); err != nil {
		return fmt.Errorf("apply control migration %s: %w", filename, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migrations (name) VALUES (?)`, filename); err != nil {
		return fmt.Errorf("record control migration %s: %w", filename, err)
	}
	return tx.Commit()
}

func rollback(tx *sql.Tx) { _ = tx.Rollback() }

// Close closes the database.
func (s *SQLite) Close() error {
	return errors.Join(s.reader.Close(), s.writer.Close())
}

func millis(t time.Time) int64 { return t.UnixMilli() }

func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func duplicate(err error) bool {
	var failure *sqlite.Error
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.Code() {
	case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
		return true
	}
	return false
}

type scanner interface{ Scan(...any) error }

const userColumns = `id, username, password_hash, stamp, role, disabled, created_at`

func scanUser(row scanner) (User, error) {
	var user User
	var created int64
	err := row.Scan(&user.ID, &user.Username, &user.PasswordHash, &user.Stamp, &user.Role, &user.Disabled, &created)
	user.Created = fromMillis(created)
	return user, err
}

func (s *SQLite) Users(ctx context.Context) ([]User, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY created_at, username`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	var users []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("list users: %w", err)
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *SQLite) oneUser(ctx context.Context, where string, arg any) (User, error) {
	user, err := scanUser(s.reader.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE `+where+` = ?`, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("load a user: %w", err)
	}
	return user, nil
}

func (s *SQLite) User(ctx context.Context, id string) (User, error) {
	return s.oneUser(ctx, "id", id)
}

func (s *SQLite) UserByName(ctx context.Context, username string) (User, error) {
	return s.oneUser(ctx, "username", username)
}

func insertUser(ctx context.Context, db execer, user User) error {
	if !user.Role.Valid() {
		return fmt.Errorf("control: unknown role %q", user.Role)
	}
	// A deleted user's id stays retired, so a new user never opens the
	// folder that a deletion left behind.
	result, err := db.ExecContext(ctx, `INSERT INTO users (`+userColumns+`)
		SELECT ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM deleted_users WHERE user_id = ?)`,
		user.ID, user.Username, user.PasswordHash, user.Stamp, user.Role, user.Disabled, millis(user.Created), user.ID)
	if duplicate(err) {
		return ErrExists
	}
	if err != nil {
		return fmt.Errorf("create a user: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrRetired)
	}
	return nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func retired(ctx context.Context, db rowQuerier, id string) (bool, error) {
	var found bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_users WHERE user_id = ?)`, id).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("check for a deleted user: %w", err)
	}
	return found, nil
}

func (s *SQLite) CreateUser(ctx context.Context, user User) error {
	if user.Created.IsZero() {
		user.Created = s.now()
	}
	return insertUser(ctx, s.writer, user)
}

func (s *SQLite) AddUser(ctx context.Context, add NewUser) (User, error) {
	user := add.User
	if user.Created.IsZero() {
		user.Created = s.now()
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer rollback(tx)
	if add.First {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
			return User{}, fmt.Errorf("check for users: %w", err)
		}
		if exists {
			return User{}, ErrHasUsers
		}
		var reserved string
		err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE name = ?`, FirstUserMeta).Scan(&reserved)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return User{}, fmt.Errorf("read the first user's id: %w", err)
		default:
			gone, err := retired(ctx, tx, reserved)
			if err != nil {
				return User{}, err
			}
			if !gone {
				user.ID = reserved
			}
		}
		// The first user takes the reserved id once. A later first user,
		// after this one is deleted, gets an id of its own.
		if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE name = ?`, FirstUserMeta); err != nil {
			return User{}, fmt.Errorf("consume the first user's id: %w", err)
		}
	}
	if err := insertUser(ctx, tx, user); err != nil {
		return User{}, err
	}
	if add.Bootstrap && add.Identity == nil {
		if err := upsertMeta(ctx, tx, BootstrapOwnerMeta, user.ID); err != nil {
			return User{}, fmt.Errorf("record the bootstrap owner: %w", err)
		}
	}
	if add.Identity != nil {
		identity := *add.Identity
		identity.User = user.ID
		if identity.Created.IsZero() {
			identity.Created = s.now()
		}
		if err := insertIdentity(ctx, tx, identity); errors.Is(err, ErrExists) {
			return User{}, ErrLinked
		} else if err != nil {
			return User{}, fmt.Errorf("link an identity: %w", err)
		}
	}
	return user, tx.Commit()
}

func (s *SQLite) DeleteUser(ctx context.Context, id string) ([]EndedSession, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollback(tx)
	ended, err := sessionsOf(ctx, tx, `SELECT sign_in_id, user_id FROM sessions WHERE user_id = ?`, id)
	if err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("delete a user: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return nil, errors.Join(err, ErrNotFound)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO deleted_users (user_id, deleted_at) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET removed_at = NULL`, id, millis(s.now())); err != nil {
		return nil, fmt.Errorf("record the deleted user's folder: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE name IN (?, ?) AND value = ?`, FirstUserMeta, BootstrapOwnerMeta, id); err != nil {
		return nil, fmt.Errorf("release the deleted user's id: %w", err)
	}
	return ended, tx.Commit()
}

func (s *SQLite) PendingDeletions(ctx context.Context) ([]string, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT user_id FROM deleted_users WHERE removed_at IS NULL ORDER BY deleted_at, user_id`)
	if err != nil {
		return nil, fmt.Errorf("list deleted users: %w", err)
	}
	defer rows.Close()
	var pending []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		pending = append(pending, id)
	}
	return pending, rows.Err()
}

func (s *SQLite) FinishDeletion(ctx context.Context, id string) error {
	if _, err := s.writer.ExecContext(ctx, `UPDATE deleted_users SET removed_at = ? WHERE user_id = ?`, millis(s.now()), id); err != nil {
		return fmt.Errorf("finish deleting a user: %w", err)
	}
	return nil
}

func (s *SQLite) ReplacePassword(ctx context.Context, change PasswordChange) (bool, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, stamp = ? WHERE id = ? AND stamp = ?`, change.Hash, change.Stamp, change.User, change.From)
	if err != nil {
		return false, fmt.Errorf("replace the password: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	if change.KeepSession != "" {
		result, err := tx.ExecContext(ctx, `UPDATE sessions SET stamp = ? WHERE sign_in_id = ? AND user_id = ?`, change.Stamp, change.KeepSession, change.User)
		if err != nil {
			return false, fmt.Errorf("keep the renewing session: %w", err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO autobrr_revocations (user_id, stamp) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET stamp = excluded.stamp`, change.User, change.Stamp); err != nil {
		return false, fmt.Errorf("record the autobrr revocation: %w", err)
	}
	return true, tx.Commit()
}

func (s *SQLite) PendingRevocations(ctx context.Context) ([]Revocation, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT user_id, stamp FROM autobrr_revocations ORDER BY user_id`)
	if err != nil {
		return nil, fmt.Errorf("list autobrr revocations: %w", err)
	}
	defer rows.Close()
	var pending []Revocation
	for rows.Next() {
		var each Revocation
		if err := rows.Scan(&each.User, &each.Stamp); err != nil {
			return nil, err
		}
		pending = append(pending, each)
	}
	return pending, rows.Err()
}

func (s *SQLite) ClearRevocation(ctx context.Context, revocation Revocation) error {
	_, err := s.writer.ExecContext(ctx, `DELETE FROM autobrr_revocations WHERE user_id = ? AND stamp = ?`, revocation.User, revocation.Stamp)
	if err != nil {
		return fmt.Errorf("clear an autobrr revocation: %w", err)
	}
	return nil
}

func (s *SQLite) updateUser(ctx context.Context, query string, value any, id string) error {
	result, err := s.writer.ExecContext(ctx, query, value, id)
	if err != nil {
		return fmt.Errorf("update a user: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

func (s *SQLite) SetRole(ctx context.Context, id string, role Role) error {
	if !role.Valid() {
		return fmt.Errorf("control: unknown role %q", role)
	}
	return s.updateUser(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, id)
}

func (s *SQLite) SetDisabled(ctx context.Context, id string, disabled bool) error {
	return s.updateUser(ctx, `UPDATE users SET disabled = ? WHERE id = ?`, disabled, id)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func insertSession(ctx context.Context, db execer, session NewSession) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sessions (token, sign_in_id, user_id, stamp, method, issuer, subject, verified_email, data, expiry)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (token) DO UPDATE SET data = excluded.data, expiry = excluded.expiry`,
		session.Token, session.ID, session.User, session.Stamp, session.Method,
		session.Identity.Issuer, session.Identity.Subject, session.Identity.VerifiedEmail, session.Data, millis(session.Expiry))
	if err != nil {
		return fmt.Errorf("save a session: %w", err)
	}
	return nil
}

func (s *SQLite) SaveSession(ctx context.Context, session NewSession) error {
	if session.Token == "" || session.ID == "" || session.User == "" {
		return errors.New("control: a session needs a token, an id and a user")
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = ? AND stamp = ? AND NOT disabled)`,
		session.User, session.Stamp).Scan(&allowed); err != nil {
		return fmt.Errorf("check the user of a session: %w", err)
	}
	if !allowed {
		return ErrNotFound
	}
	if err := insertSession(ctx, tx, session); err != nil {
		return err
	}
	return tx.Commit()
}

const sessionColumns = `s.sign_in_id, s.stamp, s.method, s.issuer, s.subject, s.verified_email, s.client, s.expiry,
	u.id, u.username, u.password_hash, u.stamp, u.role, u.disabled, u.created_at`

func scanSession(row scanner) (Session, error) {
	var session Session
	var expiry, created int64
	user := &session.User
	err := row.Scan(&session.ID, &session.Stamp, &session.Method, &session.Identity.Issuer, &session.Identity.Subject,
		&session.Identity.VerifiedEmail, &session.Client, &expiry,
		&user.ID, &user.Username, &user.PasswordHash, &user.Stamp, &user.Role, &user.Disabled, &created)
	session.Expiry, user.Created = fromMillis(expiry), fromMillis(created)
	return session, err
}

func (s *SQLite) Session(ctx context.Context, id string) (Session, error) {
	session, err := scanSession(s.reader.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.sign_in_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("load a session: %w", err)
	}
	return session, nil
}

func (s *SQLite) SetSessionClient(ctx context.Context, id, client string) error {
	if _, err := s.writer.ExecContext(ctx, `UPDATE sessions SET client = ? WHERE sign_in_id = ? AND client <> ?`, client, id, client); err != nil {
		return fmt.Errorf("save the client of a session: %w", err)
	}
	return nil
}

func (s *SQLite) Clients(ctx context.Context, now time.Time) (map[string][]string, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT DISTINCT s.user_id, s.client FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.client <> '' AND s.expiry > ? AND s.stamp = u.stamp AND NOT u.disabled ORDER BY s.user_id, s.client`, millis(now))
	if err != nil {
		return nil, fmt.Errorf("list the clients: %w", err)
	}
	defer rows.Close()
	clients := make(map[string][]string)
	for rows.Next() {
		var user, client string
		if err := rows.Scan(&user, &client); err != nil {
			return nil, err
		}
		clients[user] = append(clients[user], client)
	}
	return clients, rows.Err()
}

func sessionsOf(ctx context.Context, db querier, query string, args ...any) ([]EndedSession, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()
	var ended []EndedSession
	for rows.Next() {
		var each EndedSession
		if err := rows.Scan(&each.ID, &each.User); err != nil {
			return nil, err
		}
		ended = append(ended, each)
	}
	return ended, rows.Err()
}

func (s *SQLite) EndSession(ctx context.Context, id string) (EndedSession, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return EndedSession{}, err
	}
	defer rollback(tx)
	ended, err := sessionsOf(ctx, tx, `SELECT sign_in_id, user_id FROM sessions WHERE sign_in_id = ?`, id)
	if err != nil {
		return EndedSession{}, err
	}
	if len(ended) == 0 {
		return EndedSession{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE sign_in_id = ?`, id); err != nil {
		return EndedSession{}, fmt.Errorf("end a session: %w", err)
	}
	return ended[0], tx.Commit()
}

func (s *SQLite) sessionsToEnd(ctx context.Context, end func(Session) bool) ([]Session, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions s JOIN users u ON u.id = s.user_id`)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()
	var doomed []Session
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		if end(session) {
			doomed = append(doomed, session)
		}
	}
	return doomed, rows.Err()
}

func (s *SQLite) EndSessions(ctx context.Context, end func(Session) bool) ([]EndedSession, error) {
	doomed, err := s.sessionsToEnd(ctx, end)
	if err != nil {
		return nil, err
	}
	var ended []EndedSession
	for _, session := range doomed {
		each, err := s.EndSession(ctx, session.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return ended, err
		}
		ended = append(ended, each)
	}
	return ended, nil
}

func (s *SQLite) EndExpired(ctx context.Context, now time.Time) ([]EndedSession, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollback(tx)
	ended, err := sessionsOf(ctx, tx, `SELECT sign_in_id, user_id FROM sessions WHERE expiry <= ?`, millis(now))
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expiry <= ?`, millis(now)); err != nil {
		return nil, fmt.Errorf("end expired sessions: %w", err)
	}
	return ended, tx.Commit()
}

// Logins is the login store over the sessions table. Committing only updates a
// session that SaveSession created, because a session must belong to a user.
func (s *SQLite) Logins() LoginStore { return logins{s} }

type logins struct{ store *SQLite }

func (l logins) FindCtx(ctx context.Context, token string) ([]byte, bool, error) {
	var data []byte
	err := l.store.reader.QueryRowContext(ctx, `SELECT data FROM sessions WHERE token = ? AND expiry > ?`, token, millis(l.store.now())).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (l logins) CommitCtx(ctx context.Context, token string, data []byte, expiry time.Time) error {
	result, err := l.store.writer.ExecContext(ctx, `UPDATE sessions SET data = ?, expiry = ? WHERE token = ?`, data, millis(expiry), token)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, fmt.Errorf("%w: no session to update", ErrNotFound))
	}
	return nil
}

func (l logins) DeleteCtx(ctx context.Context, token string) error {
	_, err := l.store.writer.ExecContext(ctx, `DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *SQLite) IdentityUser(ctx context.Context, issuer, subject string) (string, error) {
	var user string
	err := s.reader.QueryRowContext(ctx, `SELECT user_id FROM oidc_identities WHERE issuer = ? AND subject = ?`, issuer, subject).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return user, err
}

func insertIdentity(ctx context.Context, db execer, identity Identity) error {
	if identity.Issuer == "" || identity.Subject == "" || identity.User == "" {
		return errors.New("control: an identity needs an issuer, a subject and a user")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO oidc_identities (issuer, subject, user_id, created_at) VALUES (?, ?, ?, ?)`,
		identity.Issuer, identity.Subject, identity.User, millis(identity.Created))
	if duplicate(err) {
		return ErrExists
	}
	return err
}

func (s *SQLite) LinkIdentity(ctx context.Context, identity Identity) error {
	if identity.Created.IsZero() {
		identity.Created = s.now()
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if err := insertIdentity(ctx, tx, identity); err != nil {
		return err
	}
	if err := claimBootstrap(ctx, tx, identity.User); err != nil {
		return err
	}
	return tx.Commit()
}

// claimBootstrap forgets user as the bootstrap owner once an identity links
// to it, so no later identity can claim it as well.
func claimBootstrap(ctx context.Context, db execer, user string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM meta WHERE name = ? AND value = ?`, BootstrapOwnerMeta, user); err != nil {
		return fmt.Errorf("claim the bootstrap owner: %w", err)
	}
	return nil
}

func (s *SQLite) ClaimBootstrap(ctx context.Context, identity Identity) error {
	if identity.Created.IsZero() {
		identity.Created = s.now()
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE name = ?`, BootstrapOwnerMeta).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != identity.User) {
		return ErrNotBootstrap
	}
	if err != nil {
		return fmt.Errorf("read the bootstrap owner: %w", err)
	}
	user, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, owner))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotBootstrap
	}
	if err != nil {
		return fmt.Errorf("load the bootstrap owner: %w", err)
	}
	var linked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM oidc_identities WHERE user_id = ?)`, owner).Scan(&linked); err != nil {
		return fmt.Errorf("check the bootstrap owner's identities: %w", err)
	}
	if linked || user.HasPassword() || user.Disabled {
		return ErrNotBootstrap
	}
	if err := insertIdentity(ctx, tx, identity); errors.Is(err, ErrExists) {
		return ErrLinked
	} else if err != nil {
		return fmt.Errorf("link an identity: %w", err)
	}
	if err := claimBootstrap(ctx, tx, owner); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLite) Identities(ctx context.Context, user string) ([]Identity, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT issuer, subject, user_id, created_at FROM oidc_identities WHERE user_id = ? ORDER BY created_at, issuer, subject`, user)
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	defer rows.Close()
	var identities []Identity
	for rows.Next() {
		var identity Identity
		var created int64
		if err := rows.Scan(&identity.Issuer, &identity.Subject, &identity.User, &created); err != nil {
			return nil, err
		}
		identity.Created = fromMillis(created)
		identities = append(identities, identity)
	}
	return identities, rows.Err()
}

func (s *SQLite) SaveIRCToken(ctx context.Context, token IRCToken, hash string) error {
	if token.ID == "" || token.User == "" || strings.TrimSpace(token.Name) == "" || hash == "" {
		return errors.New("control: an IRC token needs an id, a user, a name and a hash")
	}
	if token.Created.IsZero() {
		token.Created = s.now()
	}
	_, err := s.writer.ExecContext(ctx, `INSERT INTO irc_tokens (id, user_id, name, token_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		token.ID, token.User, token.Name, hash, millis(token.Created))
	if duplicate(err) {
		return ErrExists
	}
	return err
}

const tokenColumns = `id, user_id, name, created_at, COALESCE(last_used_at, 0)` //nolint:gosec // G101: column names, the secret is stored only as a hash

func scanToken(row scanner) (IRCToken, error) {
	var token IRCToken
	var created, used int64
	err := row.Scan(&token.ID, &token.User, &token.Name, &created, &used)
	token.Created, token.LastUsed = fromMillis(created), fromMillis(used)
	return token, err
}

func (s *SQLite) IRCTokens(ctx context.Context, user string) ([]IRCToken, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT `+tokenColumns+` FROM irc_tokens WHERE user_id = ? ORDER BY created_at, id`, user)
	if err != nil {
		return nil, fmt.Errorf("list IRC tokens: %w", err)
	}
	defer rows.Close()
	var tokens []IRCToken
	for rows.Next() {
		token, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	return tokens, rows.Err()
}

func (s *SQLite) RevokeIRCToken(ctx context.Context, user, id string) error {
	result, err := s.writer.ExecContext(ctx, `DELETE FROM irc_tokens WHERE user_id = ? AND id = ?`, user, id)
	if err != nil {
		return fmt.Errorf("revoke an IRC token: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

func (s *SQLite) UseIRCToken(ctx context.Context, hash string, at time.Time, accept func(User) bool) (IRCToken, User, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return IRCToken{}, User{}, err
	}
	defer rollback(tx)
	token, err := scanToken(tx.QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM irc_tokens WHERE token_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return IRCToken{}, User{}, ErrNotFound
	}
	if err != nil {
		return IRCToken{}, User{}, err
	}
	user, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, token.User))
	if errors.Is(err, sql.ErrNoRows) {
		return IRCToken{}, User{}, ErrNotFound
	}
	if err != nil {
		return IRCToken{}, User{}, fmt.Errorf("load a user: %w", err)
	}
	if !accept(user) {
		return IRCToken{}, User{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE irc_tokens SET last_used_at = ? WHERE id = ?`, millis(at), token.ID); err != nil {
		return IRCToken{}, User{}, err
	}
	token.LastUsed = at.UTC()
	return token, user, tx.Commit()
}

func (s *SQLite) Meta(ctx context.Context, name string) (string, error) {
	var value string
	err := s.reader.QueryRowContext(ctx, `SELECT value FROM meta WHERE name = ?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return value, err
}

func upsertMeta(ctx context.Context, db execer, name, value string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO meta (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

func (s *SQLite) SetMeta(ctx context.Context, name, value string) error {
	return upsertMeta(ctx, s.writer, name, value)
}

func (s *SQLite) ClaimMeta(ctx context.Context, name, value string) (string, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`, name, value); err != nil {
		return "", fmt.Errorf("claim %s: %w", name, err)
	}
	var stored string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE name = ?`, name).Scan(&stored); err != nil {
		return "", fmt.Errorf("claim %s: %w", name, err)
	}
	return stored, tx.Commit()
}

func (s *SQLite) Import(ctx context.Context, batch Import) (err error) {
	// The import is followed by file moves that it has to survive, so its
	// commit syncs the journal instead of waiting for a checkpoint.
	conn, err := s.writer.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if _, err := conn.ExecContext(ctx, `PRAGMA synchronous = FULL`); err != nil {
		return fmt.Errorf("sync the import: %w", err)
	}
	defer func() {
		if _, restore := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA synchronous = NORMAL`); restore != nil {
			err = errors.Join(err, restore)
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	for _, user := range batch.Users {
		if user.Created.IsZero() {
			user.Created = s.now()
		}
		if err := insertUser(ctx, tx, user); err != nil {
			return err
		}
	}
	for _, session := range batch.Sessions {
		if err := insertSession(ctx, tx, session); err != nil {
			return err
		}
	}
	for _, identity := range batch.Identities {
		if identity.Created.IsZero() {
			identity.Created = s.now()
		}
		if err := insertIdentity(ctx, tx, identity); err != nil && !errors.Is(err, ErrExists) {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(batch.Meta)) {
		if err := upsertMeta(ctx, tx, name, batch.Meta[name]); err != nil {
			return err
		}
	}
	return tx.Commit()
}
