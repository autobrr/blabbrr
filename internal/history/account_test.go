package history

import (
	"context"
	"path/filepath"
	"testing"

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
