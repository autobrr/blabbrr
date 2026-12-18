package control

import (
	"errors"
	"path/filepath"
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
	if replaced, err := store.ReplacePassword(ctx, "u2", "stale", "hash", "stamp"); err != nil || replaced {
		t.Fatalf("a replacement from a stale stamp gave %v %v", replaced, err)
	}
	if replaced, err := store.ReplacePassword(ctx, "u2", "stamp-u2", "hash-new", "stamp-new"); err != nil || !replaced {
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
	token, err := store.UseIRCToken(ctx, "hash-1", used)
	if err != nil || token.User != "u1" || !token.LastUsed.Equal(used) {
		t.Fatalf("using the token gave %+v %v", token, err)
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
	if _, err := store.UseIRCToken(ctx, "hash-1", used); !errors.Is(err, ErrNotFound) {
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
