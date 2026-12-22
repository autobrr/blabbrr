package control

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func openStore(t *testing.T, path string) *SQLite {
	t.Helper()
	store, err := OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func user(id, name string) User {
	return User{ID: id, Username: name, PasswordHash: "hash-" + id, Stamp: "stamp-" + id, Role: Member, Created: time.UnixMilli(1_700_000_000_000).UTC()}
}

func session(token, user string, expiry time.Time) NewSession {
	return NewSession{Token: token, ID: "id-" + token, User: user, Stamp: "stamp-" + user, Method: domain.Password, Data: []byte("data " + token), Expiry: expiry}
}

func TestUsersHaveUniqueNamesAndKeepTheirFields(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), FileName)
	store := openStore(t, path)
	ivy := user("u1", "ivy")
	ivy.Role = Admin
	if err := store.CreateUser(ctx, ivy); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(ctx, user("u2", "ivy")); !errors.Is(err, ErrExists) {
		t.Fatalf("a second ivy gave %v, want ErrExists", err)
	}
	if err := store.CreateUser(ctx, User{ID: "u3", Username: "odd", PasswordHash: "h", Stamp: "s", Role: "owner"}); err == nil {
		t.Fatal("accepted an unknown role")
	}
	if err := store.CreateUser(ctx, user("u2", "ash")); err != nil {
		t.Fatal(err)
	}
	if replaced, err := store.ReplacePassword(ctx, PasswordChange{User: "u2", From: "stale", Hash: "hash", Stamp: "stamp"}); err != nil || replaced {
		t.Fatalf("a replacement from a stale stamp gave %v %v", replaced, err)
	}
	if replaced, err := store.ReplacePassword(ctx, PasswordChange{User: "u2", From: "stamp-u2", Hash: "hash-new", Stamp: "stamp-new"}); err != nil || !replaced {
		t.Fatalf("a replacement from the current stamp gave %v %v", replaced, err)
	}
	if err := store.SetDisabled(ctx, "u2", true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRole(ctx, "missing", Admin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("changing a missing user gave %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = openStore(t, path)
	users, err := store.Users(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("after reopening the users are %+v %v", users, err)
	}
	if !slices.Contains(users, ivy) {
		t.Fatalf("ivy came back as %+v, want %+v", users, ivy)
	}
	ash, err := store.UserByName(ctx, "ash")
	if err != nil || ash.PasswordHash != "hash-new" || ash.Stamp != "stamp-new" || !ash.Disabled || ash.Role != Member {
		t.Fatalf("ash came back as %+v %v", ash, err)
	}
	if _, err := store.User(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing user gave %v", err)
	}
}

func TestSessionsBelongToOneUserAndEndWithThem(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	now := time.Now()
	store.now = func() time.Time { return now }
	for _, each := range []User{user("u1", "ivy"), user("u2", "ash")} {
		if err := store.CreateUser(ctx, each); err != nil {
			t.Fatal(err)
		}
	}
	for _, each := range []NewSession{
		session("phone", "u1", now.Add(time.Hour)),
		session("laptop", "u1", now.Add(time.Hour)),
		session("old", "u1", now.Add(-time.Minute)),
		session("tablet", "u2", now.Add(time.Hour)),
	} {
		if err := store.SaveSession(ctx, each); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveSession(ctx, session("ghost", "nobody", now.Add(time.Hour))); err == nil {
		t.Fatal("saved a session for a user that does not exist")
	}
	got, err := store.Session(ctx, "id-tablet")
	if err != nil || got.User.ID != "u2" || got.User.Username != "ash" || got.Stamp != "stamp-u2" || got.Expiry.UnixMilli() != now.Add(time.Hour).UnixMilli() {
		t.Fatalf("the tablet session is %+v %v", got, err)
	}
	logins := store.Logins()
	if data, found, err := logins.FindCtx(ctx, "phone"); err != nil || !found || string(data) != "data phone" {
		t.Fatalf("finding the phone gave %q %v %v", data, found, err)
	}
	if _, found, err := logins.FindCtx(ctx, "old"); err != nil || found {
		t.Fatalf("an expired session was found: %v %v", found, err)
	}
	if err := logins.CommitCtx(ctx, "phone", []byte("renewed"), now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := logins.CommitCtx(ctx, "stranger", []byte("data"), now.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("committing a session nobody saved gave %v", err)
	}
	if data, _, _ := logins.FindCtx(ctx, "phone"); string(data) != "renewed" {
		t.Fatalf("the phone data is %q after a commit", data)
	}

	expired, err := store.EndExpired(ctx, now)
	if err != nil || !slices.Equal(expired, []EndedSession{{ID: "id-old", User: "u1"}}) {
		t.Fatalf("expiry ended %+v %v", expired, err)
	}
	ended, err := store.EndSession(ctx, "id-laptop")
	if err != nil || ended != (EndedSession{ID: "id-laptop", User: "u1"}) {
		t.Fatalf("ending the laptop gave %+v %v", ended, err)
	}
	if _, err := store.EndSession(ctx, "id-laptop"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ending the laptop twice gave %v", err)
	}
	removed, err := store.DeleteUser(ctx, "u1")
	if err != nil || !slices.Equal(removed, []EndedSession{{ID: "id-phone", User: "u1"}}) {
		t.Fatalf("deleting ivy ended %+v %v", removed, err)
	}
	if _, err := store.Session(ctx, "id-phone"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ivy's phone outlived her: %v", err)
	}
	rest, err := store.EndSessions(ctx, func(Session) bool { return false })
	if err != nil || len(rest) != 0 {
		t.Fatalf("keeping every session ended %+v %v", rest, err)
	}
	if _, err := store.Session(ctx, "id-tablet"); err != nil {
		t.Fatalf("deleting ivy ended ash's tablet: %v", err)
	}
}

func TestIdentitiesAndIRCTokensAreRemovedWithTheirUser(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	for _, each := range []User{user("u1", "ivy"), user("u2", "ash")} {
		if err := store.CreateUser(ctx, each); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.LinkIdentity(ctx, Identity{Issuer: "https://id.test", Subject: "ivy", User: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.LinkIdentity(ctx, Identity{Issuer: "https://id.test", Subject: "ivy", User: "u2"}); !errors.Is(err, ErrExists) {
		t.Fatalf("linking one identity to two users gave %v", err)
	}
	if found, err := store.IdentityUser(ctx, "https://id.test", "ivy"); err != nil || found != "u1" {
		t.Fatalf("the identity belongs to %q %v", found, err)
	}
	if err := store.SaveIRCToken(ctx, IRCToken{ID: "t1", User: "u1", Name: "laptop"}, "hash-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveIRCToken(ctx, IRCToken{ID: "t2", User: "u2", Name: "laptop"}, "hash-1"); !errors.Is(err, ErrExists) {
		t.Fatalf("reusing a token hash gave %v", err)
	}
	used := time.UnixMilli(1_800_000_000_000)
	refuse := func(User) bool { return false }
	if _, _, err := store.UseIRCToken(ctx, "hash-1", used, refuse); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a refused use gave %v, want ErrNotFound", err)
	}
	if tokens, err := store.IRCTokens(ctx, "u1"); err != nil || len(tokens) != 1 || !tokens[0].LastUsed.IsZero() {
		t.Fatalf("a refused use was recorded: %+v %v", tokens, err)
	}
	accept := func(owner User) bool { return owner.Username == "ivy" }
	token, owner, err := store.UseIRCToken(ctx, "hash-1", used, accept)
	if err != nil || token.User != "u1" || owner.ID != "u1" || !token.LastUsed.Equal(used) {
		t.Fatalf("using the token gave %+v %+v %v", token, owner, err)
	}
	if err := store.RevokeIRCToken(ctx, "u2", "t1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ash revoking ivy's token gave %v", err)
	}
	if _, err := store.DeleteUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IdentityUser(ctx, "https://id.test", "ivy"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ivy's identity outlived her: %v", err)
	}
	if _, _, err := store.UseIRCToken(ctx, "hash-1", used, accept); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ivy's IRC token outlived her: %v", err)
	}
}

func TestAnImportIsWrittenWholeOrNotAtAll(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	expiry := time.Now().Add(time.Hour)
	broken := Import{
		Users:    []User{user("u1", "ivy")},
		Sessions: []NewSession{session("phone", "u1", expiry), session("lost", "missing", expiry)},
		Meta:     map[string]string{"state": "moving"},
	}
	if err := store.Import(ctx, broken); err == nil {
		t.Fatal("imported a session for a user that does not exist")
	}
	if users, err := store.Users(ctx); err != nil || len(users) != 0 {
		t.Fatalf("a failed import left %+v %v", users, err)
	}
	if _, err := store.Meta(ctx, "state"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a failed import left its state: %v", err)
	}
	whole := Import{
		Users:      []User{user("u1", "ivy")},
		Sessions:   []NewSession{session("phone", "u1", expiry)},
		Identities: []Identity{{Issuer: "https://id.test", Subject: "ivy", User: "u1"}, {Issuer: "https://id.test", Subject: "ivy", User: "u1"}},
		Meta:       map[string]string{"state": "moving"},
	}
	if err := store.Import(ctx, whole); err != nil {
		t.Fatal(err)
	}
	// The import syncs its own commit and leaves later writes as they were.
	var synchronous int
	if err := store.writer.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous); err != nil || synchronous != 1 {
		t.Fatalf("after the import writes sync with level %d %v, want NORMAL", synchronous, err)
	}
	if state, err := store.Meta(ctx, "state"); err != nil || state != "moving" {
		t.Fatalf("the state is %q %v", state, err)
	}
	if err := store.SetMeta(ctx, "state", "done"); err != nil {
		t.Fatal(err)
	}
	if state, _ := store.Meta(ctx, "state"); state != "done" {
		t.Fatalf("the state is %q after an update", state)
	}
	if identities, err := store.Identities(ctx, "u1"); err != nil || len(identities) != 1 {
		t.Fatalf("ivy has identities %+v %v, want the repeated one once", identities, err)
	}
}

func TestOnlyOneCallerCreatesTheFirstUser(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), FileName)
	first, second := openStore(t, path), openStore(t, path)
	claimed, err := first.ClaimMeta(ctx, FirstUserMeta, "kept")
	if err != nil || claimed != "kept" {
		t.Fatalf("the first claim gave %q %v", claimed, err)
	}
	if claimed, err := second.ClaimMeta(ctx, FirstUserMeta, "other"); err != nil || claimed != "kept" {
		t.Fatalf("a second claim gave %q %v, want the stored id", claimed, err)
	}
	results := make(chan error, 2)
	for i, store := range []*SQLite{first, second} {
		go func() {
			created, err := store.AddUser(ctx, NewUser{User: user(fmt.Sprint("u", i), fmt.Sprint("name", i)), First: true})
			if err == nil && created.ID != "kept" {
				err = fmt.Errorf("the first user took id %q", created.ID)
			}
			select {
			case results <- err:
			case <-ctx.Done():
			}
		}()
	}
	var won, lost int
	for range 2 {
		switch err := <-results; {
		case err == nil:
			won++
		case errors.Is(err, ErrHasUsers):
			lost++
		default:
			t.Fatal(err)
		}
	}
	if won != 1 || lost != 1 {
		t.Fatalf("%d callers created the first user and %d lost, want one each", won, lost)
	}
}

func TestAUserAndTheirIdentityAreCreatedTogether(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	identity := Identity{Issuer: "https://id.test", Subject: "ivy"}
	if _, err := store.AddUser(ctx, NewUser{User: user("u1", "ivy"), Identity: &identity}); err != nil {
		t.Fatal(err)
	}
	if found, err := store.IdentityUser(ctx, identity.Issuer, identity.Subject); err != nil || found != "u1" {
		t.Fatalf("the identity belongs to %q %v", found, err)
	}
	if _, err := store.AddUser(ctx, NewUser{User: user("u2", "ash"), Identity: &identity}); !errors.Is(err, ErrLinked) {
		t.Fatalf("linking a taken identity gave %v, want ErrLinked", err)
	}
	if _, err := store.UserByName(ctx, "ash"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a failed link left its user behind: %v", err)
	}
}

func TestASessionIsSavedOnlyForAnEnabledUserWithItsStamp(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	if err := store.CreateUser(ctx, user("u1", "ivy")); err != nil {
		t.Fatal(err)
	}
	phone := session("phone", "u1", time.Now().Add(time.Hour))
	stale := phone
	stale.Stamp = "stamp-before"
	if err := store.SaveSession(ctx, stale); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session with an earlier stamp gave %v, want ErrNotFound", err)
	}
	if err := store.SetDisabled(ctx, "u1", true); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(ctx, phone); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session of a disabled user gave %v, want ErrNotFound", err)
	}
	if err := store.SetDisabled(ctx, "u1", false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Session(ctx, phone.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a refused session gave %v, want ErrNotFound", err)
	}
	if err := store.SaveSession(ctx, phone); err != nil {
		t.Errorf("a session of an enabled user gave %v", err)
	}
	change := PasswordChange{User: "u1", From: "stamp-u1", Hash: "hash-new", Stamp: "stamp-new", KeepSession: "id-gone"}
	if replaced, err := store.ReplacePassword(ctx, change); err != nil || replaced {
		t.Errorf("a password change from an ended session gave %v %v, want it refused", replaced, err)
	}
	if pending, err := store.PendingRevocations(ctx); err != nil || len(pending) != 0 {
		t.Errorf("the refused change left %+v %v, want no revocation", pending, err)
	}
}

func TestAPasswordChangeKeepsTheRenewingSessionAndRecordsItsRevocation(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	if err := store.CreateUser(ctx, user("u1", "ivy")); err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Hour)
	for _, token := range []string{"phone", "laptop"} {
		if err := store.SaveSession(ctx, session(token, "u1", expiry)); err != nil {
			t.Fatal(err)
		}
	}
	change := PasswordChange{User: "u1", From: "stamp-u1", Hash: "hash-new", Stamp: "stamp-new", KeepSession: "id-phone"}
	if replaced, err := store.ReplacePassword(ctx, change); err != nil || !replaced {
		t.Fatalf("the change gave %v %v", replaced, err)
	}
	for id, want := range map[string]string{"id-phone": "stamp-new", "id-laptop": "stamp-u1"} {
		if got, err := store.Session(ctx, id); err != nil || got.Stamp != want {
			t.Errorf("session %s has stamp %q %v, want %q", id, got.Stamp, err, want)
		}
	}
	pending, err := store.PendingRevocations(ctx)
	if err != nil || !slices.Equal(pending, []Revocation{{User: "u1", Stamp: "stamp-new"}}) {
		t.Fatalf("pending revocations %+v %v", pending, err)
	}
	if _, err := store.ReplacePassword(ctx, PasswordChange{User: "u1", From: "stamp-new", Hash: "hash-later", Stamp: "stamp-later"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearRevocation(ctx, Revocation{User: "u1", Stamp: "stamp-new"}); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.PendingRevocations(ctx); err != nil || !slices.Equal(pending, []Revocation{{User: "u1", Stamp: "stamp-later"}}) {
		t.Fatalf("finishing an earlier revocation left %+v %v, want the later one", pending, err)
	}
	if err := store.ClearRevocation(ctx, Revocation{User: "u1", Stamp: "stamp-later"}); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.PendingRevocations(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("pending revocations after clearing: %+v %v", pending, err)
	}
}

func TestADeletedUsersIDIsNeverGivenToAnotherUser(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	if _, err := store.ClaimMeta(ctx, FirstUserMeta, "kept"); err != nil {
		t.Fatal(err)
	}
	first, err := store.AddUser(ctx, NewUser{User: user("fresh", "ivy"), First: true})
	if err != nil || first.ID != "kept" {
		t.Fatalf("the first user is %+v %v, want the reserved id", first, err)
	}
	if reserved, err := store.Meta(ctx, FirstUserMeta); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the first user left the reserved id %q %v behind, want it consumed", reserved, err)
	}
	if _, err := store.DeleteUser(ctx, "kept"); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.PendingDeletions(ctx); err != nil || !slices.Equal(pending, []string{"kept"}) {
		t.Fatalf("pending deletions %v %v, want the deleted user's folder", pending, err)
	}
	// A data folder from before the reserved id was consumed still names it.
	if err := store.SetMeta(ctx, FirstUserMeta, "kept"); err != nil {
		t.Fatal(err)
	}
	next, err := store.AddUser(ctx, NewUser{User: user("other", "ash"), First: true})
	if err != nil || next.ID != "other" {
		t.Fatalf("the next first user is %+v %v, want its own id instead of the deleted user's", next, err)
	}
	if err := store.CreateUser(ctx, user("kept", "cade")); !errors.Is(err, ErrRetired) {
		t.Fatalf("a user with the deleted id gave %v, want ErrRetired", err)
	}
	if err := store.FinishDeletion(ctx, "kept"); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.PendingDeletions(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("pending deletions after the folder is gone: %v %v", pending, err)
	}
	if err := store.Import(ctx, Import{Users: []User{user("kept", "cade")}}); !errors.Is(err, ErrRetired) {
		t.Fatalf("importing the deleted id after its folder is gone gave %v, want ErrRetired", err)
	}
}

func TestDeletingTheUserThatHoldsTheReservedIDReleasesIt(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	// The single-user migration imports the owner together with the id.
	if err := store.Import(ctx, Import{Users: []User{user("moved", "ivy")}, Meta: map[string]string{FirstUserMeta: "moved"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteUser(ctx, "moved"); err != nil {
		t.Fatal(err)
	}
	if reserved, err := store.Meta(ctx, FirstUserMeta); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the deletion left the reserved id %q %v, want it released", reserved, err)
	}
	claimed, err := store.ClaimMeta(ctx, FirstUserMeta, "next")
	if err != nil || claimed != "next" {
		t.Fatalf("the next pending tenant is %q %v, want a new id", claimed, err)
	}
}

func TestOnlyTheBootstrapOwnerIsClaimedAndOnlyOnce(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), FileName))
	passwordless := func(id, name string) User {
		u := user(id, name)
		u.PasswordHash = domain.NoLocalPassword
		return u
	}
	ada := Identity{Issuer: "https://id.test", Subject: "ada", User: "owner"}
	bryn := Identity{Issuer: "https://id.test", Subject: "bryn", User: "owner"}
	if _, err := store.AddUser(ctx, NewUser{User: passwordless("owner", "blabbrr"), First: true, Bootstrap: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimBootstrap(ctx, Identity{Issuer: ada.Issuer, Subject: ada.Subject, User: "someone"}); !errors.Is(err, ErrNotBootstrap) {
		t.Fatalf("claiming another user gave %v, want ErrNotBootstrap", err)
	}
	if err := store.ClaimBootstrap(ctx, ada); err != nil {
		t.Fatal(err)
	}
	if found, err := store.IdentityUser(ctx, ada.Issuer, ada.Subject); err != nil || found != "owner" {
		t.Fatalf("ada belongs to %q %v, want the owner", found, err)
	}
	if err := store.ClaimBootstrap(ctx, bryn); !errors.Is(err, ErrNotBootstrap) {
		t.Fatalf("a second claim gave %v, want ErrNotBootstrap", err)
	}
	if _, err := store.IdentityUser(ctx, bryn.Issuer, bryn.Subject); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the refused claim linked bryn: %v", err)
	}

	// A passwordless user without identities that a migration moved over is
	// not a bootstrap owner.
	moved := openStore(t, filepath.Join(t.TempDir(), FileName))
	if err := moved.Import(ctx, Import{Users: []User{passwordless("owner", "blabbrr")}, Meta: map[string]string{LegacyTenantMeta: "owner"}}); err != nil {
		t.Fatal(err)
	}
	if err := moved.ClaimBootstrap(ctx, ada); !errors.Is(err, ErrNotBootstrap) {
		t.Fatalf("claiming a migrated owner gave %v, want ErrNotBootstrap", err)
	}

	// Linking an identity some other way also claims the owner.
	linked := openStore(t, filepath.Join(t.TempDir(), FileName))
	if _, err := linked.AddUser(ctx, NewUser{User: passwordless("owner", "blabbrr"), First: true, Bootstrap: true}); err != nil {
		t.Fatal(err)
	}
	if err := linked.LinkIdentity(ctx, ada); err != nil {
		t.Fatal(err)
	}
	if err := linked.ClaimBootstrap(ctx, bryn); !errors.Is(err, ErrNotBootstrap) {
		t.Fatalf("claiming a linked owner gave %v, want ErrNotBootstrap", err)
	}
	if owner, err := linked.Meta(ctx, BootstrapOwnerMeta); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the linked owner is still marked %q %v", owner, err)
	}
}

func TestClientsAreListedPerUserWhileTheirSessionsLast(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), FileName)
	store := openStore(t, path)
	now := time.Now()
	for _, each := range []User{user("u1", "ivy"), user("u2", "ash"), user("u3", "elm")} {
		if err := store.CreateUser(ctx, each); err != nil {
			t.Fatal(err)
		}
	}
	for token, saved := range map[string]struct {
		user, client string
		expiry       time.Duration
	}{
		"laptop":  {"u1", "rune/1.2.0", time.Hour},
		"desktop": {"u1", "rune/1.2.0", time.Hour},
		"phone":   {"u1", "phone/1.1.0", time.Hour},
		"browser": {"u1", "", time.Hour},
		"old":     {"u1", "rune/1.0.0", -time.Minute},
		"tablet":  {"u2", "phone/1.2.0", time.Hour},
		"web":     {"u3", "", time.Hour},
	} {
		if err := store.SaveSession(ctx, session(token, saved.user, now.Add(saved.expiry))); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSessionClient(ctx, "id-"+token, saved.client); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = openStore(t, path)
	if phone, err := store.Session(ctx, "id-phone"); err != nil || phone.Client != "phone/1.1.0" {
		t.Fatalf("the phone session came back as %+v %v", phone, err)
	}
	check := func(when string, want map[string][]string) {
		t.Helper()
		if clients, err := store.Clients(ctx, now); err != nil || !reflect.DeepEqual(clients, want) {
			t.Fatalf("%s the clients are %v %v, want %v", when, clients, err, want)
		}
	}
	check("while every sign-in counts", map[string][]string{"u1": {"phone/1.1.0", "rune/1.2.0"}, "u2": {"phone/1.2.0"}})

	change := PasswordChange{User: "u1", From: "stamp-u1", Hash: "new", Stamp: "changed", KeepSession: "id-phone"}
	if replaced, err := store.ReplacePassword(ctx, change); err != nil || !replaced {
		t.Fatalf("changing the password answered %t %v", replaced, err)
	}
	if err := store.SetDisabled(ctx, "u2", true); err != nil {
		t.Fatal(err)
	}
	check("before the refused sign-ins are deleted", map[string][]string{"u1": {"phone/1.1.0"}})
}
