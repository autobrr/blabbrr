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
	_, err := db.ExecContext(ctx, `INSERT INTO users (`+userColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		user.ID, user.Username, user.PasswordHash, user.Stamp, user.Role, user.Disabled, millis(user.Created))
	if duplicate(err) {
		return ErrExists
	}
	if err != nil {
		return fmt.Errorf("create a user: %w", err)
	}
	return nil
}

func (s *SQLite) CreateUser(ctx context.Context, user User) error {
	if user.Created.IsZero() {
		user.Created = s.now()
	}
	return insertUser(ctx, s.writer, user)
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
	return ended, tx.Commit()
}

func (s *SQLite) ReplacePassword(ctx context.Context, id, fromStamp, hash, stamp string) (bool, error) {
	result, err := s.writer.ExecContext(ctx, `UPDATE users SET password_hash = ?, stamp = ? WHERE id = ? AND stamp = ?`, hash, stamp, id, fromStamp)
	if err != nil {
		return false, fmt.Errorf("replace the password: %w", err)
	}
	n, err := result.RowsAffected()
	return n == 1, err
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
	return insertSession(ctx, s.writer, session)
}

const sessionColumns = `s.sign_in_id, s.stamp, s.method, s.issuer, s.subject, s.verified_email, s.expiry,
	u.id, u.username, u.password_hash, u.stamp, u.role, u.disabled, u.created_at`

func scanSession(row scanner) (Session, error) {
	var session Session
	var expiry, created int64
	user := &session.User
	err := row.Scan(&session.ID, &session.Stamp, &session.Method, &session.Identity.Issuer, &session.Identity.Subject,
		&session.Identity.VerifiedEmail, &expiry,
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
	return insertIdentity(ctx, s.writer, identity)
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

func (s *SQLite) UseIRCToken(ctx context.Context, hash string, at time.Time) (IRCToken, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return IRCToken{}, err
	}
	defer rollback(tx)
	token, err := scanToken(tx.QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM irc_tokens WHERE token_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return IRCToken{}, ErrNotFound
	}
	if err != nil {
		return IRCToken{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE irc_tokens SET last_used_at = ? WHERE id = ?`, millis(at), token.ID); err != nil {
		return IRCToken{}, err
	}
	token.LastUsed = at.UTC()
	return token, tx.Commit()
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

func (s *SQLite) Import(ctx context.Context, batch Import) error {
	tx, err := s.writer.BeginTx(ctx, nil)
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
