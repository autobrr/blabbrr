package history

import (
	"testing"
	"time"

	"github.com/autobrr/autobrr/pkg/sqlite3store"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestALegacyAccountIsReadWithItsLiveSessionsAndThenDropped(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	sessions := sqlite3store.New(db, sqlite3store.WithCleanupInterval(0))
	for token, expiry := range map[string]time.Time{"phone": time.Now().Add(time.Hour), "lapsed": time.Now().Add(-time.Hour)} {
		if err := sessions.CommitCtx(ctx, token, []byte("data of "+token), expiry); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store := openStore(t, path, Options{})
	legacy, err := store.LegacyAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !legacy.Found || legacy.Account != (domain.Account{Username: "ivy", PasswordHash: "hash", Stamp: "stamp"}) {
		t.Fatalf("the legacy account is %+v, want ivy with her hash and stamp", legacy)
	}
	if len(legacy.Sessions) != 1 || legacy.Sessions[0].Token != "phone" || string(legacy.Sessions[0].Data) != "data of phone" ||
		legacy.Sessions[0].Stamp != "" || legacy.Sessions[0].Method != domain.Password {
		t.Fatalf("the legacy sessions are %+v, want only the live phone session from before sign-in ids", legacy.Sessions)
	}
	if time.Until(legacy.Sessions[0].Expiry) < 50*time.Minute {
		t.Fatalf("the phone session expires at %v, want about an hour from now", legacy.Sessions[0].Expiry)
	}

	if err := store.DropLegacyAccount(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.DropLegacyAccount(ctx); err != nil {
		t.Fatalf("dropping the account tables twice gave %v", err)
	}
	if legacy, err := store.LegacyAccount(ctx); err != nil || legacy.Found {
		t.Fatalf("after dropping, the legacy account is %+v %v", legacy, err)
	}
	if _, err := store.AutobrrGrant(ctx, grantVerifier); err != nil {
		t.Fatalf("dropping the account removed the autobrr grant: %v", err)
	}
	closeStore(t, store)
	store = openStore(t, path, Options{})
	if legacy, err := store.LegacyAccount(ctx); err != nil || legacy.Found {
		t.Fatalf("after reopening, the legacy account is %+v %v", legacy, err)
	}
}
