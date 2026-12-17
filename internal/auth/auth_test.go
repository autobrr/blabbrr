package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func openAccounts(t *testing.T) (*Accounts, *history.Store, *time.Time) {
	t.Helper()
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	clock := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	return New(store, Options{Now: func() time.Time { return clock }}), store, &clock
}

var owner = Credentials{Username: "silt", Password: "correct horse"}

func resumePassword(t *testing.T, accounts *Accounts, store *history.Store, pass Pass) (Session, error) {
	t.Helper()
	token := rand.Text()
	if err := store.Logins().CommitCtx(t.Context(), token, []byte("password sign-in"), accounts.SessionDeadline()); err != nil {
		t.Fatal(err)
	}
	return accounts.Resume(t.Context(), token, pass)
}

func TestTheFirstAccountSignsInAndNoSecondOneCanBeMade(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	if ready, err := accounts.Ready(ctx); err != nil || ready {
		t.Fatalf("a new database says ready=%v err=%v, want no account yet", ready, err)
	}
	if _, _, err := accounts.SignIn(ctx, owner); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("signing in before the account exists gave %v, want ErrNoAccount", err)
	}
	holder, created, err := accounts.Create(ctx, Credentials{Username: "  silt ", Password: owner.Password})
	if err != nil || holder.Username != "silt" {
		t.Fatalf("creating the account gave %+v %v, want silt with the spaces trimmed", holder, err)
	}
	if _, _, err := accounts.Create(ctx, Credentials{Username: "intruder", Password: "another password"}); !errors.Is(err, ErrSetUp) {
		t.Fatalf("a second account gave %v, want ErrSetUp", err)
	}
	_, signedIn, err := accounts.SignIn(ctx, owner)
	if err != nil || signedIn != created {
		t.Fatalf("signing in gave %q %v, want the pass that creating it gave", signedIn, err)
	}
	if holder, err := resumePassword(t, accounts, store, signedIn); err != nil || holder.Username != "silt" {
		t.Fatalf("checking the pass gave %+v %v", holder, err)
	}
	for _, wrong := range []Credentials{
		{Username: "silt", Password: "correct horsf"},
		{Username: "Silt", Password: owner.Password},
		{Username: "", Password: owner.Password},
		{Username: "silt", Password: strings.Repeat("x", maxPasswordBytes+1)},
	} {
		if _, _, err := accounts.SignIn(ctx, wrong); !errors.Is(err, ErrRefused) {
			t.Errorf("signing in as %q with a %d byte password gave %v, want ErrRefused", wrong.Username, len(wrong.Password), err)
		}
	}
	for _, pass := range []Pass{"", "not the stamp", signedIn + "x"} {
		if _, err := resumePassword(t, accounts, store, pass); !errors.Is(err, ErrRefused) {
			t.Errorf("checking the pass %q gave %v, want ErrRefused", pass, err)
		}
	}
}

type staleReads struct{ *history.Store }

func (staleReads) Account(context.Context) (domain.Account, bool, error) {
	return domain.Account{}, false, nil
}

func TestAnAccountThatAnotherProcessMadeFirstIsKept(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	if _, _, err := accounts.Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	late := New(staleReads{store}, Options{})
	if _, _, err := late.Create(ctx, Credentials{Username: "intruder", Password: "another password"}); !errors.Is(err, ErrSetUp) {
		t.Fatalf("a process that missed the new account and made its own gave %v, want ErrSetUp", err)
	}
	kept, found, err := store.Account(ctx)
	if err != nil || !found || kept.Username != owner.Username {
		t.Fatalf("the store kept %q (found %v, err %v), want %q", kept.Username, found, err, owner.Username)
	}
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
	kept, found, err := store.Account(ctx)
	if err != nil || !found || len(winners) != 1 || kept.Username != winners[0] {
		t.Fatalf("%d callers won %v and the store kept %q (found %v, err %v), want one winner that the store kept", callers, winners, kept.Username, found, err)
	}
}

func TestFailedSignInsSlowDownEvenTheRightPassword(t *testing.T) {
	accounts, _, clock := openAccounts(t)
	ctx := t.Context()
	if _, _, err := accounts.Create(ctx, owner); err != nil {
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
	if _, err := accounts.ChangePassword(ctx, "", owner.Password, "a new password"); !errors.Is(err, ErrThrottled) {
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
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	_, here, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ChangePassword(ctx, here, "not my password", "a new password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("a wrong current password gave %v, want ErrWrongPassword", err)
	}
	if _, err := accounts.ChangePassword(ctx, here, owner.Password, "short"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a short new password gave %v, want ErrInvalid", err)
	}
	if _, err := accounts.ChangePassword(ctx, "a pass from before", owner.Password, "a new password"); !errors.Is(err, ErrRefused) {
		t.Fatalf("a stale pass gave %v, want ErrRefused", err)
	}
	previous, err := resumePassword(t, accounts, store, here)
	if err != nil {
		t.Fatalf("the pass stopped working after the refused changes: %v", err)
	}
	renewed, err := accounts.ChangePassword(ctx, here, owner.Password, "a new password")
	if err != nil || renewed == here {
		t.Fatalf("changing the password gave %q %v, want a new pass", renewed, err)
	}
	if _, err := accounts.CheckSession(ctx, previous.SessionID); !errors.Is(err, ErrRefused) {
		t.Fatalf("the old pass gave %v after the change, want ErrRefused", err)
	}
	current, err := resumePassword(t, accounts, store, renewed)
	if err != nil {
		t.Fatalf("the new pass gave %v", err)
	}
	if _, _, err := accounts.SignIn(ctx, owner); !errors.Is(err, ErrRefused) {
		t.Fatalf("the old password gave %v, want ErrRefused", err)
	}
	if _, _, err := accounts.SignIn(ctx, Credentials{Username: "silt", Password: "a new password"}); err != nil {
		t.Fatalf("the new password gave %v", err)
	}
	if err := accounts.ResetPassword(ctx, "someone", "a third password"); !errors.Is(err, ErrRefused) {
		t.Fatalf("resetting another name gave %v, want ErrRefused", err)
	}
	if err := accounts.ResetPassword(ctx, "silt", "a third password"); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.CheckSession(ctx, current.SessionID); !errors.Is(err, ErrRefused) {
		t.Fatalf("a pass from before a reset gave %v, want ErrRefused", err)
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
	}
	eightCharacters := "åäö€😀ok!"
	if _, _, err := accounts.Create(t.Context(), Credentials{Username: strings.Repeat("ø", maxUsernameLength), Password: eightCharacters}); err != nil {
		t.Fatalf("a name of %d letters and a password of 8 characters gave %v", maxUsernameLength, err)
	}
}

func TestAStoredHashIsReadOnlyWhenItsCostIsSane(t *testing.T) {
	encoded, err := hashPassword(owner.Password)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("the hash %q is not in the argon2id format that qui writes", encoded)
	}
	if matched, err := passwordMatches(owner.Password, encoded); err != nil || !matched {
		t.Fatalf("the right password gave %v %v", matched, err)
	}
	if matched, err := passwordMatches("correct horsf", encoded); err != nil || matched {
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
		if _, err := passwordMatches(owner.Password, broken); !errors.Is(err, errBadHash) {
			t.Errorf("a %s hash gave %v, want errBadHash", name, err)
		}
	}
}

func TestConcurrentRequestsKeepOneSessionAndCannotRestoreItAfterRevocation(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	_, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	token := rand.Text()
	if err := store.Logins().CommitCtx(ctx, token, []byte("device"), accounts.SessionDeadline()); err != nil {
		t.Fatal(err)
	}
	var sessions [8]Session
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range sessions {
		group.Go(func() {
			<-start
			holder, err := accounts.Resume(ctx, token, pass)
			if err != nil {
				t.Error(err)
			}
			sessions[i] = holder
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
	if _, found, err := store.Logins().FindCtx(ctx, token); err != nil || found {
		t.Fatalf("revoked session still in the login store: found=%v err=%v", found, err)
	}
	if _, err := accounts.Resume(ctx, token, pass); !errors.Is(err, ErrRefused) {
		t.Fatalf("resuming after revocation gave %v", err)
	}
	if _, err := accounts.CheckSession(ctx, id); !errors.Is(err, ErrRefused) {
		t.Fatalf("checking after revocation gave %v", err)
	}
}

func TestStartingASessionStoresTheLoginAndItsIdentityTogether(t *testing.T) {
	accounts, store, _ := openAccounts(t)
	ctx := t.Context()
	_, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	token := rand.Text()
	deadline := accounts.SessionDeadline()
	if err := accounts.StartSession(ctx, token, "", []byte("empty"), deadline); !errors.Is(err, ErrRefused) {
		t.Fatalf("starting a session without a pass gave %v", err)
	}
	if _, found, err := store.Logins().FindCtx(ctx, token); err != nil || found {
		t.Fatalf("refused login persisted: found=%v err=%v", found, err)
	}
	if err := accounts.StartSession(ctx, token, pass, []byte("device"), deadline); err != nil {
		t.Fatal(err)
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

func TestSignInIdentitiesShareOneAccountAndKeepIndependentSessions(t *testing.T) {
	accounts, store, now := openAccounts(t)
	ctx := t.Context()
	if _, _, err := accounts.Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	const issuer = "https://login.example.test"
	if _, err := NewOIDCPolicy(issuer, "Case", "owner@example.test"); err == nil {
		t.Fatal("accepted both restrictions")
	}
	withPolicy := func(subject, email string) *Accounts {
		t.Helper()
		policy, err := NewOIDCPolicy(issuer, subject, email)
		if err != nil {
			t.Fatal(err)
		}
		return New(store, Options{Now: func() time.Time { return *now }, OIDC: policy})
	}
	all := withPolicy("", "")
	signIn := func(identity domain.SignInIdentity) string {
		t.Helper()
		_, pass, err := all.SignInOIDC(ctx, identity)
		if err != nil {
			t.Fatal(err)
		}
		token := rand.Text()
		if err := all.StartOIDCSession(ctx, token, pass, identity, []byte("device"), all.SessionDeadline()); err != nil {
			t.Fatal(err)
		}
		session, err := all.Resume(ctx, token, pass)
		if err != nil || session.Username != owner.Username || session.Method != domain.OIDC {
			t.Fatalf("resume: %v, %v", session, err)
		}
		return session.SessionID
	}
	first := signIn(domain.SignInIdentity{Issuer: issuer, Subject: "Case", VerifiedEmail: "owner@example.test"})
	second := signIn(domain.SignInIdentity{Issuer: issuer, Subject: "case"})
	one := withPolicy("Case", "")
	if _, err := one.CheckSession(ctx, second); !errors.Is(err, ErrRefused) {
		t.Fatalf("different case: %v", err)
	}
	if _, err := all.CheckSession(ctx, second); !errors.Is(err, ErrRefused) {
		t.Fatalf("revoked session: %v", err)
	}
	if _, err := one.CheckSession(ctx, first); err != nil {
		t.Fatal(err)
	}
	email := withPolicy("", "OWNER@example.test")
	if _, err := email.CheckSession(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, _, err := email.SignInOIDC(ctx, domain.SignInIdentity{Issuer: issuer, Subject: "owner@example.test"}); !errors.Is(err, ErrRefused) {
		t.Fatalf("subject as email: %v", err)
	}
	if _, _, err := one.SignInOIDC(ctx, domain.SignInIdentity{Issuer: "https://other.example.test", Subject: "Case"}); !errors.Is(err, ErrRefused) {
		t.Fatalf("wrong issuer: %v", err)
	}
	*now = all.SessionDeadline()
	if _, err := all.CheckSession(ctx, first); !errors.Is(err, ErrRefused) {
		t.Fatalf("expired session: %v", err)
	}
	if _, _, err := accounts.SignIn(ctx, owner); err != nil {
		t.Fatal(err)
	}
}

func TestStartupEndsIdleSessionsThatLoseAccess(t *testing.T) {
	accounts, store, now := openAccounts(t)
	ctx := t.Context()
	_, pass, err := accounts.Create(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	const issuer = "https://login.example.test"
	start := func(issuer, email string, disable bool) *Accounts {
		t.Helper()
		policy, err := NewOIDCPolicy(issuer, "", email)
		if err != nil {
			t.Fatal(err)
		}
		a := New(store, Options{OIDC: policy, DisableBuiltInLogin: disable, Now: func() time.Time { return *now }})
		if err := a.ApplyPolicy(ctx); err != nil {
			t.Fatal(err)
		}
		return a
	}
	all := start(issuer, "", false)
	if err := all.StartSession(ctx, "password", pass, []byte("device"), all.SessionDeadline()); err != nil {
		t.Fatal(err)
	}
	if err := store.Logins().CommitCtx(ctx, "legacy", []byte("device"), all.SessionDeadline()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Ada", "Bryn"} {
		id := domain.SignInIdentity{Issuer: issuer, Subject: name, VerifiedEmail: name + "@example.test"}
		if err := all.StartOIDCSession(ctx, name, pass, id, []byte("device"), all.SessionDeadline()); err != nil {
			t.Fatal(err)
		}
	}
	limited := start(issuer, "ada@example.test", true)
	if _, _, err := limited.SignIn(ctx, owner); !errors.Is(err, ErrRefused) {
		t.Fatalf("disabled login: %v", err)
	}
	if _, err := limited.ChangePassword(ctx, pass, owner.Password, "new password"); !errors.Is(err, ErrRefused) {
		t.Fatalf("disabled change: %v", err)
	}
	all = start(issuer, "", false)
	for _, token := range []string{"Bryn", "password", "legacy"} {
		if _, err := all.Resume(ctx, token, pass); !errors.Is(err, ErrRefused) {
			t.Errorf("idle %s returned: %v", token, err)
		}
	}
	if _, err := all.CheckSession(ctx, SessionID("Ada")); err != nil {
		t.Fatal(err)
	}
	start("https://replacement.example.test", "", false)
	all = start(issuer, "", false)
	if _, err := all.CheckSession(ctx, SessionID("Ada")); !errors.Is(err, ErrRefused) {
		t.Fatal("restoring an issuer restored an ended sign-in")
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
	oidc := New(store, Options{OIDC: policy})
	start(oidc, OIDCOnly)
	if ready, err := oidc.Ready(ctx); err != nil || !ready {
		t.Fatalf("no account before the first visit: %v", err)
	}
	holder, pass, err := oidc.SignInOIDC(ctx, id)
	if err != nil || holder.HasPassword || holder.Username != "blabbrr" {
		t.Fatalf("passwordless sign-in: %v, %v", holder, err)
	}
	if err := oidc.StartOIDCSession(ctx, "device", pass, id, []byte("device"), oidc.SessionDeadline()); err != nil {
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
