package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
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
	Username string
}

type Options struct {
	Now func() time.Time
}

type Accounts struct {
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
	return &Accounts{store: store, now: now, failures: rate.NewLimiter(rate.Every(time.Minute/failuresPerMinute), failuresPerMinute)}
}

func (a *Accounts) Ready(ctx context.Context) (bool, error) {
	_, found, err := a.store.Account(ctx)
	if err != nil {
		return false, fmt.Errorf("auth: %w", err)
	}
	return found, nil
}

func (a *Accounts) Create(ctx context.Context, given Credentials) (Holder, Pass, error) {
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
	return Holder{Username: username}, Pass(stamp), nil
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
	matched, err := matches(given.Password, account)
	if err != nil {
		return Holder{}, "", err
	}
	sameName := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(given.Username)), []byte(account.Username)) == 1
	if !matched || !sameName {
		a.failed()
		return Holder{}, "", ErrRefused
	}
	return Holder{Username: account.Username}, Pass(account.Stamp), nil
}

func (a *Accounts) Check(ctx context.Context, pass Pass) (Holder, error) {
	account, found, err := a.store.Account(ctx)
	if err != nil {
		return Holder{}, fmt.Errorf("auth: %w", err)
	}
	if !found || !sameStamp(pass, account.Stamp) {
		return Holder{}, ErrRefused
	}
	return Holder{Username: account.Username}, nil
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
	if !sameStamp(pass, account.Stamp) {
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
