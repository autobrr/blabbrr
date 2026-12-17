package history

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/autobrr/autobrr/pkg/sqlite3store"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestThereIsOneAccountAndItsPasswordIsReplacedOnlyFromTheStampItWasReadWith(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	if _, found, err := store.Account(ctx); err != nil || found {
		t.Fatalf("a new database has an account: found=%v err=%v", found, err)
	}
	if created, err := store.CreateAccount(ctx, domain.Account{Username: "silt", Stamp: "missing-hash"}); err == nil || created {
		t.Fatal("account creation accepted a missing password hash")
	}
	first := domain.Account{Username: "silt", PasswordHash: "hash-1", Stamp: "stamp-1"}
	if created, err := store.CreateAccount(ctx, first); err != nil || !created {
		t.Fatalf("creating the first account gave %v %v", created, err)
	}
	if created, err := store.CreateAccount(ctx, domain.Account{Username: "intruder", PasswordHash: "hash-x", Stamp: "stamp-x"}); err != nil || created {
		t.Fatalf("a second account gave %v %v, want it refused", created, err)
	}
	if replaced, err := store.ReplacePassword(ctx, "stamp-old", "hash-2", "stamp-2"); err != nil || replaced {
		t.Fatalf("a replacement from a stale stamp gave %v %v, want it refused", replaced, err)
	}
	if replaced, err := store.ReplacePassword(ctx, "stamp-1", "hash-2", "stamp-2"); err != nil || !replaced {
		t.Fatalf("a replacement from the current stamp gave %v %v", replaced, err)
	}
	kept, found, err := store.Account(ctx)
	if err != nil || !found || kept != (domain.Account{Username: "silt", PasswordHash: "hash-2", Stamp: "stamp-2"}) {
		t.Fatalf("the account is %+v (found %v, err %v), want silt with the second hash and stamp", kept, found, err)
	}
}

func TestPasswordSessionsSurviveUpgradeAndOnlyEligibleSessionsSurviveRestart(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	sessions := sqlite3store.New(db, sqlite3store.WithCleanupInterval(0))
	for token, pass := range map[string]string{"phone": "stamp", "laptop": "stamp", "tablet": "stamp", "stale": "previous"} {
		if err := sessions.CommitCtx(ctx, token, []byte(pass), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store := openStore(t, path, Options{})
	accounts := auth.New(store, auth.Options{})
	resume := func(token string) (auth.Session, error) {
		pass, _, err := store.Logins().FindCtx(ctx, token)
		if err != nil {
			return auth.Session{}, err
		}
		return accounts.Resume(ctx, token, auth.Pass(pass))
	}
	if err := accounts.RevokeSession(ctx, auth.SessionID("tablet")); err != nil {
		t.Fatal(err)
	}
	if _, err := resume("tablet"); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("tablet revoked before its first request after upgrade gave %v", err)
	}
	if _, err := resume("stale"); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("session from before a password change gave %v", err)
	}
	first, err := resume("phone")
	if err != nil || first.Method != "password" || first.SessionID == "" || first.Username != "ivy" {
		t.Fatalf("phone did not keep its password sign-in: %v", err)
	}
	second, err := resume("laptop")
	if err != nil || second.Method != "password" || first.SessionID == second.SessionID {
		t.Fatalf("laptop did not get an independent password sign-in: %v", err)
	}
	if err := accounts.RevokeSession(ctx, first.SessionID); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)

	store = openStore(t, path, Options{})
	accounts = auth.New(store, auth.Options{})
	if _, err := accounts.CheckSession(ctx, first.SessionID); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("revoked session after restart gave %v", err)
	}
	if _, err := resume("tablet"); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("tablet after restart gave %v", err)
	}
	if _, err := resume("phone"); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("phone after restart gave %v", err)
	}
	if holder, err := resume("laptop"); err != nil || holder != second {
		t.Fatalf("laptop lost its session after restart: %v", err)
	}
}
