// Package control keeps the control plane: the blabbrr users, their sign-in
// sessions, the provider identities linked to them and the tokens that
// external IRC clients sign in with. Each user's chat data lives in a separate
// tenant database, so nothing here reads or writes chat history.
package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	// ErrNotFound reports a user, session, identity or token that does not exist.
	ErrNotFound = errors.New("control: not found")
	// ErrExists reports a username, identity or token that is already taken.
	ErrExists = errors.New("control: already exists")
	// ErrHasUsers reports that the first user exists already.
	ErrHasUsers = errors.New("control: a user exists already")
	// ErrLinked reports a provider identity that is linked to a user already.
	ErrLinked = errors.New("control: the identity is linked already")
	// ErrRetired reports a user id that belonged to a deleted user.
	ErrRetired = errors.New("control: the id belonged to a deleted user")
	// ErrNotBootstrap reports a user that is not an unclaimed bootstrap owner.
	ErrNotBootstrap = errors.New("control: the user is not an unclaimed bootstrap owner")
)

// FirstUserMeta names the tenant id that the first user takes. The
// single-user migration and imports before the first sign-up set it, so the
// user created later owns the history that was already there. Creating the
// first user consumes it, and deleting the user that holds it clears it.
const FirstUserMeta = "first_user_id"

// BootstrapOwnerMeta names the passwordless owner that startup made for a new,
// empty installation with a sign-in provider. The first provider identity
// may claim that owner once. A user that the single-user migration moved over
// never carries it, so a provider identity cannot claim existing history by
// sign-in alone.
const BootstrapOwnerMeta = "bootstrap_owner"

// LegacyTenantMeta names the tenant that the single-user database moved to.
const LegacyTenantMeta = "legacy_tenant"

// LoginStore keeps the data behind each signed-in browser's cookie. The HTTP
// session manager reads and writes it by token.
type LoginStore interface {
	FindCtx(ctx context.Context, token string) ([]byte, bool, error)
	CommitCtx(ctx context.Context, token string, data []byte, expiry time.Time) error
	DeleteCtx(ctx context.Context, token string) error
}

// Role decides what a user may manage beyond their own chat.
type Role string

const (
	Admin  Role = "admin"
	Member Role = "user"
)

// Valid reports whether r is one of the known roles.
func (r Role) Valid() bool { return r == Admin || r == Member }

// User is one blabbrr user. Their networks, history and settings live in the
// tenant database named by ID.
type User struct {
	ID           string
	Username     string
	PasswordHash string
	Stamp        string
	Role         Role
	Disabled     bool
	Created      time.Time
}

// HasPassword reports whether the user can sign in with a local password.
func (u User) HasPassword() bool {
	return u.PasswordHash != "" && u.PasswordHash != domain.NoLocalPassword
}

// NewID returns a random user or token id that is safe as a folder name.
func NewID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// NewSession is a sign-in session to save for a user.
type NewSession struct {
	Token    string
	ID       string
	User     string
	Stamp    string
	Method   domain.SignInMethod
	Identity domain.SignInIdentity
	Data     []byte
	Expiry   time.Time
}

// Session is a saved sign-in session together with the user it belongs to.
type Session struct {
	ID       string
	User     User
	Stamp    string
	Method   domain.SignInMethod
	Identity domain.SignInIdentity
	Client   string
	Expiry   time.Time
}

// EndedSession names a session that was removed, so the user's tenant can drop
// the push devices bound to it.
type EndedSession struct {
	ID   string
	User string
}

// IRCToken is a password that one external IRC client uses to sign in as a
// user. Only a hash of the secret is stored.
type IRCToken struct {
	ID       string
	User     string
	Name     string
	Created  time.Time
	LastUsed time.Time
}

// Identity links a provider identity to a user.
type Identity struct {
	Issuer  string
	Subject string
	User    string
	Created time.Time
}

// NewUser is a user to create in one transaction.
type NewUser struct {
	User User
	// First creates the first user only, failing with ErrHasUsers when any
	// user exists. The user takes the id stored under FirstUserMeta, if any.
	First bool
	// Identity, when set, is linked to the user in the same transaction.
	// Its User field is filled in.
	Identity *Identity
	// Bootstrap records the user under BootstrapOwnerMeta in the same
	// transaction, so the first provider identity may claim it.
	Bootstrap bool
}

// PasswordChange replaces a user's password if it still has stamp From.
type PasswordChange struct {
	User, From, Hash, Stamp string
	// KeepSession, when set, moves that session of the user to the new
	// stamp in the same transaction, so it stays valid while it renews.
	KeepSession string
}

// Revocation is a password change whose autobrr grants still have to be
// revoked in the user's tenant.
type Revocation struct {
	User, Stamp string
}

// Import is a batch written in one transaction, such as the account and
// sessions that the single-user layout kept in its history database.
type Import struct {
	Users      []User
	Sessions   []NewSession
	Identities []Identity
	Meta       map[string]string
}

// ControlStore is the control plane database. Its queries stay within
// standard SQL, so a PostgreSQL implementation can sit beside the SQLite one.
type ControlStore interface {
	Users(ctx context.Context) ([]User, error)
	User(ctx context.Context, id string) (User, error)
	UserByName(ctx context.Context, username string) (User, error)
	CreateUser(ctx context.Context, user User) error
	// AddUser creates a user, as the first user or with a linked identity, in
	// one transaction and returns it as saved.
	AddUser(ctx context.Context, user NewUser) (User, error)
	// DeleteUser removes a user and, in the same transaction, retires their
	// id and records their folder as pending removal.
	DeleteUser(ctx context.Context, id string) ([]EndedSession, error)
	// PendingDeletions lists deleted users whose folders are not removed yet.
	PendingDeletions(ctx context.Context) ([]string, error)
	// FinishDeletion records that a deleted user's folder is gone. The id
	// stays retired.
	FinishDeletion(ctx context.Context, id string) error
	// ReplacePassword applies change and records a pending Revocation in the
	// same transaction. It reports false when the stamp moved on or
	// KeepSession has ended.
	ReplacePassword(ctx context.Context, change PasswordChange) (bool, error)
	PendingRevocations(ctx context.Context) ([]Revocation, error)
	// ClearRevocation forgets revocation unless a later change replaced it.
	ClearRevocation(ctx context.Context, revocation Revocation) error
	SetRole(ctx context.Context, id string, role Role) error
	SetDisabled(ctx context.Context, id string, disabled bool) error

	// Logins serves the session data for the HTTP session manager.
	Logins() LoginStore
	// SaveSession saves session only while its user is enabled and still has
	// its stamp, so a sign-in in flight cannot outlive a password change or a
	// disabled user. It reports ErrNotFound otherwise.
	SaveSession(ctx context.Context, session NewSession) error
	Session(ctx context.Context, id string) (Session, error)
	SetSessionClient(ctx context.Context, id, client string) error
	Clients(ctx context.Context, now time.Time) (map[string][]string, error)
	EndSession(ctx context.Context, id string) (EndedSession, error)
	EndSessions(ctx context.Context, end func(Session) bool) ([]EndedSession, error)
	EndExpired(ctx context.Context, now time.Time) ([]EndedSession, error)

	IdentityUser(ctx context.Context, issuer, subject string) (string, error)
	// LinkIdentity links identity to its user. A bootstrap owner that gets an
	// identity this way is claimed.
	LinkIdentity(ctx context.Context, identity Identity) error
	// ClaimBootstrap links identity to its user only while that user is the
	// unclaimed bootstrap owner, and claims it in the same transaction. It
	// reports ErrNotBootstrap otherwise.
	ClaimBootstrap(ctx context.Context, identity Identity) error
	Identities(ctx context.Context, user string) ([]Identity, error)

	SaveIRCToken(ctx context.Context, token IRCToken, hash string) error
	IRCTokens(ctx context.Context, user string) ([]IRCToken, error)
	RevokeIRCToken(ctx context.Context, user, id string) error
	// UseIRCToken finds the token with hash and its user, and records its use
	// only if accept takes that user. It reports ErrNotFound otherwise.
	UseIRCToken(ctx context.Context, hash string, at time.Time, accept func(User) bool) (IRCToken, User, error)

	Meta(ctx context.Context, name string) (string, error)
	SetMeta(ctx context.Context, name, value string) error
	// ClaimMeta stores value under name unless a value is there already, and
	// returns the stored value.
	ClaimMeta(ctx context.Context, name, value string) (string, error)
	// Import writes batch in one transaction that is on disk when it returns.
	Import(ctx context.Context, batch Import) error

	Close() error
}
