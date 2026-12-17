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
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	MinPasswordLength = 8
	maxPasswordBytes  = 1024
	maxUsernameLength = 64
	failuresPerMinute = 5
)

var (
	ErrInvalid       = errors.New("auth: invalid")
	ErrSetUp         = errors.New("auth: the account is already set up")
	ErrNoAccount     = errors.New("auth: no account is set up yet")
	ErrRefused       = errors.New("auth: wrong username or password")
	ErrWrongPassword = errors.New("auth: the current password is wrong")
	ErrThrottled     = errors.New("auth: too many failed attempts, try again in a minute")
)

type Store interface {
	RetainSessions(ctx context.Context, keep func(domain.SignInMethod, domain.SignInIdentity) bool) error
	CreateSession(ctx context.Context, token, id, stamp string, method domain.SignInMethod, identity domain.SignInIdentity, data []byte, expiry time.Time) error
	BindSession(ctx context.Context, token, id, stamp string) error
	SignInSession(ctx context.Context, id string) (domain.SignInSession, bool, error)
	RevokeSession(ctx context.Context, id string, identify func(string) string) error
	Account(ctx context.Context) (domain.Account, bool, error)
	CreateAccount(ctx context.Context, account domain.Account) (bool, error)
	ReplacePassword(ctx context.Context, fromStamp, hash, stamp string) (bool, error)
}

type Credentials struct {
	Username string
	Password string
}

type Pass string

type Holder struct {
	HasPassword bool
	Username    string
}

type Session struct {
	Holder
	SessionID string
	Method    domain.SignInMethod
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

type Options struct {
	DisableBuiltInLogin, AutoRedirect bool
	OIDC                              OIDCPolicy
	Now                               func() time.Time
}

type Accounts struct {
	options  Options
	store    Store
	now      func() time.Time
	mu       guard.Mutex
	failures *rate.Limiter
}

func New(store Store, options Options) *Accounts {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &Accounts{store: store, options: options, now: now, failures: rate.NewLimiter(rate.Every(time.Minute/failuresPerMinute), failuresPerMinute)}
}

func (a *Accounts) passwordAllowed(hasPassword bool) bool {
	return hasPassword && !a.options.DisableBuiltInLogin
}

func (a *Accounts) allows(method domain.SignInMethod, id domain.SignInIdentity, hasPassword bool) bool {
	return (method == domain.Password && a.passwordAllowed(hasPassword)) || (method == domain.OIDC && a.options.OIDC.admits(id))
}

func (a *Accounts) ApplyPolicy(ctx context.Context) error {
	if a.options.OIDC.issuer != "" {
		if _, err := a.store.CreateAccount(ctx, domain.Account{Username: "blabbrr", PasswordHash: domain.NoLocalPassword, Stamp: rand.Text()}); err != nil {
			return err
		}
	}
	account, found, err := a.store.Account(ctx)
	if err != nil {
		return err
	}
	return a.store.RetainSessions(ctx, func(method domain.SignInMethod, id domain.SignInIdentity) bool {
		return found && a.allows(method, id, account.HasPassword())
	})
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

func (a *Accounts) SignInMode(ctx context.Context) (SignInMode, error) {
	account, found, err := a.store.Account(ctx)
	if err != nil {
		return "", err
	}
	if !found && a.options.OIDC.issuer == "" && !a.options.DisableBuiltInLogin {
		return Setup, nil
	}
	return a.Mode(account.HasPassword()), nil
}

func (a *Accounts) Ready(ctx context.Context) (bool, error) {
	_, found, err := a.store.Account(ctx)
	if err != nil {
		return false, fmt.Errorf("auth: %w", err)
	}
	return found, nil
}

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
	hash, err := hashPassword(given.Password)
	if err != nil {
		return Holder{}, "", err
	}
	stamp := rand.Text()
	created, err := a.store.CreateAccount(ctx, domain.Account{Username: username, PasswordHash: hash, Stamp: stamp})
	if err != nil || !created {
		return Holder{}, "", cmp.Or(err, ErrSetUp)
	}
	return Holder{Username: username, HasPassword: true}, Pass(stamp), nil
}

func (a *Accounts) SignIn(ctx context.Context, given Credentials) (Holder, Pass, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.throttled(); err != nil {
		return Holder{}, "", err
	}
	account, err := a.account(ctx)
	if err != nil {
		return Holder{}, "", err
	}
	if !a.passwordAllowed(account.HasPassword()) {
		return Holder{}, "", ErrRefused
	}
	matched, err := matches(given.Password, account)
	if err != nil {
		return Holder{}, "", err
	}
	sameName := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(given.Username)), []byte(account.Username)) == 1
	if !matched || !sameName {
		a.failed()
		return Holder{}, "", ErrRefused
	}
	return Holder{Username: account.Username, HasPassword: true}, Pass(account.Stamp), nil
}

func (a *Accounts) SessionDeadline() time.Time {
	return a.now().Add(30 * 24 * time.Hour).UTC()
}

func SessionID(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (a *Accounts) StartSession(ctx context.Context, token string, pass Pass, data []byte, expiry time.Time) error {
	if token == "" || pass == "" || a.options.DisableBuiltInLogin {
		return ErrRefused
	}
	return a.store.CreateSession(ctx, token, SessionID(token), string(pass), domain.Password, domain.SignInIdentity{}, data, expiry)
}

func (a *Accounts) SignInOIDC(ctx context.Context, identity domain.SignInIdentity) (Holder, Pass, error) {
	if !a.options.OIDC.admits(identity) {
		return Holder{}, "", ErrRefused
	}
	account, err := a.account(ctx)
	if err != nil {
		return Holder{}, "", err
	}
	return Holder{Username: account.Username, HasPassword: account.HasPassword()}, Pass(account.Stamp), nil
}

func (a *Accounts) StartOIDCSession(ctx context.Context, token string, pass Pass, identity domain.SignInIdentity, data []byte, expiry time.Time) error {
	if token == "" || pass == "" || !a.options.OIDC.admits(identity) {
		return ErrRefused
	}
	return a.store.CreateSession(ctx, token, SessionID(token), string(pass), domain.OIDC, identity, data, expiry)
}

func (a *Accounts) Resume(ctx context.Context, token string, pass Pass) (Session, error) {
	if token == "" || pass == "" {
		return Session{}, ErrRefused
	}
	id := SessionID(token)
	session, found, err := a.store.SignInSession(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if !found {
		// Logins issued before migration 029 carry their stamp only in the saved session data.
		if err := a.store.BindSession(ctx, token, id, string(pass)); err != nil {
			return Session{}, err
		}
		session, found, err = a.store.SignInSession(ctx, id)
		if err != nil {
			return Session{}, err
		}
	}
	if !found || !sameStamp(pass, session.Stamp) {
		return Session{}, ErrRefused
	}
	return a.eligible(ctx, id, session)
}

func (a *Accounts) CheckSession(ctx context.Context, id string) (Session, error) {
	session, found, err := a.store.SignInSession(ctx, id)
	if err != nil || !found {
		return Session{}, cmp.Or(err, ErrRefused)
	}
	return a.eligible(ctx, id, session)
}

func (a *Accounts) AllowsSession(session domain.SignInSession) bool {
	return a.allows(session.Method, session.Identity, session.HasPassword) &&
		sameStamp(Pass(session.Stamp), session.AccountStamp) && a.now().UnixMilli() < int64(session.Expires)
}

func (a *Accounts) eligible(ctx context.Context, id string, session domain.SignInSession) (Session, error) {
	if !a.AllowsSession(session) {
		if err := a.RevokeSession(ctx, id); err != nil {
			return Session{}, err
		}
		return Session{}, ErrRefused
	}
	return Session{Holder: Holder{Username: session.Username, HasPassword: session.HasPassword}, SessionID: id, Method: session.Method}, nil
}

func (a *Accounts) RevokeSession(ctx context.Context, id string) error {
	return a.store.RevokeSession(ctx, id, SessionID)
}

func (a *Accounts) ChangePassword(ctx context.Context, pass Pass, current, next string) (Pass, error) {
	if err := checkPassword(next); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.throttled(); err != nil {
		return "", err
	}
	account, err := a.account(ctx)
	if err != nil {
		return "", err
	}
	if !a.passwordAllowed(account.HasPassword()) || !sameStamp(pass, account.Stamp) {
		return "", ErrRefused
	}
	matched, err := matches(current, account)
	if err != nil {
		return "", err
	}
	if !matched {
		a.failed()
		return "", ErrWrongPassword
	}
	return a.replace(ctx, account, next)
}

func (a *Accounts) Holder(ctx context.Context) (Holder, error) {
	account, err := a.account(ctx)
	return Holder{Username: account.Username, HasPassword: account.HasPassword()}, err
}

func (a *Accounts) ResetPassword(ctx context.Context, username, next string) error {
	if err := checkPassword(next); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	account, err := a.account(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(username) != account.Username {
		return fmt.Errorf("%w: the account is not called %q", ErrRefused, username)
	}
	_, err = a.replace(ctx, account, next)
	return err
}

func (a *Accounts) replace(ctx context.Context, account domain.Account, next string) (Pass, error) {
	hash, err := hashPassword(next)
	if err != nil {
		return "", err
	}
	stamp := rand.Text()
	replaced, err := a.store.ReplacePassword(ctx, account.Stamp, hash, stamp)
	if err != nil {
		return "", fmt.Errorf("auth: %w", err)
	}
	if !replaced {
		return "", ErrRefused
	}
	return Pass(stamp), nil
}

func (a *Accounts) account(ctx context.Context) (domain.Account, error) {
	account, found, err := a.store.Account(ctx)
	switch {
	case err != nil:
		return domain.Account{}, fmt.Errorf("auth: %w", err)
	case !found:
		return domain.Account{}, ErrNoAccount
	}
	return account, nil
}

func matches(password string, account domain.Account) (bool, error) {
	if len(password) > maxPasswordBytes {
		return false, nil
	}
	return passwordMatches(password, account.PasswordHash)
}

func (a *Accounts) throttled() error {
	if a.failures.TokensAt(a.now()) < 1 {
		return ErrThrottled
	}
	return nil
}

func (a *Accounts) failed() {
	a.failures.AllowN(a.now(), 1)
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
