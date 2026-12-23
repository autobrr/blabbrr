package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	MinPasswordLength = 8
	maxPasswordBytes  = 1024
	maxUsernameLength = 64
	failuresPerMinute = 5
	// maxThrottled bounds how many usernames the failure throttle tracks.
	maxThrottled = 4096
	// revokeTimeout bounds the autobrr revocation that follows a password
	// change. It runs apart from the request, so a cancelled request cannot
	// leave the old password's grants in place.
	revokeTimeout = 30 * time.Second

	signInLifetime        = 30 * 24 * time.Hour
	lastingSignInLifetime = 50 * 365 * 24 * time.Hour

	// FirstUserMeta names the tenant id that the first user takes.
	FirstUserMeta  = control.FirstUserMeta
	ircTokenPrefix = "blabbrr_irc_" //nolint:gosec // G101: the marker in front of every generated IRC token, not a credential
)

var (
	ErrInvalid       = errors.New("auth: invalid")
	ErrSetUp         = errors.New("auth: the account is already set up")
	ErrNoAccount     = errors.New("auth: no account is set up yet")
	ErrRefused       = errors.New("auth: wrong username or password")
	ErrWrongPassword = errors.New("auth: the current password is wrong")
	ErrThrottled     = errors.New("auth: too many failed attempts, try again in a minute")
	ErrBusy          = errors.New("auth: server busy, try again in a few seconds")
	ErrNoUser        = errors.New("auth: no such user")
	ErrUserExists    = errors.New("auth: a user with that name already exists")
)

type Credentials struct {
	Username string
	Password string
}

type Pass string

// Holder is the signed-in user.
type Holder struct {
	HasPassword bool
	Username    string
	UserID      string
	Role        control.Role
}

func holderOf(user control.User) Holder {
	return Holder{HasPassword: user.HasPassword(), Username: user.Username, UserID: user.ID, Role: user.Role}
}

type Session struct {
	Holder
	SessionID string
	Method    domain.SignInMethod
	Client    string
}

type OIDCPolicy struct {
	issuer, subject, email string
}

func NewOIDCPolicy(issuer, subject, email string) (OIDCPolicy, error) {
	if issuer == "" {
		return OIDCPolicy{}, errors.New("OpenID Connect needs an issuer")
	}
	if email != "" && subject != "" {
		return OIDCPolicy{}, errors.New("set only one of oidc-allowed-email and oidc-allowed-subject")
	}
	return OIDCPolicy{issuer: issuer, subject: subject, email: foldASCIIEmail(email)}, nil
}

func foldASCIIEmail(email string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, email)
}

func (p OIDCPolicy) admits(identity domain.SignInIdentity) bool {
	if p.issuer == "" || identity.Issuer != p.issuer || identity.Subject == "" {
		return false
	}
	if p.subject != "" {
		return identity.Subject == p.subject
	}
	return p.email == "" || foldASCIIEmail(identity.VerifiedEmail) == p.email
}

// pinned reports whether the policy admits one person only.
func (p OIDCPolicy) pinned() bool { return p.subject != "" || p.email != "" }

type Options struct {
	DisableBuiltInLogin, AutoRedirect bool
	OIDC                              OIDCPolicy
	// OIDCAutoProvision creates a user for each admitted identity that no
	// user is linked to yet.
	OIDCAutoProvision bool
	Now               func() time.Time
	// SessionEnded runs after a session is removed, so the user's tenant can
	// drop the push devices bound to it.
	SessionEnded func(context.Context, control.EndedSession)
	// PasswordChanged runs after a user's password changes, so the user's
	// tenant can revoke the access that the old password granted. Until it
	// succeeds the change stays pending, and FeedsBlocked reports the user.
	PasswordChanged func(context.Context, string) error

	derive deriveKey
}

type Accounts struct {
	options  Options
	store    control.ControlStore
	now      func() time.Time
	mu       guard.Mutex
	failures *throttle
	visitors *hasher
	members  *hasher
	decoy    string
	// access wakes the IRC connections when a credential may have stopped
	// working, so they check theirs again at once.
	access accessSignal
}

func New(store control.ControlStore, options Options) *Accounts {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &Accounts{
		store: store, options: options, now: now, decoy: hashNoPasswordMatches(), failures: newThrottle(),
		visitors: newHasher(options.derive, visitorHashes), members: newHasher(options.derive, memberHashes),
	}
}

func (a *Accounts) passwordAllowed(hasPassword bool) bool {
	return hasPassword && !a.options.DisableBuiltInLogin
}

func (a *Accounts) allows(method domain.SignInMethod, id domain.SignInIdentity, hasPassword bool) bool {
	return (method == domain.Password && a.passwordAllowed(hasPassword)) || (method == domain.OIDC && a.options.OIDC.admits(id))
}

func (a *Accounts) ended(ctx context.Context, sessions ...control.EndedSession) {
	if a.options.SessionEnded == nil {
		return
	}
	for _, session := range sessions {
		a.options.SessionEnded(ctx, session)
	}
}

// ApplyPolicy creates the passwordless owner that OpenID Connect signs in to
// and ends the sessions that the current settings no longer admit.
func (a *Accounts) ApplyPolicy(ctx context.Context) error {
	if a.options.OIDC.issuer != "" {
		users, err := a.store.Users(ctx)
		if err != nil {
			return err
		}
		if len(users) == 0 {
			// Only a new installation gets a bootstrap owner that the first
			// provider identity may claim. A tenant that the single-user
			// migration moved over keeps its history for an identity that an
			// admin pins with oidc-allowed-subject or oidc-allowed-email.
			_, err := a.store.Meta(ctx, control.LegacyTenantMeta)
			if err != nil && !errors.Is(err, control.ErrNotFound) {
				return err
			}
			bootstrap := errors.Is(err, control.ErrNotFound)
			if _, err := a.createFirst(ctx, control.User{Username: "blabbrr", PasswordHash: domain.NoLocalPassword}, bootstrap); err != nil && !errors.Is(err, ErrSetUp) {
				return err
			}
		}
	}
	return a.EndIneligible(ctx)
}

// EndIneligible ends expired sessions and those the current settings refuse.
func (a *Accounts) EndIneligible(ctx context.Context) error {
	expired, err := a.store.EndExpired(ctx, a.now())
	a.ended(ctx, expired...)
	if err != nil {
		return err
	}
	refused, err := a.store.EndSessions(ctx, func(session control.Session) bool { return !a.AllowsSession(session) })
	a.ended(ctx, refused...)
	return err
}

type SignInMode string

const (
	Setup        SignInMode = "setup"
	PasswordOnly SignInMode = "password"
	OIDCOnly     SignInMode = "oidc"
	Both         SignInMode = "both"
	NoLogin      SignInMode = "none"
)

func (a *Accounts) Mode(hasPassword bool) SignInMode {
	if a.options.OIDC.issuer != "" {
		if a.passwordAllowed(hasPassword) {
			return Both
		}
		return OIDCOnly
	}
	if a.passwordAllowed(hasPassword) {
		return PasswordOnly
	}
	return NoLogin
}

func (a *Accounts) AutoRedirect() bool { return a.options.AutoRedirect }

// SignInMode describes the sign-in page: setup before the first user, and
// otherwise the methods that at least one user can use.
func (a *Accounts) SignInMode(ctx context.Context) (SignInMode, error) {
	users, err := a.store.Users(ctx)
	if err != nil {
		return "", err
	}
	if len(users) == 0 && a.options.OIDC.issuer == "" && !a.options.DisableBuiltInLogin {
		return Setup, nil
	}
	passwords := false
	for _, user := range users {
		passwords = passwords || (user.HasPassword() && !user.Disabled)
	}
	return a.Mode(passwords), nil
}

// Ready reports whether any user exists.
func (a *Accounts) Ready(ctx context.Context) (bool, error) {
	users, err := a.store.Users(ctx)
	if err != nil {
		return false, fmt.Errorf("auth: %w", err)
	}
	return len(users) > 0, nil
}

// createFirst creates the first user, an admin, unless a user exists. The
// control store decides in one transaction, so of several processes only one
// creates the first user.
func (a *Accounts) createFirst(ctx context.Context, user control.User, bootstrap bool) (control.User, error) {
	user.ID, user.Role, user.Stamp, user.Created = control.NewID(), control.Admin, rand.Text(), a.now()
	user, err := a.store.AddUser(ctx, control.NewUser{User: user, First: true, Bootstrap: bootstrap})
	if errors.Is(err, control.ErrHasUsers) || errors.Is(err, control.ErrExists) {
		return control.User{}, ErrSetUp
	}
	return user, err
}

// Create sets up the first user from the web client.
func (a *Accounts) Create(ctx context.Context, given Credentials) (Holder, Pass, error) {
	if a.options.OIDC.issuer != "" || a.options.DisableBuiltInLogin {
		return Holder{}, "", ErrSetUp
	}
	username, err := checkUsername(given.Username)
	if err != nil {
		return Holder{}, "", err
	}
	if err := checkPassword(given.Password); err != nil {
		return Holder{}, "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ready, err := a.Ready(ctx); err != nil || ready {
		return Holder{}, "", cmp.Or(err, ErrSetUp)
	}
	hash, err := a.visitors.hash(ctx, given.Password)
	if err != nil {
		return Holder{}, "", err
	}
	user, err := a.createFirst(ctx, control.User{Username: username, PasswordHash: hash}, false)
	if err != nil {
		return Holder{}, "", err
	}
	return holderOf(user), Pass(user.Stamp), nil
}

// AddUser creates a user with a password. The first user is always an admin.
// With a sign-in provider the first user comes from startup instead, so the
// provider's owner cannot be claimed before blabbrr runs.
func (a *Accounts) AddUser(ctx context.Context, given Credentials, role control.Role) (Holder, error) {
	if !role.Valid() {
		return Holder{}, fmt.Errorf("%w: unknown role %q", ErrInvalid, role)
	}
	username, err := checkUsername(given.Username)
	if err != nil {
		return Holder{}, err
	}
	if err := checkPassword(given.Password); err != nil {
		return Holder{}, err
	}
	hash, err := a.members.hash(ctx, given.Password)
	if err != nil {
		return Holder{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.options.OIDC.issuer != "" || a.options.DisableBuiltInLogin {
		if ready, err := a.Ready(ctx); err != nil || !ready {
			return Holder{}, cmp.Or(err, ErrSetUp)
		}
	}
	user, err := a.createFirst(ctx, control.User{Username: username, PasswordHash: hash}, false)
	if !errors.Is(err, ErrSetUp) {
		return holderOf(user), err
	}
	user = control.User{ID: control.NewID(), Username: username, PasswordHash: hash, Stamp: rand.Text(), Role: role, Created: a.now()}
	if err := a.store.CreateUser(ctx, user); err != nil {
		if errors.Is(err, control.ErrExists) {
			return Holder{}, ErrUserExists
		}
		return Holder{}, err
	}
	return holderOf(user), nil
}

// SignIn checks a username and password. Failed attempts slow down only
// that username, so guesses against one account leave every other alone.
func (a *Accounts) SignIn(ctx context.Context, given Credentials) (_ Holder, _ Pass, err error) {
	username := strings.TrimSpace(given.Username)
	if utf8.RuneCountInString(username) > maxUsernameLength {
		return Holder{}, "", ErrRefused
	}
	if err := a.failures.check(passwordKey(username), a.now()); err != nil {
		return Holder{}, "", err
	}
	var attempt attempt
	defer func() { attempt.end(errors.Is(err, ErrRefused)) }()
	if ready, err := a.Ready(ctx); err != nil || !ready {
		return Holder{}, "", cmp.Or(err, ErrNoAccount)
	}
	var user control.User
	found := false
	matched, err := a.visitors.matches(ctx, given.Password, func() (string, error) {
		var err error
		if attempt, err = a.failures.begin(passwordKey(username), a.now()); err != nil {
			return "", err
		}
		stored, err := a.store.UserByName(ctx, username)
		if err != nil && !errors.Is(err, control.ErrNotFound) {
			return "", fmt.Errorf("auth: %w", err)
		}
		user, found = stored, err == nil
		if !found || !user.HasPassword() {
			return a.decoy, nil
		}
		return user.PasswordHash, nil
	})
	if err != nil {
		return Holder{}, "", err
	}
	if !found || !matched || user.Disabled || !a.passwordAllowed(user.HasPassword()) {
		return Holder{}, "", ErrRefused
	}
	return holderOf(user), Pass(user.Stamp), nil
}

func (a *Accounts) SessionDeadline(lasting bool) time.Time {
	lifetime := signInLifetime
	if lasting {
		lifetime = lastingSignInLifetime
	}
	return a.now().Add(lifetime).UTC()
}

func SessionID(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (a *Accounts) startSession(ctx context.Context, session control.NewSession) error {
	if session.Token == "" || session.Stamp == "" || session.User == "" {
		return ErrRefused
	}
	session.ID = SessionID(session.Token)
	err := a.store.SaveSession(ctx, session)
	if errors.Is(err, control.ErrNotFound) {
		return ErrRefused
	}
	return err
}

// StartSession saves a password session for user.
func (a *Accounts) StartSession(ctx context.Context, token, user string, pass Pass, data []byte, expiry time.Time) error {
	if a.options.DisableBuiltInLogin {
		return ErrRefused
	}
	return a.startSession(ctx, control.NewSession{Token: token, User: user, Stamp: string(pass), Method: domain.Password, Data: data, Expiry: expiry})
}

// SignInOIDC finds the user an admitted provider identity signs in to.
func (a *Accounts) SignInOIDC(ctx context.Context, identity domain.SignInIdentity) (Holder, Pass, error) {
	if !a.options.OIDC.admits(identity) {
		return Holder{}, "", ErrRefused
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	user, err := a.identityUser(ctx, identity)
	if err != nil {
		return Holder{}, "", err
	}
	if user.Disabled {
		return Holder{}, "", ErrRefused
	}
	return holderOf(user), Pass(user.Stamp), nil
}

// identityUser resolves a provider identity. A linked identity keeps its
// user. An unlinked one signs in to the owner when the policy admits one
// person, and to the only user while the server has one, unless
// auto-provisioning gives it a new user instead. The passwordless owner made
// at startup goes to the first identity either way.
func (a *Accounts) identityUser(ctx context.Context, identity domain.SignInIdentity) (control.User, error) {
	id, err := a.store.IdentityUser(ctx, identity.Issuer, identity.Subject)
	if err == nil {
		user, err := a.store.User(ctx, id)
		return user, mapMissing(err)
	}
	if !errors.Is(err, control.ErrNotFound) {
		return control.User{}, err
	}
	users, err := a.store.Users(ctx)
	if err != nil {
		return control.User{}, err
	}
	var target control.User
	switch {
	case len(users) > 0 && a.options.OIDC.pinned():
		admin, ok := oldestAdmin(users)
		if !ok {
			return control.User{}, fmt.Errorf("%w: no enabled admin to sign in to, restore one first", ErrRefused)
		}
		target = admin
	case len(users) == 1 && !a.options.OIDCAutoProvision:
		target = users[0]
	case len(users) == 1 && !users[0].HasPassword():
		// Only the owner that startup made for a new installation goes to
		// the first identity. A passwordless user without linked identities
		// may also be one that the single-user migration moved over after
		// its sessions ended, and its history is not for whoever signs in
		// first.
		claim := control.Identity{Issuer: identity.Issuer, Subject: identity.Subject, User: users[0].ID, Created: a.now()}
		err := a.store.ClaimBootstrap(ctx, claim)
		switch {
		case err == nil:
			return users[0], nil
		case errors.Is(err, control.ErrNotBootstrap):
			return a.provision(ctx, identity, false)
		case errors.Is(err, control.ErrLinked):
			return control.User{}, ErrRefused
		default:
			return control.User{}, err
		}
	case a.options.OIDCAutoProvision:
		return a.provision(ctx, identity, len(users) == 0)
	default:
		return control.User{}, ErrRefused
	}
	return target, a.link(ctx, identity, target)
}

func (a *Accounts) link(ctx context.Context, identity domain.SignInIdentity, user control.User) error {
	return a.store.LinkIdentity(ctx, control.Identity{Issuer: identity.Issuer, Subject: identity.Subject, User: user.ID, Created: a.now()})
}

// oldestAdmin is the first enabled admin, the owner that a pinned policy
// signs in to.
func oldestAdmin(users []control.User) (control.User, bool) {
	for _, user := range users {
		if user.Role == control.Admin && !user.Disabled {
			return user, true
		}
	}
	return control.User{}, false
}

// provision creates a passwordless user for identity and links the identity
// to it in one transaction, so a failed attempt leaves neither behind.
func (a *Accounts) provision(ctx context.Context, identity domain.SignInIdentity, first bool) (control.User, error) {
	// A slash would read as a network to IRC clients that sign in as
	// user/network.
	base := strings.ReplaceAll(cmp.Or(identity.VerifiedEmail, "oidc-"+identity.Subject), "/", "-")
	if utf8.RuneCountInString(base) > maxUsernameLength-4 {
		base = string([]rune(base)[:maxUsernameLength-4])
	}
	link := control.Identity{Issuer: identity.Issuer, Subject: identity.Subject, Created: a.now()}
	for attempt := 0; attempt < 100; {
		name := base
		if attempt > 0 {
			name = fmt.Sprintf("%s-%d", base, attempt+1)
		}
		role := control.Member
		if first {
			role = control.Admin
		}
		user := control.User{ID: control.NewID(), Username: name, PasswordHash: domain.NoLocalPassword, Stamp: rand.Text(), Role: role, Created: a.now()}
		user, err := a.store.AddUser(ctx, control.NewUser{User: user, First: first, Identity: &link})
		switch {
		case errors.Is(err, control.ErrHasUsers):
			// Another process created the first user in the meantime.
			first = false
		case errors.Is(err, control.ErrExists):
			attempt++
		default:
			return user, err
		}
	}
	return control.User{}, fmt.Errorf("%w: no free username for %q", ErrInvalid, base)
}

// StartOIDCSession saves a provider session for user.
func (a *Accounts) StartOIDCSession(ctx context.Context, token, user string, pass Pass, identity domain.SignInIdentity, data []byte, expiry time.Time) error {
	if !a.options.OIDC.admits(identity) {
		return ErrRefused
	}
	linked, err := a.store.IdentityUser(ctx, identity.Issuer, identity.Subject)
	if errors.Is(err, control.ErrNotFound) || (err == nil && linked != user) {
		return ErrRefused
	}
	if err != nil {
		return err
	}
	return a.startSession(ctx, control.NewSession{Token: token, User: user, Stamp: string(pass), Method: domain.OIDC, Identity: identity, Data: data, Expiry: expiry})
}

func (a *Accounts) Resume(ctx context.Context, token string, pass Pass) (Session, error) {
	if token == "" || pass == "" {
		return Session{}, ErrRefused
	}
	id := SessionID(token)
	session, err := a.store.Session(ctx, id)
	if errors.Is(err, control.ErrNotFound) {
		return Session{}, ErrRefused
	}
	if err != nil {
		return Session{}, err
	}
	if !sameStamp(pass, session.Stamp) {
		return Session{}, ErrRefused
	}
	return a.eligible(ctx, session)
}

func (a *Accounts) CheckSession(ctx context.Context, id string) (Session, error) {
	session, err := a.store.Session(ctx, id)
	if errors.Is(err, control.ErrNotFound) {
		return Session{}, ErrRefused
	}
	if err != nil {
		return Session{}, err
	}
	return a.eligible(ctx, session)
}

// SessionOf reports whether session id is eligible and belongs to user.
func (a *Accounts) SessionOf(ctx context.Context, user, id string) (bool, error) {
	session, err := a.CheckSession(ctx, id)
	if errors.Is(err, ErrRefused) {
		return false, nil
	}
	return err == nil && session.UserID == user, err
}

func (a *Accounts) AllowsSession(session control.Session) bool {
	return !session.User.Disabled && a.allows(session.Method, session.Identity, session.User.HasPassword()) &&
		sameStamp(Pass(session.Stamp), session.User.Stamp) && a.now().Before(session.Expiry)
}

func (a *Accounts) eligible(ctx context.Context, session control.Session) (Session, error) {
	if !a.AllowsSession(session) {
		if err := a.RevokeSession(ctx, session.ID); err != nil {
			return Session{}, err
		}
		return Session{}, ErrRefused
	}
	return Session{Holder: holderOf(session.User), SessionID: session.ID, Method: session.Method, Client: session.Client}, nil
}

func (a *Accounts) RecordClient(ctx context.Context, session Session, client string) error {
	if client == session.Client {
		return nil
	}
	return a.store.SetSessionClient(ctx, session.SessionID, client)
}

func (a *Accounts) Clients(ctx context.Context) (map[string][]string, error) {
	return a.store.Clients(ctx, a.now())
}

// RevokeSession ends one session and lets its tenant drop what it bound to it.
func (a *Accounts) RevokeSession(ctx context.Context, id string) error {
	ended, err := a.store.EndSession(ctx, id)
	if errors.Is(err, control.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	a.ended(ctx, ended)
	return nil
}

// endUserSessions ends the sessions of user except keep. With a stamp it ends
// only the sessions from before that password, so a sign-in with the new
// password that another process saved in the meantime stays.
func (a *Accounts) endUserSessions(ctx context.Context, user, keep string, stamp Pass) error {
	ended, err := a.store.EndSessions(ctx, func(session control.Session) bool {
		return session.User.ID == user && session.ID != keep && (stamp == "" || !sameStamp(stamp, session.Stamp))
	})
	a.ended(ctx, ended...)
	return err
}

// ChangePassword replaces the signed-in user's password and ends their other
// sessions. The session named by current stays for the caller to renew.
func (a *Accounts) ChangePassword(ctx context.Context, session Session, pass Pass, current, next string) (Pass, error) {
	if err := checkPassword(next); err != nil {
		return "", err
	}
	user, err := a.user(ctx, session.UserID)
	if err != nil {
		return "", err
	}
	if err := a.failures.check(passwordKey(user.Username), a.now()); err != nil {
		return "", err
	}
	if !a.passwordAllowed(user.HasPassword()) || !sameStamp(pass, user.Stamp) {
		return "", ErrRefused
	}
	var attempt attempt
	matched, err := a.members.matches(ctx, current, func() (string, error) {
		var err error
		attempt, err = a.failures.begin(passwordKey(user.Username), a.now())
		return user.PasswordHash, err
	})
	attempt.end(err == nil && !matched)
	if err != nil {
		return "", err
	}
	if !matched {
		return "", ErrWrongPassword
	}
	hash, err := a.members.hash(ctx, next)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// The current session moves to the new stamp with the password, so a
	// check on it while it renews does not end it and drop its devices.
	stamp, err := a.replace(ctx, user, hash, session.SessionID)
	if err != nil {
		return "", err
	}
	// The password is changed now, so the cleanup runs to the end even if
	// the request is cancelled.
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	// A revocation that fails stays pending and keeps autobrr out.
	_ = a.revoke(after, control.Revocation{User: user.ID, Stamp: string(stamp)})
	a.access.notify()
	return stamp, a.endUserSessions(after, user.ID, session.SessionID, stamp)
}

func (a *Accounts) Holder(ctx context.Context, id string) (Holder, error) {
	user, err := a.user(ctx, id)
	return holderOf(user), err
}

// Users lists every user.
func (a *Accounts) Users(ctx context.Context) ([]control.User, error) {
	return a.store.Users(ctx)
}

// Find looks a user up by name.
func (a *Accounts) Find(ctx context.Context, username string) (control.User, error) {
	user, err := a.store.UserByName(ctx, strings.TrimSpace(username))
	return user, mapMissing(err)
}

// ResetPassword sets a user's password without the current one and ends
// every session of that user.
func (a *Accounts) ResetPassword(ctx context.Context, username, next string) (Holder, error) {
	if err := checkPassword(next); err != nil {
		return Holder{}, err
	}
	hash, err := a.members.hash(ctx, next)
	if err != nil {
		return Holder{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	user, err := a.Find(ctx, username)
	if err != nil {
		return Holder{}, err
	}
	stamp, err := a.replace(ctx, user, hash, "")
	if err != nil {
		return Holder{}, err
	}
	a.access.notify()
	holder := holderOf(user)
	holder.HasPassword = true
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	ended := a.endUserSessions(after, user.ID, "", stamp)
	if err := a.revoke(after, control.Revocation{User: user.ID, Stamp: string(stamp)}); err != nil {
		ended = errors.Join(ended, fmt.Errorf("the password changed, but its autobrr access is not revoked yet: %w", err))
	}
	return holder, ended
}

// DeleteUser removes a user, their sessions, identities and IRC tokens. The
// control store retires the user's id and records their tenant folder as
// pending removal, which tenant.RemoveDeleted finishes.
func (a *Accounts) DeleteUser(ctx context.Context, username string) (control.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	user, err := a.Find(ctx, username)
	if err != nil {
		return control.User{}, err
	}
	ended, err := a.store.DeleteUser(ctx, user.ID)
	a.access.notify()
	a.ended(ctx, ended...)
	return user, mapMissing(err)
}

// SetRole changes what a user may manage.
func (a *Accounts) SetRole(ctx context.Context, username string, role control.Role) error {
	user, err := a.Find(ctx, username)
	if err != nil {
		return err
	}
	return mapMissing(a.store.SetRole(ctx, user.ID, role))
}

// SetDisabled stops or restores a user's access. Disabling ends their sessions.
func (a *Accounts) SetDisabled(ctx context.Context, username string, disabled bool) error {
	user, err := a.Find(ctx, username)
	if err != nil {
		return err
	}
	if err := a.store.SetDisabled(ctx, user.ID, disabled); err != nil {
		return mapMissing(err)
	}
	if disabled {
		a.access.notify()
		return a.endUserSessions(ctx, user.ID, "", "")
	}
	return nil
}

// replace sets a new password. The control store records a pending autobrr
// revocation with it, which revoke clears.
func (a *Accounts) replace(ctx context.Context, user control.User, hash, keep string) (Pass, error) {
	stamp := rand.Text()
	replaced, err := a.store.ReplacePassword(ctx, control.PasswordChange{User: user.ID, From: user.Stamp, Hash: hash, Stamp: stamp, KeepSession: keep})
	if err != nil {
		return "", fmt.Errorf("auth: %w", err)
	}
	if !replaced {
		return "", ErrRefused
	}
	return Pass(stamp), nil
}

// revoke ends the autobrr access that the password before revocation granted
// and then clears the pending revocation.
func (a *Accounts) revoke(ctx context.Context, revocation control.Revocation) error {
	// A caller that goes away part way must not leave the grants of the old
	// password in place while the revocation still counts as pending.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	if a.options.PasswordChanged != nil {
		if err := a.options.PasswordChanged(ctx, revocation.User); err != nil {
			return err
		}
	}
	return a.store.ClearRevocation(ctx, revocation)
}

// FinishRevocations retries the autobrr revocations that earlier password
// changes left pending.
func (a *Accounts) FinishRevocations(ctx context.Context) error {
	pending, err := a.store.PendingRevocations(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, revocation := range pending {
		if err := a.revoke(ctx, revocation); err != nil {
			errs = append(errs, fmt.Errorf("user %s: %w", revocation.User, err))
		}
	}
	return errors.Join(errs...)
}

// FeedsBlocked reports whether user's autobrr grants may still predate their
// password. It retries a pending revocation first and reports true while it
// keeps failing.
func (a *Accounts) FeedsBlocked(ctx context.Context, user string) (bool, error) {
	pending, err := a.store.PendingRevocations(ctx)
	if err != nil {
		return true, err
	}
	for _, revocation := range pending {
		if revocation.User == user {
			if err := a.revoke(ctx, revocation); err != nil {
				return true, err
			}
		}
	}
	return false, nil
}

func (a *Accounts) user(ctx context.Context, id string) (control.User, error) {
	user, err := a.store.User(ctx, id)
	switch {
	case errors.Is(err, control.ErrNotFound):
		return control.User{}, ErrNoAccount
	case err != nil:
		return control.User{}, fmt.Errorf("auth: %w", err)
	}
	return user, nil
}

func mapMissing(err error) error {
	if errors.Is(err, control.ErrNotFound) {
		return ErrNoUser
	}
	return err
}

// IssueIRCToken creates a password for one external IRC client of a user and
// returns it once.
func (a *Accounts) IssueIRCToken(ctx context.Context, username, name string) (control.IRCToken, string, error) {
	user, err := a.Find(ctx, username)
	if err != nil {
		return control.IRCToken{}, "", err
	}
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || utf8.RuneCountInString(name) > maxUsernameLength {
		return control.IRCToken{}, "", fmt.Errorf("%w: name the device with up to %d characters", ErrInvalid, maxUsernameLength)
	}
	secret := ircTokenPrefix + strings.ToLower(rand.Text())
	token := control.IRCToken{ID: control.NewID(), User: user.ID, Name: name, Created: a.now()}
	if err := a.store.SaveIRCToken(ctx, token, ircTokenHash(secret)); err != nil {
		return control.IRCToken{}, "", err
	}
	return token, secret, nil
}

// IRCTokens lists a user's IRC client passwords without their secrets.
func (a *Accounts) IRCTokens(ctx context.Context, username string) ([]control.IRCToken, error) {
	user, err := a.Find(ctx, username)
	if err != nil {
		return nil, err
	}
	return a.store.IRCTokens(ctx, user.ID)
}

// RevokeIRCToken stops one IRC client password from working.
func (a *Accounts) RevokeIRCToken(ctx context.Context, username, id string) error {
	user, err := a.Find(ctx, username)
	if err != nil {
		return err
	}
	if err := a.store.RevokeIRCToken(ctx, user.ID, id); errors.Is(err, control.ErrNotFound) {
		return fmt.Errorf("%w: %s has no IRC token %q", ErrNoUser, user.Username, id)
	} else if err != nil {
		return err
	}
	a.access.notify()
	return nil
}

// IRCGrant is an IRC client's sign-in and the credential it used, which
// CheckIRC checks again while the client stays connected.
type IRCGrant struct {
	Holder
	// TokenID names the IRC token the client signed in with, or is "" when
	// it used the password.
	TokenID string
	// stamp is the password stamp at sign-in, for a password sign-in.
	stamp Pass
}

// CheckIRC reports ErrRefused once the credential behind grant stops working:
// its IRC token is revoked, the password it used changes or stops being
// allowed, or the user is disabled or deleted. IRC tokens outlive password
// changes.
func (a *Accounts) CheckIRC(ctx context.Context, grant IRCGrant) error {
	user, err := a.store.User(ctx, grant.UserID)
	switch {
	case errors.Is(err, control.ErrNotFound):
		return ErrRefused
	case err != nil:
		return fmt.Errorf("auth: %w", err)
	case user.Disabled:
		return ErrRefused
	}
	if grant.TokenID == "" {
		if !a.passwordAllowed(user.HasPassword()) || !sameStamp(grant.stamp, user.Stamp) {
			return ErrRefused
		}
		return nil
	}
	tokens, err := a.store.IRCTokens(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if !slices.ContainsFunc(tokens, func(token control.IRCToken) bool { return token.ID == grant.TokenID }) {
		return ErrRefused
	}
	return nil
}

// IRCAccessChanged returns a channel that closes the next time a user is
// disabled or deleted, a password changes or an IRC token is revoked.
// Connected IRC clients then run CheckIRC again.
func (a *Accounts) IRCAccessChanged() <-chan struct{} {
	return a.access.wait()
}

// accessSignal is closed and replaced each time access may have ended.
type accessSignal struct {
	mu      guard.Mutex
	changed chan struct{}
}

func (s *accessSignal) wait() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

func (s *accessSignal) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

// SignInIRC checks the username and secret an external IRC client sends.
// The secret is one of the user's IRC tokens or, where password sign-in is
// allowed, the user's password. Failed token attempts slow down only that
// username's IRC sign-ins.
func (a *Accounts) SignInIRC(ctx context.Context, username, secret string) (_ IRCGrant, err error) {
	if !strings.HasPrefix(secret, ircTokenPrefix) {
		holder, stamp, err := a.SignIn(ctx, Credentials{Username: username, Password: secret})
		if errors.Is(err, ErrNoAccount) {
			return IRCGrant{}, ErrRefused
		}
		if err != nil {
			return IRCGrant{}, err
		}
		return IRCGrant{Holder: holder, stamp: stamp}, nil
	}
	username = strings.TrimSpace(username)
	attempt, err := a.failures.begin(ircKey(username), a.now())
	if err != nil {
		return IRCGrant{}, err
	}
	defer func() { attempt.end(errors.Is(err, ErrRefused)) }()
	// The store records the token's use only for the owner it signs in.
	token, user, err := a.store.UseIRCToken(ctx, ircTokenHash(secret), a.now(), func(user control.User) bool {
		return !user.Disabled && subtle.ConstantTimeCompare([]byte(user.Username), []byte(username)) == 1
	})
	if errors.Is(err, control.ErrNotFound) {
		return IRCGrant{}, ErrRefused
	}
	if err != nil {
		return IRCGrant{}, err
	}
	return IRCGrant{Holder: holderOf(user), TokenID: token.ID}, nil
}

func ircTokenHash(secret string) string {
	digest := sha256.Sum256([]byte("irc-token:" + secret))
	return hex.EncodeToString(digest[:])
}

func sameStamp(pass Pass, stamp string) bool {
	return pass != "" && stamp != "" && subtle.ConstantTimeCompare([]byte(pass), []byte(stamp)) == 1
}

func checkUsername(raw string) (string, error) {
	username := strings.TrimSpace(raw)
	switch {
	case username == "":
		return "", fmt.Errorf("%w: pick a username", ErrInvalid)
	case !utf8.ValidString(username) || strings.ContainsFunc(username, unicode.IsControl):
		return "", fmt.Errorf("%w: the username has a character that cannot be typed", ErrInvalid)
	case utf8.RuneCountInString(username) > maxUsernameLength:
		return "", fmt.Errorf("%w: the username can have at most %d characters", ErrInvalid, maxUsernameLength)
	case strings.ContainsRune(username, '/'):
		// IRC clients sign in as user/network.
		return "", fmt.Errorf("%w: the username cannot contain /", ErrInvalid)
	}
	return username, nil
}

func checkPassword(password string) error {
	switch {
	case utf8.RuneCountInString(password) < MinPasswordLength:
		return fmt.Errorf("%w: the password needs at least %d characters", ErrInvalid, MinPasswordLength)
	case len(password) > maxPasswordBytes:
		return fmt.Errorf("%w: the password can have at most %d bytes", ErrInvalid, maxPasswordBytes)
	}
	return nil
}
