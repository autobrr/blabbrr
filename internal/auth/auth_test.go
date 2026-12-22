package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

type ended struct {
	mu       guard.Mutex
	sessions []control.EndedSession
	changed  []string
}

func (e *ended) ids() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var ids []string
	for _, session := range e.sessions {
		ids = append(ids, session.User+"/"+session.ID)
	}
	slices.Sort(ids)
	return ids
}

func openControl(t *testing.T) *control.SQLite {
	t.Helper()
	store, err := control.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func openAccounts(t *testing.T) (*Accounts, *control.SQLite, *time.Time) {
	t.Helper()
	store := openControl(t)
	// The control store checks login expiry against the real clock, so the
	// fixed clock starts there and moves only when a test advances it.
	clock := time.Now().UTC().Truncate(time.Second)
	return New(store, Options{Now: func() time.Time { return clock }}), store, &clock
}

func watched(t *testing.T, store control.ControlStore, options Options) (*Accounts, *ended) {
	t.Helper()
	seen := &ended{}
	options.SessionEnded = func(_ context.Context, session control.EndedSession) {
		seen.mu.Lock()
		defer seen.mu.Unlock()
		seen.sessions = append(seen.sessions, session)
	}
	options.PasswordChanged = func(_ context.Context, user string) error {
		seen.mu.Lock()
		defer seen.mu.Unlock()
		seen.changed = append(seen.changed, user)
		return nil
	}
	return New(store, options), seen
}

var owner = Credentials{Username: "silt", Password: "correct horse"}

func startPassword(t *testing.T, accounts *Accounts, holder Holder, pass Pass) string {
	t.Helper()
	token := rand.Text()
	if err := accounts.StartSession(t.Context(), token, holder.UserID, pass, []byte("password sign-in"), accounts.SessionDeadline(false)); err != nil {
		t.Fatal(err)
	}
	return token
}

func startLasting(t *testing.T, accounts *Accounts, holder Holder, pass Pass) string {
	t.Helper()
	token := rand.Text()
	if err := accounts.StartSession(t.Context(), token, holder.UserID, pass, []byte("password sign-in"), accounts.SessionDeadline(true)); err != nil {
		t.Fatal(err)
	}
	return token
}

func resumePassword(t *testing.T, accounts *Accounts, holder Holder, pass Pass) (Session, error) {
	t.Helper()
	return accounts.Resume(t.Context(), startPassword(t, accounts, holder, pass), pass)
}

func TestTheFirstAccountSignsInAndSetupCannotMakeASecondOne(t *testing.T) {
	accounts, _, _ := openAccounts(t)
	ctx := t.Context()
	if ready, err := accounts.Ready(ctx); err != nil || ready {
		t.Fatalf("a new database says ready=%v err=%v, want no account yet", ready, err)
	}
	if _, _, err := accounts.SignIn(ctx, owner); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("signing in before the account exists gave %v, want ErrNoAccount", err)
	}
	holder, created, err := accounts.Create(ctx, Credentials{Username: "  silt ", Password: owner.Password})
	if err != nil || holder.Username != "silt" || holder.Role != control.Admin || holder.UserID == "" {
		t.Fatalf("creating the account gave %+v %v, want the admin silt with the spaces trimmed", holder, err)
	}
	if _, _, err := accounts.Create(ctx, Credentials{Username: "intruder", Password: "another password"}); !errors.Is(err, ErrSetUp) {
		t.Fatalf("a second account through setup gave %v, want ErrSetUp", err)
	}
	signedInAs, signedIn, err := accounts.SignIn(ctx, owner)
	if err != nil || signedIn != created || signedInAs != holder {
		t.Fatalf("signing in gave %+v %q %v, want the holder and pass that creating it gave", signedInAs, signedIn, err)
	}
	if session, err := resumePassword(t, accounts, holder, signedIn); err != nil || session.Username != "silt" || session.UserID != holder.UserID {
		t.Fatalf("checking the pass gave %+v %v", session, err)
	}
	for _, wrong := range []Credentials{
		{Username: "silt", Password: "correct horsf"},
		{Username: "Silt", Password: owner.Password},
		{Username: "", Password: owner.Password},
		{Username: "nobody", Password: owner.Password},
		{Username: "silt", Password: strings.Repeat("x", maxPasswordBytes+1)},
	} {
		forgive(accounts)
		if _, _, err := accounts.SignIn(ctx, wrong); !errors.Is(err, ErrRefused) {
			t.Errorf("signing in as %q with a %d byte password gave %v, want ErrRefused", wrong.Username, len(wrong.Password), err)
		}
	}
	forgive(accounts)
	for _, pass := range []Pass{"", "not the stamp", signedIn + "x"} {
		if _, err := accounts.Resume(ctx, rand.Text(), pass); !errors.Is(err, ErrRefused) {
			t.Errorf("checking the pass %q gave %v, want ErrRefused", pass, err)
		}
	}
}

// forgive clears the failed attempts, so a test can try many wrong ones.
func forgive(accounts *Accounts) {
	accounts.failures = newThrottle()
}

func TestOnlyOneOfManyAccountsMadeAtOnceIsKept(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	const callers = 8
	start := make(chan struct{})
	made := make([]string, callers)
	var group sync.WaitGroup
	for caller := range callers {
		group.Go(func() {
			<-start
			name := "caller" + string(rune('a'+caller))
			if _, _, err := accounts.Create(ctx, Credentials{Username: name, Password: owner.Password}); err == nil {
				made[caller] = name
			} else if !errors.Is(err, ErrSetUp) {
				t.Errorf("%s gave %v, want success or ErrSetUp", name, err)
			}
		})
	}
	close(start)
	group.Wait()
	winners := slices.DeleteFunc(made, func(name string) bool { return name == "" })
	users, err := store.Users(ctx)
	if err != nil || len(winners) != 1 || len(users) != 1 || users[0].Username != winners[0] {
		t.Fatalf("%d callers won %v and the store kept %+v (err %v), want one winner that the store kept", callers, winners, users, err)
	}
}

func TestUsersSignInToTheirOwnAccountAndSessions(t *testing.T) {
	store := openControl(t)
	accounts, seen := watched(t, store, Options{})
	ctx := t.Context()
	admin, err := accounts.AddUser(ctx, owner, control.Member)
	if err != nil || admin.Role != control.Admin {
		t.Fatalf("the first user is %+v %v, want an admin whatever the role asked for", admin, err)
	}
	ivy, err := accounts.AddUser(ctx, Credentials{Username: "ivy", Password: "ivy's password"}, control.Member)
	if err != nil || ivy.Role != control.Member || ivy.UserID == admin.UserID {
		t.Fatalf("the second user is %+v %v", ivy, err)
	}
	if _, err := accounts.AddUser(ctx, Credentials{Username: "ivy", Password: "another password"}, control.Member); !errors.Is(err, ErrUserExists) {
		t.Fatalf("a second ivy gave %v, want ErrUserExists", err)
	}
	if mode, err := accounts.SignInMode(ctx); err != nil || mode != PasswordOnly {
		t.Fatalf("with two password users the mode is %q %v", mode, err)
	}

	_, siltPass, err := accounts.SignIn(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	signedIvy, ivyPass, err := accounts.SignIn(ctx, Credentials{Username: "ivy", Password: "ivy's password"})
	if err != nil || signedIvy.UserID != ivy.UserID {
		t.Fatalf("ivy signed in as %+v %v", signedIvy, err)
	}
	if _, _, err := accounts.SignIn(ctx, Credentials{Username: "ivy", Password: owner.Password}); !errors.Is(err, ErrRefused) {
		t.Fatalf("ivy with silt's password gave %v, want ErrRefused", err)
	}
	if err := accounts.StartSession(ctx, rand.Text(), ivy.UserID, siltPass, []byte("crossed"), accounts.SessionDeadline(false)); !errors.Is(err, ErrRefused) {
		t.Fatalf("a session for ivy with silt's pass gave %v, want ErrRefused", err)
	}
	siltSession, err := resumePassword(t, accounts, admin, siltPass)
	if err != nil {
		t.Fatal(err)
	}
	ivySession, err := resumePassword(t, accounts, ivy, ivyPass)
	if err != nil || ivySession.UserID != ivy.UserID {
		t.Fatalf("ivy's session is %+v %v", ivySession, err)
	}
	if mine, err := accounts.SessionOf(ctx, ivy.UserID, ivySession.SessionID); err != nil || !mine {
		t.Fatalf("ivy's session is not hers: %v %v", mine, err)
	}
	if mine, err := accounts.SessionOf(ctx, ivy.UserID, siltSession.SessionID); err != nil || mine {
		t.Fatalf("silt's session counts as ivy's: %v %v", mine, err)
	}

	if err := accounts.SetDisabled(ctx, "ivy", true); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.CheckSession(ctx, ivySession.SessionID); !errors.Is(err, ErrRefused) {
		t.Fatalf("a disabled user's session gave %v, want ErrRefused", err)
	}
	if _, _, err := accounts.SignIn(ctx, Credentials{Username: "ivy", Password: "ivy's password"}); !errors.Is(err, ErrRefused) {
		t.Fatalf("a disabled user signing in gave %v, want ErrRefused", err)
	}
	if _, err := accounts.CheckSession(ctx, siltSession.SessionID); err != nil {
		t.Fatalf("disabling ivy ended silt's session: %v", err)
	}
	if got := seen.ids(); !slices.Equal(got, []string{ivy.UserID + "/" + ivySession.SessionID}) {
		t.Fatalf("disabling ivy ended %v, want only her session", got)
	}
	if err := accounts.SetDisabled(ctx, "ivy", false); err != nil {
		t.Fatal(err)
	}
	deleted, err := accounts.DeleteUser(ctx, "silt")
	if err != nil || deleted.ID != admin.UserID {
		t.Fatalf("deleting silt gave %+v %v", deleted, err)
	}
	if _, err := accounts.CheckSession(ctx, siltSession.SessionID); !errors.Is(err, ErrRefused) {
		t.Fatalf("a deleted user's session gave %v, want ErrRefused", err)
	}
	if got := seen.ids(); len(got) != 2 || !slices.Contains(got, admin.UserID+"/"+siltSession.SessionID) {
		t.Fatalf("deleting silt ended %v, want his session too", got)
	}
	if _, err := accounts.DeleteUser(ctx, "silt"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("deleting silt again gave %v, want ErrNoUser", err)
	}
}

func TestFailedSignInsSlowDownEvenTheRightPassword(t *testing.T) {
	accounts, _, clock := openAccounts(t)
	ctx := t.Context()
	holder, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for range failuresPerMinute {
		if _, _, err := accounts.SignIn(ctx, Credentials{Username: "silt", Password: "guess guess"}); !errors.Is(err, ErrRefused) {
			t.Fatalf("a wrong guess gave %v, want ErrRefused", err)
		}
	}
	if _, _, err := accounts.SignIn(ctx, owner); !errors.Is(err, ErrThrottled) {
		t.Fatalf("the right password after %d wrong guesses gave %v, want ErrThrottled", failuresPerMinute, err)
	}
	if _, err := accounts.ChangePassword(ctx, Session{Holder: holder}, pass, owner.Password, "a new password"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("changing the password while slowed down gave %v, want ErrThrottled", err)
	}
	*clock = clock.Add(time.Minute / failuresPerMinute)
	if _, _, err := accounts.SignIn(ctx, owner); err != nil {
		t.Fatalf("the right password a moment later gave %v", err)
	}
	for range failuresPerMinute * 3 {
		if _, _, err := accounts.SignIn(ctx, owner); err != nil {
			t.Fatalf("signing in with the right password again and again gave %v, want no slowdown", err)
		}
	}
}

func TestChangingThePasswordEndsEveryOtherSignIn(t *testing.T) {
	store := openControl(t)
	accounts, seen := watched(t, store, Options{})
	ctx := t.Context()
	holder, here, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	session, err := resumePassword(t, accounts, holder, here)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ChangePassword(ctx, session, here, "not my password", "a new password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("a wrong current password gave %v, want ErrWrongPassword", err)
	}
	if _, err := accounts.ChangePassword(ctx, session, here, owner.Password, "short"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a short new password gave %v, want ErrInvalid", err)
	}
	if _, err := accounts.ChangePassword(ctx, session, "a pass from before", owner.Password, "a new password"); !errors.Is(err, ErrRefused) {
		t.Fatalf("a stale pass gave %v, want ErrRefused", err)
	}
	other, err := resumePassword(t, accounts, holder, here)
	if err != nil {
		t.Fatalf("the pass stopped working after the refused changes: %v", err)
	}
	renewed, err := accounts.ChangePassword(ctx, session, here, owner.Password, "a new password")
	if err != nil || renewed == here {
		t.Fatalf("changing the password gave %q %v, want a new pass", renewed, err)
	}
	if got := seen.ids(); !slices.Equal(got, []string{holder.UserID + "/" + other.SessionID}) {
		t.Fatalf("the change ended %v, want only the other device, leaving this one to renew", got)
	}
	// A notification or event check on this device while it renews must not
	// end it, or its devices would go before they move to the new token.
	if _, err := accounts.CheckSession(ctx, session.SessionID); err != nil {
		t.Fatalf("checking the renewing session gave %v", err)
	}
	if got := seen.ids(); len(got) != 1 {
		t.Fatalf("the check ended %v", got)
	}
	if !slices.Equal(seen.changed, []string{holder.UserID}) {
		t.Fatalf("the change reported %v, want the user", seen.changed)
	}
	if _, err := accounts.CheckSession(ctx, other.SessionID); !errors.Is(err, ErrRefused) {
		t.Fatalf("the other device gave %v after the change, want ErrRefused", err)
	}
	current, err := resumePassword(t, accounts, holder, renewed)
	if err != nil {
		t.Fatalf("the new pass gave %v", err)
	}
	if _, _, err := accounts.SignIn(ctx, owner); !errors.Is(err, ErrRefused) {
		t.Fatalf("the old password gave %v, want ErrRefused", err)
	}
	if _, _, err := accounts.SignIn(ctx, Credentials{Username: "silt", Password: "a new password"}); err != nil {
		t.Fatalf("the new password gave %v", err)
	}
	if _, err := accounts.ResetPassword(ctx, "someone", "a third password"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("resetting another name gave %v, want ErrNoUser", err)
	}
	if _, err := accounts.ResetPassword(ctx, "silt", "a third password"); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.CheckSession(ctx, current.SessionID); !errors.Is(err, ErrRefused) {
		t.Fatalf("a pass from before a reset gave %v, want ErrRefused", err)
	}
}

func TestALastingSignInOutlivesTheThirtyDaysOfABrowser(t *testing.T) {
	accounts, _, clock := openAccounts(t)
	ctx := t.Context()
	start := *clock
	holder, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	browser, phone := startPassword(t, accounts, holder, pass), startLasting(t, accounts, holder, pass)
	for _, at := range []struct {
		days    int
		browser error
	}{{0, nil}, {29, nil}, {31, ErrRefused}, {365, ErrRefused}, {10 * 365, ErrRefused}} {
		*clock = start.AddDate(0, 0, at.days)
		if err := accounts.EndIneligible(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := accounts.Resume(ctx, browser, pass); !errors.Is(err, at.browser) {
			t.Errorf("after %d days the browser gave %v, want %v", at.days, err, at.browser)
		}
		if _, err := accounts.Resume(ctx, phone, pass); err != nil {
			t.Errorf("after %d days the phone gave %v, want it signed in", at.days, err)
		}
	}
}

func TestALastingSignInEndsWithItsAccess(t *testing.T) {
	const issuer = "https://login.example.test"
	identity := domain.SignInIdentity{Issuer: issuer, Subject: "Ada", VerifiedEmail: "ada@example.test"}
	policy := func(subject string) OIDCPolicy {
		t.Helper()
		policy, err := NewOIDCPolicy(issuer, subject, "")
		if err != nil {
			t.Fatal(err)
		}
		return policy
	}
	type lost struct {
		*Accounts
		token, other string
		pass         Pass
	}
	for _, method := range []domain.SignInMethod{domain.Password, domain.OIDC} {
		for name, end := range map[string]func(*testing.T, lost) error{
			"sign-out": func(t *testing.T, a lost) error { return a.RevokeSession(t.Context(), SessionID(a.token)) },
			"a password change on another device": func(t *testing.T, a lost) error {
				other, err := a.Resume(t.Context(), a.other, a.pass)
				if err != nil {
					return err
				}
				_, err = a.ChangePassword(t.Context(), other, a.pass, owner.Password, "a new password")
				return err
			},
			"a password reset": func(t *testing.T, a lost) error {
				_, err := a.ResetPassword(t.Context(), owner.Username, "a new password")
				return err
			},
			"a disabled account": func(t *testing.T, a lost) error { return a.SetDisabled(t.Context(), owner.Username, true) },
			"an account that was disabled for a while": func(t *testing.T, a lost) error {
				return errors.Join(a.SetDisabled(t.Context(), owner.Username, true), a.SetDisabled(t.Context(), owner.Username, false))
			},
			"a deleted account": func(t *testing.T, a lost) error {
				_, err := a.DeleteUser(t.Context(), owner.Username)
				return err
			},
			"a method that is no longer allowed": func(_ *testing.T, a lost) error {
				a.options.DisableBuiltInLogin, a.options.OIDC = true, policy("someone else")
				return nil
			},
		} {
			t.Run(string(method)+" and "+name, func(t *testing.T) {
				ctx := t.Context()
				accounts, store, clock := openAccounts(t)
				holder, pass, err := accounts.Create(ctx, owner)
				if err != nil {
					t.Fatal(err)
				}
				accounts.options.OIDC = policy("")
				a := lost{Accounts: accounts, pass: pass, other: startLasting(t, accounts, holder, pass)}
				if method == domain.OIDC {
					a.token = rand.Text()
					err := errors.Join(
						store.LinkIdentity(ctx, control.Identity{Issuer: issuer, Subject: identity.Subject, User: holder.UserID}),
						accounts.StartOIDCSession(ctx, a.token, holder.UserID, pass, identity, []byte("device"), accounts.SessionDeadline(true)),
					)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					a.token = startLasting(t, accounts, holder, pass)
				}
				*clock = clock.AddDate(1, 0, 0)
				if mine, err := accounts.SessionOf(ctx, holder.UserID, SessionID(a.token)); err != nil || !mine {
					t.Fatalf("a year in, the lost device is signed in: %v %v, want true", mine, err)
				}
				if err := end(t, a); err != nil {
					t.Fatal(err)
				}
				if mine, err := accounts.SessionOf(ctx, holder.UserID, SessionID(a.token)); err != nil || mine {
					t.Fatalf("after %s an alert to the lost device is allowed: %v %v, want false", name, mine, err)
				}
				if _, err := accounts.Resume(ctx, a.token, pass); !errors.Is(err, ErrRefused) {
					t.Fatalf("after %s the lost device gave %v, want ErrRefused", name, err)
				}
			})
		}
	}
}

func TestALastingSignInEndsAsSoonAsThePasswordIsReplaced(t *testing.T) {
	for name, check := range map[string]func(*Accounts, string, Pass) error{
		"opening the app": func(a *Accounts, token string, pass Pass) error {
			_, err := a.Resume(t.Context(), token, pass)
			return err
		},
		"an alert": func(a *Accounts, token string, _ Pass) error {
			_, err := a.CheckSession(t.Context(), SessionID(token))
			return err
		},
	} {
		accounts, store, _ := openAccounts(t)
		holder, pass, err := accounts.Create(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		token := startLasting(t, accounts, holder, pass)
		change := control.PasswordChange{User: holder.UserID, From: string(pass), Hash: "hash", Stamp: "later"}
		if replaced, err := store.ReplacePassword(t.Context(), change); err != nil || !replaced {
			t.Fatalf("replacing the password gave %v %v", replaced, err)
		}
		if err := check(accounts, token, pass); !errors.Is(err, ErrRefused) {
			t.Errorf("%s gave %v, want ErrRefused", name, err)
		}
	}
}

func TestASignInInFlightDoesNotOutliveALossOfAccess(t *testing.T) {
	for name, lose := range map[string]func(*Accounts) error{
		"a password reset": func(a *Accounts) error {
			_, err := a.ResetPassword(t.Context(), owner.Username, "a new password")
			return err
		},
		"a disabled account": func(a *Accounts) error { return a.SetDisabled(t.Context(), owner.Username, true) },
	} {
		accounts, _, _ := openAccounts(t)
		if _, _, err := accounts.Create(t.Context(), owner); err != nil {
			t.Fatal(err)
		}
		holder, pass, err := accounts.SignIn(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		if err := lose(accounts); err != nil {
			t.Fatal(err)
		}
		err = accounts.StartSession(t.Context(), "late", holder.UserID, pass, []byte("device"), accounts.SessionDeadline(true))
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s before the sign-in was saved gave %v, want ErrRefused", name, err)
		}
		if err := accounts.SetDisabled(t.Context(), owner.Username, false); err != nil {
			t.Fatal(err)
		}
		if _, err := accounts.CheckSession(t.Context(), SessionID("late")); !errors.Is(err, ErrRefused) {
			t.Errorf("after %s the late sign-in gave %v, want ErrRefused", name, err)
		}
	}
}

func TestASignOutStopsThePasswordChangeOfThatDevice(t *testing.T) {
	accounts, _, _ := openAccounts(t)
	ctx := t.Context()
	holder, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	session, err := accounts.Resume(ctx, startLasting(t, accounts, holder, pass), pass)
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.RevokeSession(ctx, session.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ChangePassword(ctx, session, pass, owner.Password, "a new password"); !errors.Is(err, ErrRefused) {
		t.Fatalf("a password change that was under way gave %v, want ErrRefused", err)
	}
	if _, _, err := accounts.SignIn(ctx, owner); err != nil {
		t.Fatalf("the old password gave %v, want it kept", err)
	}
}

func TestAnAccountNeedsAUsableNameAndALongEnoughPassword(t *testing.T) {
	accounts, _, _ := openAccounts(t)
	for _, bad := range []Credentials{
		{Username: "", Password: owner.Password},
		{Username: "   ", Password: owner.Password},
		{Username: "so\x00up", Password: owner.Password},
		{Username: strings.Repeat("ø", maxUsernameLength+1), Password: owner.Password},
		{Username: "silt", Password: "seven77"},
		{Username: "silt", Password: strings.Repeat("x", maxPasswordBytes+1)},
	} {
		if _, _, err := accounts.Create(t.Context(), bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("creating %q with a %d byte password gave %v, want ErrInvalid", bad.Username, len(bad.Password), err)
		}
		if _, err := accounts.AddUser(t.Context(), bad, control.Member); !errors.Is(err, ErrInvalid) {
			t.Errorf("adding %q with a %d byte password gave %v, want ErrInvalid", bad.Username, len(bad.Password), err)
		}
	}
	eightCharacters := "åäö€😀ok!"
	if _, _, err := accounts.Create(t.Context(), Credentials{Username: strings.Repeat("ø", maxUsernameLength), Password: eightCharacters}); err != nil {
		t.Fatalf("a name of %d letters and a password of 8 characters gave %v", maxUsernameLength, err)
	}
}

func TestAStoredHashIsReadOnlyWhenItsCostIsSane(t *testing.T) {
	hasher := newHasher(nil, 1)
	stored := func(hash string) func() (string, error) { return func() (string, error) { return hash, nil } }
	encoded, err := hasher.hash(t.Context(), owner.Password)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("the hash %q is not in the argon2id format that qui writes", encoded)
	}
	if matched, err := hasher.matches(t.Context(), owner.Password, stored(encoded)); err != nil || !matched {
		t.Fatalf("the right password gave %v %v", matched, err)
	}
	if matched, err := hasher.matches(t.Context(), "correct horsf", stored(encoded)); err != nil || matched {
		t.Fatalf("a wrong password gave %v %v", matched, err)
	}
	parts := strings.Split(encoded, "$")
	for name, broken := range map[string]string{
		"bcrypt":        "$2a$10$abcdefghijklmnopqrstuuJ8m5Bq1N4Nf5q3o0Gx1y0u0o5b9w7a",
		"argon2i":       strings.Replace(encoded, "argon2id", "argon2i", 1),
		"huge memory":   strings.Replace(encoded, "m=65536", "m=4294967295", 1),
		"no passes":     strings.Replace(encoded, "t=3", "t=0", 1),
		"short salt":    strings.Join([]string{"", parts[1], parts[2], parts[3], "c2FsdA", parts[5]}, "$"),
		"missing parts": strings.Join(parts[:5], "$"),
	} {
		if _, err := hasher.matches(t.Context(), owner.Password, stored(broken)); !errors.Is(err, errBadHash) {
			t.Errorf("a %s hash gave %v, want errBadHash", name, err)
		}
	}
}

func TestConcurrentRequestsKeepOneSessionAndCannotRestoreItAfterRevocation(t *testing.T) {
	store := openControl(t)
	accounts, seen := watched(t, store, Options{})
	ctx := t.Context()
	holder, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	token := startPassword(t, accounts, holder, pass)
	var sessions [8]Session
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range sessions {
		group.Go(func() {
			<-start
			session, err := accounts.Resume(ctx, token, pass)
			if err != nil {
				t.Error(err)
			}
			sessions[i] = session
		})
	}
	close(start)
	group.Wait()
	for _, session := range sessions {
		if session.SessionID == "" || session.SessionID == token || session != sessions[0] {
			t.Fatal("concurrent requests did not share one session with an ID separate from the cookie")
		}
	}
	if _, err := accounts.Resume(ctx, token, "wrong stamp"); !errors.Is(err, ErrRefused) {
		t.Fatalf("existing session accepted a different password stamp: %v", err)
	}
	id := sessions[0].SessionID
	if err := accounts.RevokeSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := seen.ids(); !slices.Equal(got, []string{holder.UserID + "/" + id}) {
		t.Fatalf("revoking reported %v, want the session so its push devices go", got)
	}
	if _, found, err := store.Logins().FindCtx(ctx, token); err != nil || found {
		t.Fatalf("revoked session still in the login store: found=%v err=%v", found, err)
	}
	if _, err := accounts.Resume(ctx, token, pass); !errors.Is(err, ErrRefused) {
		t.Fatalf("resuming after revocation gave %v", err)
	}
	if _, err := accounts.CheckSession(ctx, id); !errors.Is(err, ErrRefused) {
		t.Fatalf("checking after revocation gave %v", err)
	}
	if err := accounts.RevokeSession(ctx, id); err != nil || len(seen.ids()) != 1 {
		t.Fatalf("revoking twice gave %v and reported %v", err, seen.ids())
	}
}

func TestStartingASessionStoresTheLoginAndItsIdentityTogether(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	holder, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	token := rand.Text()
	deadline := accounts.SessionDeadline(false)
	for name, start := range map[string]func() error{
		"no pass":    func() error { return accounts.StartSession(ctx, token, holder.UserID, "", []byte("empty"), deadline) },
		"no user":    func() error { return accounts.StartSession(ctx, token, "", pass, []byte("empty"), deadline) },
		"wrong user": func() error { return accounts.StartSession(ctx, token, "someone", pass, []byte("empty"), deadline) },
	} {
		if err := start(); !errors.Is(err, ErrRefused) {
			t.Fatalf("starting a session with %s gave %v", name, err)
		}
	}
	if _, found, err := store.Logins().FindCtx(ctx, token); err != nil || found {
		t.Fatalf("refused login persisted: found=%v err=%v", found, err)
	}
	if err := accounts.StartSession(ctx, token, holder.UserID, pass, []byte("device"), deadline); err != nil {
		t.Fatal(err)
	}
	if data, found, err := store.Logins().FindCtx(ctx, token); err != nil || !found || string(data) != "device" {
		t.Fatalf("the login store has %q %v %v", data, found, err)
	}
	if _, err := accounts.CheckSession(ctx, SessionID(token)); err != nil {
		t.Fatalf("checking the session before its first request: %v", err)
	}
	if err := accounts.RevokeSession(ctx, SessionID(token)); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.Resume(ctx, token, pass); !errors.Is(err, ErrRefused) {
		t.Fatalf("session revoked before its first request gave %v", err)
	}
}

func TestProviderIdentitiesLinkToTheirOwnUsers(t *testing.T) {
	const issuer = "https://login.example.test"
	ada := domain.SignInIdentity{Issuer: issuer, Subject: "Ada", VerifiedEmail: "ada@example.test"}
	bryn := domain.SignInIdentity{Issuer: issuer, Subject: "Bryn", VerifiedEmail: "bryn@example.test"}
	policy := func(t *testing.T, subject, email string) OIDCPolicy {
		t.Helper()
		p, err := NewOIDCPolicy(issuer, subject, email)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("the only user takes every identity until a second user exists", func(t *testing.T) {
		store := openControl(t)
		accounts := New(store, Options{OIDC: policy(t, "", "")})
		ctx := t.Context()
		silt, _, err := accounts.Create(ctx, owner)
		if !errors.Is(err, ErrSetUp) {
			t.Fatalf("setup with OIDC on gave %v, want ErrSetUp", err)
		}
		if _, err := accounts.AddUser(ctx, owner, control.Admin); !errors.Is(err, ErrSetUp) {
			t.Fatalf("adding the first user with OIDC on gave %v, want ErrSetUp so startup creates the owner", err)
		}
		silt, err = New(store, Options{}).AddUser(ctx, owner, control.Admin)
		if err != nil {
			t.Fatal(err)
		}
		holder, pass, err := accounts.SignInOIDC(ctx, ada)
		if err != nil || holder.UserID != silt.UserID {
			t.Fatalf("ada signed in as %+v %v, want the only user", holder, err)
		}
		if shared, _, err := accounts.SignInOIDC(ctx, bryn); err != nil || shared.UserID != silt.UserID {
			t.Fatalf("bryn on a single-user server gave %+v %v, want the only user as before several users", shared, err)
		}
		if _, err := accounts.AddUser(ctx, Credentials{Username: "ivy", Password: "ivy's password"}, control.Member); err != nil {
			t.Fatal(err)
		}
		cade := domain.SignInIdentity{Issuer: issuer, Subject: "Cade"}
		if _, _, err := accounts.SignInOIDC(ctx, cade); !errors.Is(err, ErrRefused) {
			t.Fatalf("an unlinked identity with two users gave %v, want ErrRefused", err)
		}
		if again, _, err := accounts.SignInOIDC(ctx, ada); err != nil || again.UserID != silt.UserID {
			t.Fatalf("ada again gave %+v %v", again, err)
		}
		token := rand.Text()
		if err := accounts.StartOIDCSession(ctx, token, silt.UserID, pass, cade, []byte("device"), accounts.SessionDeadline(false)); !errors.Is(err, ErrRefused) {
			t.Fatalf("a session for an unlinked identity gave %v, want ErrRefused", err)
		}
		if err := accounts.StartOIDCSession(ctx, token, silt.UserID, pass, ada, []byte("device"), accounts.SessionDeadline(false)); err != nil {
			t.Fatal(err)
		}
		session, err := accounts.Resume(ctx, token, pass)
		if err != nil || session.UserID != silt.UserID || session.Method != domain.OIDC {
			t.Fatalf("resume: %+v %v", session, err)
		}
	})

	t.Run("auto provisioning gives each identity a user", func(t *testing.T) {
		store := openControl(t)
		accounts := New(store, Options{OIDC: policy(t, "", ""), OIDCAutoProvision: true})
		ctx := t.Context()
		if err := accounts.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		first, _, err := accounts.SignInOIDC(ctx, ada)
		if err != nil || first.Username != "blabbrr" || first.Role != control.Admin {
			t.Fatalf("ada got %+v %v, want the passwordless owner made at startup", first, err)
		}
		second, _, err := accounts.SignInOIDC(ctx, bryn)
		if err != nil || second.UserID == first.UserID || second.Username != "bryn@example.test" || second.Role != control.Member || second.HasPassword {
			t.Fatalf("bryn got %+v %v, want a new passwordless member named by the verified email", second, err)
		}
		if again, _, err := accounts.SignInOIDC(ctx, bryn); err != nil || again.UserID != second.UserID {
			t.Fatalf("bryn again got %+v %v", again, err)
		}
		users, err := store.Users(ctx)
		if err != nil || len(users) != 2 {
			t.Fatalf("the server has %+v %v, want the startup owner and bryn", users, err)
		}
	})

	t.Run("a pinned policy signs in to the owner", func(t *testing.T) {
		store := openControl(t)
		accounts := New(store, Options{OIDC: policy(t, "", "ADA@example.test")})
		ctx := t.Context()
		if err := accounts.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := accounts.AddUser(ctx, Credentials{Username: "ivy", Password: "ivy's password"}, control.Member); err != nil {
			t.Fatal(err)
		}
		holder, _, err := accounts.SignInOIDC(ctx, ada)
		if err != nil || holder.Username != "blabbrr" || holder.Role != control.Admin {
			t.Fatalf("ada signed in as %+v %v, want the owner made at startup", holder, err)
		}
		if _, _, err := accounts.SignInOIDC(ctx, bryn); !errors.Is(err, ErrRefused) {
			t.Fatalf("bryn outside the policy gave %v", err)
		}
		if _, _, err := accounts.SignInOIDC(ctx, domain.SignInIdentity{Issuer: "https://other.example.test", Subject: "Ada", VerifiedEmail: "ada@example.test"}); !errors.Is(err, ErrRefused) {
			t.Fatalf("wrong issuer: %v", err)
		}
	})

	t.Run("a pinned policy signs in to no member while no admin is left", func(t *testing.T) {
		store := openControl(t)
		accounts := New(store, Options{OIDC: policy(t, "Ada", "")})
		ctx := t.Context()
		if err := accounts.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"ivy", "cade"} {
			if _, err := accounts.AddUser(ctx, Credentials{Username: name, Password: name + "'s password"}, control.Member); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := accounts.DeleteUser(ctx, "blabbrr"); err != nil {
			t.Fatal(err)
		}
		if holder, _, err := accounts.SignInOIDC(ctx, ada); !errors.Is(err, ErrRefused) {
			t.Fatalf("ada without an admin signed in as %+v %v, want ErrRefused", holder, err)
		}
		if linked, err := store.IdentityUser(ctx, ada.Issuer, ada.Subject); !errors.Is(err, control.ErrNotFound) {
			t.Fatalf("the refused sign-in linked ada to %q %v", linked, err)
		}
		if err := accounts.SetRole(ctx, "cade", control.Admin); err != nil {
			t.Fatal(err)
		}
		if holder, _, err := accounts.SignInOIDC(ctx, ada); err != nil || holder.Username != "cade" {
			t.Fatalf("ada after an admin was restored signed in as %+v %v, want cade", holder, err)
		}
	})
}

// racingStore lets another process act right after a password changes.
type racingStore struct {
	*control.SQLite
	changed func(control.PasswordChange)
}

func (s racingStore) ReplacePassword(ctx context.Context, change control.PasswordChange) (bool, error) {
	replaced, err := s.SQLite.ReplacePassword(ctx, change)
	if replaced && err == nil {
		s.changed(change)
	}
	return replaced, err
}

func TestAResetKeepsASignInMadeWithTheNewPassword(t *testing.T) {
	ctx := t.Context()
	store := openControl(t)
	server := New(store, Options{})
	holder, pass, err := server.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	stale := startPassword(t, server, holder, pass)
	const next = "a password from the command line"
	var fresh string
	var freshPass Pass
	cli := New(racingStore{SQLite: store, changed: func(control.PasswordChange) {
		_, signedIn, err := server.SignIn(ctx, Credentials{Username: owner.Username, Password: next})
		if err != nil {
			t.Error(err)
			return
		}
		fresh, freshPass = startPassword(t, server, holder, signedIn), signedIn
	}}, Options{})
	if _, err := cli.ResetPassword(ctx, owner.Username, next); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Resume(ctx, fresh, freshPass); err != nil {
		t.Fatalf("the reset ended the sign-in made with the new password: %v", err)
	}
	if _, err := server.Resume(ctx, stale, pass); !errors.Is(err, ErrRefused) {
		t.Fatalf("the sign-in from before the reset gave %v, want ErrRefused", err)
	}
}

func TestARevocationThatFailsStaysPendingUntilItSucceeds(t *testing.T) {
	ctx := t.Context()
	store := openControl(t)
	broken := errors.New("the tenant database is full")
	var failing atomic.Bool
	failing.Store(true)
	var revoked atomic.Int32
	accounts := New(store, Options{PasswordChanged: func(context.Context, string) error {
		if failing.Load() {
			return broken
		}
		revoked.Add(1)
		return nil
	}})
	holder, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	session, err := resumePassword(t, accounts, holder, pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ChangePassword(ctx, session, pass, owner.Password, "a new password"); err != nil {
		t.Fatalf("a failed revocation failed the password change: %v", err)
	}
	if blocked, err := accounts.FeedsBlocked(ctx, holder.UserID); !blocked || !errors.Is(err, broken) {
		t.Fatalf("autobrr after a failed revocation: blocked=%v %v, want blocked", blocked, err)
	}
	if _, err := accounts.ResetPassword(ctx, owner.Username, "a third password"); !errors.Is(err, broken) {
		t.Fatalf("a reset whose revocation failed gave %v, want the failure reported", err)
	}
	failing.Store(false)
	if blocked, err := accounts.FeedsBlocked(ctx, holder.UserID); blocked || err != nil {
		t.Fatalf("autobrr after the revocation went through: blocked=%v %v", blocked, err)
	}
	if pending, err := store.PendingRevocations(ctx); err != nil || len(pending) != 0 || revoked.Load() != 1 {
		t.Fatalf("after the retry %+v %v are pending and %d revocations ran, want none and one", pending, err, revoked.Load())
	}
	failing.Store(true)
	if _, err := accounts.ResetPassword(ctx, owner.Username, "a fourth password"); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	failing.Store(false)
	if err := accounts.FinishRevocations(ctx); err != nil {
		t.Fatal(err)
	}
	if blocked, err := accounts.FeedsBlocked(ctx, holder.UserID); blocked || err != nil || revoked.Load() != 2 {
		t.Fatalf("startup left autobrr blocked=%v %v after %d revocations", blocked, err, revoked.Load())
	}
}

func TestStartupEndsIdleSessionsThatLoseAccess(t *testing.T) {
	store := openControl(t)
	clock := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	now := &clock
	ctx := t.Context()
	const issuer = "https://login.example.test"
	var reported []control.EndedSession
	start := func(issuer, email string, disable bool) *Accounts {
		t.Helper()
		policy, err := NewOIDCPolicy(issuer, "", email)
		if err != nil {
			t.Fatal(err)
		}
		a := New(store, Options{OIDC: policy, DisableBuiltInLogin: disable, Now: func() time.Time { return *now },
			SessionEnded: func(_ context.Context, session control.EndedSession) { reported = append(reported, session) }})
		if err := a.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		return a
	}
	all := start(issuer, "", false)
	holder, err := all.AddUser(ctx, owner, control.Admin)
	if err != nil {
		t.Fatal(err)
	}
	_, pass, err := all.SignIn(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := all.StartSession(ctx, "password", holder.UserID, pass, []byte("device"), all.SessionDeadline(false)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Ada", "Bryn"} {
		id := domain.SignInIdentity{Issuer: issuer, Subject: name, VerifiedEmail: name + "@example.test"}
		if err := store.LinkIdentity(ctx, control.Identity{Issuer: issuer, Subject: name, User: holder.UserID}); err != nil {
			t.Fatal(err)
		}
		if err := all.StartOIDCSession(ctx, name, holder.UserID, pass, id, []byte("device"), all.SessionDeadline(false)); err != nil {
			t.Fatal(err)
		}
	}
	limited := start(issuer, "ada@example.test", true)
	if _, _, err := limited.SignIn(ctx, owner); !errors.Is(err, ErrRefused) {
		t.Fatalf("disabled login: %v", err)
	}
	if _, err := limited.ChangePassword(ctx, Session{Holder: holder}, pass, owner.Password, "new password"); !errors.Is(err, ErrRefused) {
		t.Fatalf("disabled change: %v", err)
	}
	if len(reported) != 2 {
		t.Fatalf("the narrower policy ended %+v, want bryn and the password session", reported)
	}
	all = start(issuer, "", false)
	for _, token := range []string{"Bryn", "password"} {
		if _, err := all.Resume(ctx, token, pass); !errors.Is(err, ErrRefused) {
			t.Errorf("idle %s returned: %v", token, err)
		}
	}
	if _, err := all.CheckSession(ctx, SessionID("Ada")); err != nil {
		t.Fatal(err)
	}
	*now = all.SessionDeadline(false).Add(time.Second)
	if err := all.EndIneligible(ctx); err != nil {
		t.Fatal(err)
	}
	if len(reported) != 3 || reported[2].ID != SessionID("Ada") {
		t.Fatalf("expiry ended %+v, want ada's session reported last", reported)
	}
}

func TestOIDCStartupCreatesOneAccountWithoutAPassword(t *testing.T) {
	local, store, _ := openAccounts(t)
	ctx := t.Context()
	id := domain.SignInIdentity{Issuer: "https://login.example.test", Subject: "Ada"}
	policy, err := NewOIDCPolicy(id.Issuer, "", "")
	if err != nil {
		t.Fatal(err)
	}
	start := func(a *Accounts, want SignInMode) {
		t.Helper()
		if err := a.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		if mode, err := a.SignInMode(ctx); err != nil || mode != want {
			t.Fatalf("got mode %q, %v, want %q", mode, err, want)
		}
	}
	start(local, Setup)
	if err := store.SetMeta(ctx, FirstUserMeta, "upgraded"); err != nil {
		t.Fatal(err)
	}
	oidc := New(store, Options{OIDC: policy})
	start(oidc, OIDCOnly)
	if ready, err := oidc.Ready(ctx); err != nil || !ready {
		t.Fatalf("no account before the first visit: %v", err)
	}
	holder, pass, err := oidc.SignInOIDC(ctx, id)
	if err != nil || holder.HasPassword || holder.Username != "blabbrr" || holder.UserID != "upgraded" {
		t.Fatalf("passwordless sign-in: %+v, %v, want the owner in the tenant kept for the first user", holder, err)
	}
	if err := oidc.StartOIDCSession(ctx, "device", holder.UserID, pass, id, []byte("device"), oidc.SessionDeadline(false)); err != nil {
		t.Fatal(err)
	}
	start(oidc, OIDCOnly)
	session, err := oidc.Resume(ctx, "device", pass)
	if err != nil || session.HasPassword || session.Username != "blabbrr" {
		t.Fatalf("passwordless session after restart: %v, %v", session, err)
	}
	start(local, NoLogin)
	if _, _, err := local.Create(ctx, owner); !errors.Is(err, ErrSetUp) {
		t.Fatalf("setup after provider removal: %v", err)
	}
	if _, _, err := local.SignIn(ctx, owner); !errors.Is(err, ErrRefused) {
		t.Fatalf("password login after provider removal: %v", err)
	}
	start(oidc, OIDCOnly)
	if _, err := oidc.Resume(ctx, "device", pass); !errors.Is(err, ErrRefused) {
		t.Fatalf("provider removal did not end session: %v", err)
	}
}

func TestIRCTokensSignInOneUserAndCanBeRevokedPerDevice(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	silt, err := accounts.AddUser(ctx, owner, control.Admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.AddUser(ctx, Credentials{Username: "ivy", Password: "ivy's password"}, control.Member); err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.IssueIRCToken(ctx, "silt", " "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unnamed token gave %v, want ErrInvalid", err)
	}
	laptop, laptopSecret, err := accounts.IssueIRCToken(ctx, "silt", "laptop weechat")
	if err != nil || laptop.User != silt.UserID || !strings.HasPrefix(laptopSecret, ircTokenPrefix) {
		t.Fatalf("issuing gave %+v %q %v", laptop, laptopSecret, err)
	}
	phone, phoneSecret, err := accounts.IssueIRCToken(ctx, "silt", "phone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.SignInIRC(ctx, "ivy", phoneSecret); !errors.Is(err, ErrRefused) {
		t.Fatalf("the phone token under another name gave %v, want ErrRefused", err)
	}
	forgive(accounts)
	if listed, err := accounts.IRCTokens(ctx, "silt"); err != nil || !slices.ContainsFunc(listed, func(token control.IRCToken) bool {
		return token.ID == phone.ID && token.LastUsed.IsZero()
	}) {
		t.Fatalf("a refused sign-in marked the phone token used: %+v %v", listed, err)
	}
	tokens, err := store.IRCTokens(ctx, silt.UserID)
	if err != nil || len(tokens) != 2 {
		t.Fatalf("silt has %+v %v, want two tokens", tokens, err)
	}
	holder, err := accounts.SignInIRC(ctx, "silt", laptopSecret)
	if err != nil || holder.UserID != silt.UserID {
		t.Fatalf("signing in with the laptop token gave %+v %v", holder, err)
	}
	if listed, err := accounts.IRCTokens(ctx, "silt"); err != nil || !slices.ContainsFunc(listed, func(token control.IRCToken) bool {
		return token.ID == laptop.ID && !token.LastUsed.IsZero()
	}) {
		t.Fatalf("the laptop token was not marked used: %+v %v", listed, err)
	}
	if holder, err := accounts.SignInIRC(ctx, "silt", owner.Password); err != nil || holder.UserID != silt.UserID {
		t.Fatalf("signing in with the password gave %+v %v", holder, err)
	}
	changed := laptopSecret[:len(laptopSecret)-1] + "x"
	if changed == laptopSecret {
		changed = laptopSecret[:len(laptopSecret)-1] + "y"
	}
	for name, attempt := range map[string][2]string{
		"another user":       {"ivy", laptopSecret},
		"another's password": {"silt", "ivy's password"},
		"a changed char":     {"silt", changed},
	} {
		forgive(accounts)
		if _, err := accounts.SignInIRC(ctx, attempt[0], attempt[1]); !errors.Is(err, ErrRefused) {
			t.Errorf("signing in with %s gave %v, want ErrRefused", name, err)
		}
	}
	forgive(accounts)
	if err := accounts.RevokeIRCToken(ctx, "ivy", laptop.ID); !errors.Is(err, ErrNoUser) {
		t.Fatalf("ivy revoking silt's token gave %v", err)
	}
	if err := accounts.RevokeIRCToken(ctx, "silt", laptop.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.SignInIRC(ctx, "silt", laptopSecret); !errors.Is(err, ErrRefused) {
		t.Fatalf("a revoked token gave %v, want ErrRefused", err)
	}
	if _, err := accounts.SignInIRC(ctx, "silt", phoneSecret); err != nil {
		t.Fatalf("revoking the laptop stopped the phone: %v", err)
	}
	if err := accounts.SetDisabled(ctx, "silt", true); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.SignInIRC(ctx, "silt", phoneSecret); !errors.Is(err, ErrRefused) {
		t.Fatalf("a disabled user's token gave %v, want ErrRefused", err)
	}
	forgive(accounts)
	if _, err := accounts.SignInIRC(ctx, "silt", owner.Password); !errors.Is(err, ErrRefused) {
		t.Fatalf("a disabled user's password gave %v, want ErrRefused", err)
	}
}

func TestIRCClientsSignInWithAPasswordOnlyWhereThePolicyAllowsIt(t *testing.T) {
	store := openControl(t)
	accounts := New(store, Options{})
	ctx := t.Context()
	if _, err := accounts.AddUser(ctx, owner, control.Admin); err != nil {
		t.Fatal(err)
	}
	_, token, err := accounts.IssueIRCToken(ctx, "silt", "weechat")
	if err != nil {
		t.Fatal(err)
	}
	locked := New(store, Options{DisableBuiltInLogin: true})
	if _, err := locked.SignInIRC(ctx, "silt", owner.Password); !errors.Is(err, ErrRefused) {
		t.Fatalf("the password signed in with built-in sign-in off: %v", err)
	}
	if _, err := locked.SignInIRC(ctx, "silt", token); err != nil {
		t.Fatalf("an IRC token stopped working with built-in sign-in off: %v", err)
	}
}

func TestAutoProvisioningNeverHandsAMigratedOwnerToTheFirstIdentity(t *testing.T) {
	const issuer = "https://login.example.test"
	ada := domain.SignInIdentity{Issuer: issuer, Subject: "Ada", VerifiedEmail: "ada@example.test"}
	unpinned, err := NewOIDCPolicy(issuer, "", "")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("an owner moved over without surviving sessions", func(t *testing.T) {
		store := openControl(t)
		ctx := t.Context()
		// The single-user migration found a passwordless owner whose
		// sessions had all ended, so it could link no identity.
		moved := control.User{ID: "moved", Username: "blabbrr", PasswordHash: domain.NoLocalPassword, Stamp: "stamp", Role: control.Admin, Created: time.Now().Add(-time.Hour)}
		if err := store.Import(ctx, control.Import{Users: []control.User{moved}, Meta: map[string]string{FirstUserMeta: "moved", control.LegacyTenantMeta: "moved"}}); err != nil {
			t.Fatal(err)
		}
		accounts := New(store, Options{OIDC: unpinned, OIDCAutoProvision: true})
		if err := accounts.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		holder, _, err := accounts.SignInOIDC(ctx, ada)
		if err != nil || holder.UserID == "moved" || holder.Role != control.Member {
			t.Fatalf("ada signed in as %+v %v, want a new member of their own", holder, err)
		}
		// Pinning the owner's identity hands the moved tenant back.
		bryn := domain.SignInIdentity{Issuer: issuer, Subject: "Bryn"}
		pinned, err := NewOIDCPolicy(issuer, "Bryn", "")
		if err != nil {
			t.Fatal(err)
		}
		owner, _, err := New(store, Options{OIDC: pinned, OIDCAutoProvision: true}).SignInOIDC(ctx, bryn)
		if err != nil || owner.UserID != "moved" {
			t.Fatalf("the pinned owner signed in as %+v %v, want the moved tenant", owner, err)
		}
	})

	t.Run("an owner that startup makes after a migration", func(t *testing.T) {
		store := openControl(t)
		ctx := t.Context()
		if err := store.SetMeta(ctx, control.LegacyTenantMeta, "moved"); err != nil {
			t.Fatal(err)
		}
		if err := store.SetMeta(ctx, FirstUserMeta, "moved"); err != nil {
			t.Fatal(err)
		}
		accounts := New(store, Options{OIDC: unpinned, OIDCAutoProvision: true})
		if err := accounts.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		holder, _, err := accounts.SignInOIDC(ctx, ada)
		if err != nil || holder.UserID == "moved" {
			t.Fatalf("ada signed in as %+v %v, want a new user instead of the moved history", holder, err)
		}
	})

	t.Run("the owner of a new installation goes to the first identity only", func(t *testing.T) {
		store := openControl(t)
		ctx := t.Context()
		accounts := New(store, Options{OIDC: unpinned, OIDCAutoProvision: true})
		if err := accounts.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		first, _, err := accounts.SignInOIDC(ctx, ada)
		if err != nil || first.Username != "blabbrr" || first.Role != control.Admin {
			t.Fatalf("ada signed in as %+v %v, want the bootstrap owner", first, err)
		}
		if _, err := store.Meta(ctx, control.BootstrapOwnerMeta); !errors.Is(err, control.ErrNotFound) {
			t.Fatalf("the claimed owner is still open to claims: %v", err)
		}
	})
}

// cancelAfterChange cancels the request once the password change is saved,
// as a client that goes away at the worst moment would.
type cancelAfterChange struct {
	*control.SQLite
	cancel context.CancelFunc
}

func (s cancelAfterChange) ReplacePassword(ctx context.Context, change control.PasswordChange) (bool, error) {
	replaced, err := s.SQLite.ReplacePassword(ctx, change)
	s.cancel()
	return replaced, err
}

func TestACancelledPasswordChangeStillRevokesAutobrr(t *testing.T) {
	store := openControl(t)
	var revoked atomic.Int32
	var cancelled atomic.Bool
	options := Options{PasswordChanged: func(ctx context.Context, _ string) error {
		if ctx.Err() != nil {
			cancelled.Store(true)
			return ctx.Err()
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the revocation runs without a deadline")
		}
		revoked.Add(1)
		return nil
	}}
	holder, pass, err := New(store, options).Create(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	session, err := resumePassword(t, New(store, options), holder, pass)
	if err != nil {
		t.Fatal(err)
	}

	request, cancel := context.WithCancel(t.Context())
	defer cancel()
	accounts := New(cancelAfterChange{SQLite: store, cancel: cancel}, options)
	if _, err := accounts.ChangePassword(request, session, pass, owner.Password, "a new password"); err != nil {
		t.Fatal(err)
	}
	request, cancel = context.WithCancel(t.Context())
	defer cancel()
	accounts = New(cancelAfterChange{SQLite: store, cancel: cancel}, options)
	if _, err := accounts.ResetPassword(request, owner.Username, "a third password"); err != nil {
		t.Fatal(err)
	}
	if cancelled.Load() || revoked.Load() != 2 {
		t.Fatalf("after two cancelled requests %d revocations ran and cancellation reached one: %v", revoked.Load(), cancelled.Load())
	}
	if pending, err := store.PendingRevocations(t.Context()); err != nil || len(pending) != 0 {
		t.Fatalf("the cancelled requests left %+v %v pending", pending, err)
	}
}

func TestFailedSignInsSlowDownOnlyTheUsernameTheyTried(t *testing.T) {
	accounts, _, _ := openAccounts(t)
	ctx := t.Context()
	if _, _, err := accounts.Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	ivy := Credentials{Username: "ivy", Password: "ivy's password"}
	if _, err := accounts.AddUser(ctx, ivy, control.Member); err != nil {
		t.Fatal(err)
	}
	_, ivySecret, err := accounts.IssueIRCToken(ctx, "ivy", "weechat")
	if err != nil {
		t.Fatal(err)
	}
	_, siltSecret, err := accounts.IssueIRCToken(ctx, "silt", "weechat")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"silt", "nobody"} {
		for range failuresPerMinute {
			if _, _, err := accounts.SignIn(ctx, Credentials{Username: name, Password: "guess guess"}); !errors.Is(err, ErrRefused) {
				t.Fatalf("a wrong guess for %s gave %v, want ErrRefused", name, err)
			}
		}
	}
	if _, _, err := accounts.SignIn(ctx, owner); !errors.Is(err, ErrThrottled) {
		t.Fatalf("silt after the guesses gave %v, want ErrThrottled", err)
	}
	if _, _, err := accounts.SignIn(ctx, ivy); err != nil {
		t.Fatalf("guesses against other names slowed down ivy: %v", err)
	}
	for range failuresPerMinute {
		if _, err := accounts.SignInIRC(ctx, "ivy", "blabbrr_irc_wrong"); !errors.Is(err, ErrRefused) {
			t.Fatalf("a wrong IRC token gave %v, want ErrRefused", err)
		}
	}
	if _, err := accounts.SignInIRC(ctx, "ivy", ivySecret); !errors.Is(err, ErrThrottled) {
		t.Fatalf("ivy's IRC token after wrong ones gave %v, want ErrThrottled", err)
	}
	if _, _, err := accounts.SignIn(ctx, ivy); err != nil {
		t.Fatalf("wrong IRC tokens slowed down ivy's web sign-in: %v", err)
	}
	if _, err := accounts.SignInIRC(ctx, "silt", siltSecret); err != nil {
		t.Fatalf("password guesses slowed down silt's IRC token: %v", err)
	}
}

func TestConcurrentGuessesStayWithinTheirBudget(t *testing.T) {
	accounts, _, _ := openAccounts(t)
	ctx := t.Context()
	if _, _, err := accounts.Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	const guesses = 4 * failuresPerMinute
	var refused, throttled atomic.Int32
	var group sync.WaitGroup
	for range guesses {
		group.Go(func() {
			_, _, err := accounts.SignIn(ctx, Credentials{Username: "silt", Password: "guess guess"})
			switch {
			case errors.Is(err, ErrRefused):
				refused.Add(1)
			case errors.Is(err, ErrThrottled):
				throttled.Add(1)
			default:
				t.Errorf("a guess gave %v", err)
			}
		})
	}
	group.Wait()
	if refused.Load() != failuresPerMinute || throttled.Load() != guesses-failuresPerMinute {
		t.Fatalf("%d concurrent guesses were checked %d times and throttled %d times, want %d checks", guesses, refused.Load(), throttled.Load(), failuresPerMinute)
	}
}

func TestTheThrottleForgetsRecoveredNamesFirstAndStaysBounded(t *testing.T) {
	now := time.Now()
	limits := newThrottle()
	limits.max = 3
	fail := func(key string) error {
		attempt, err := limits.begin(key, now)
		if err == nil {
			attempt.end(true)
		}
		return err
	}
	for range failuresPerMinute {
		if err := fail("guessed"); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"a", "b", "c", "d", "e"} {
		attempt, err := limits.begin(key, now)
		if err != nil {
			t.Fatal(err)
		}
		attempt.end(false)
		if len(limits.keys) > limits.max {
			t.Fatalf("the throttle tracks %d names, want at most %d", len(limits.keys), limits.max)
		}
	}
	if err := fail("guessed"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("the guessed name after other names came and went gave %v, want ErrThrottled", err)
	}
}

func TestAUsernameCannotContainASlash(t *testing.T) {
	accounts, _, _ := openAccounts(t)
	ctx := t.Context()
	slashed := Credentials{Username: "alice/work", Password: owner.Password}
	if _, _, err := accounts.Create(ctx, slashed); !errors.Is(err, ErrInvalid) {
		t.Fatalf("setup as %q gave %v, want ErrInvalid", slashed.Username, err)
	}
	if _, err := accounts.AddUser(ctx, slashed, control.Member); !errors.Is(err, ErrInvalid) {
		t.Fatalf("adding %q gave %v, want ErrInvalid", slashed.Username, err)
	}
	store := openControl(t)
	policy, err := NewOIDCPolicy("https://login.example.test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	provisioned := New(store, Options{OIDC: policy, OIDCAutoProvision: true})
	if err := provisioned.ApplyPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provisioned.SignInOIDC(ctx, domain.SignInIdentity{Issuer: "https://login.example.test", Subject: "first"}); err != nil {
		t.Fatal(err)
	}
	holder, _, err := provisioned.SignInOIDC(ctx, domain.SignInIdentity{Issuer: "https://login.example.test", Subject: "users/42"})
	if err != nil || strings.Contains(holder.Username, "/") {
		t.Fatalf("a subject with a slash became %+v %v, want a username without one", holder, err)
	}
}

func TestConnectedIRCClientsLoseAccessWithTheirCredential(t *testing.T) {
	store := openControl(t)
	accounts := New(store, Options{})
	ctx := t.Context()
	if _, err := accounts.AddUser(ctx, owner, control.Admin); err != nil {
		t.Fatal(err)
	}
	_, laptopSecret, err := accounts.IssueIRCToken(ctx, "silt", "laptop")
	if err != nil {
		t.Fatal(err)
	}
	_, phoneSecret, err := accounts.IssueIRCToken(ctx, "silt", "phone")
	if err != nil {
		t.Fatal(err)
	}
	signIn := func(secret string) IRCGrant {
		t.Helper()
		grant, err := accounts.SignInIRC(ctx, "silt", secret)
		if err != nil {
			t.Fatal(err)
		}
		if err := accounts.CheckIRC(ctx, grant); err != nil {
			t.Fatalf("a fresh sign-in failed its check: %v", err)
		}
		return grant
	}
	laptop, phone, password := signIn(laptopSecret), signIn(phoneSecret), signIn(owner.Password)
	if laptop.TokenID == "" || password.TokenID != "" {
		t.Fatalf("the grants name tokens %q and %q", laptop.TokenID, password.TokenID)
	}
	signalled := func(what string, signal <-chan struct{}) {
		t.Helper()
		select {
		case <-signal:
		default:
			t.Fatalf("%s did not signal the IRC connections", what)
		}
	}

	signal := accounts.IRCAccessChanged()
	if err := accounts.RevokeIRCToken(ctx, "silt", laptop.TokenID); err != nil {
		t.Fatal(err)
	}
	signalled("revoking a token", signal)
	if err := accounts.CheckIRC(ctx, laptop); !errors.Is(err, ErrRefused) {
		t.Fatalf("a revoked token passed its check: %v", err)
	}
	if err := accounts.CheckIRC(ctx, phone); err != nil {
		t.Fatalf("revoking the laptop failed the phone: %v", err)
	}

	signal = accounts.IRCAccessChanged()
	if _, err := accounts.ResetPassword(ctx, "silt", "a brand new password"); err != nil {
		t.Fatal(err)
	}
	signalled("a password reset", signal)
	if err := accounts.CheckIRC(ctx, password); !errors.Is(err, ErrRefused) {
		t.Fatalf("the old password passed its check: %v", err)
	}
	if err := accounts.CheckIRC(ctx, phone); err != nil {
		t.Fatalf("a password reset failed an IRC token: %v", err)
	}
	fresh := signIn("a brand new password")
	if err := New(store, Options{DisableBuiltInLogin: true}).CheckIRC(ctx, fresh); !errors.Is(err, ErrRefused) {
		t.Fatalf("a password passed its check with built-in sign-in off: %v", err)
	}

	signal = accounts.IRCAccessChanged()
	if err := accounts.SetDisabled(ctx, "silt", true); err != nil {
		t.Fatal(err)
	}
	signalled("disabling the user", signal)
	for name, grant := range map[string]IRCGrant{"token": phone, "password": fresh} {
		if err := accounts.CheckIRC(ctx, grant); !errors.Is(err, ErrRefused) {
			t.Errorf("a disabled user's %s passed its check: %v", name, err)
		}
	}
	if err := accounts.SetDisabled(ctx, "silt", false); err != nil {
		t.Fatal(err)
	}
	if err := accounts.CheckIRC(ctx, phone); err != nil {
		t.Fatalf("enabling the user again failed the phone: %v", err)
	}

	if _, err := accounts.AddUser(ctx, Credentials{Username: "ivy", Password: "ivy's password"}, control.Admin); err != nil {
		t.Fatal(err)
	}
	signal = accounts.IRCAccessChanged()
	if _, err := accounts.DeleteUser(ctx, "silt"); err != nil {
		t.Fatal(err)
	}
	signalled("deleting the user", signal)
	if err := accounts.CheckIRC(ctx, phone); !errors.Is(err, ErrRefused) {
		t.Fatalf("a deleted user's token passed its check: %v", err)
	}
}
