package tenant

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

const (
	legacyPassword = "ivy's old password" //nolint:gosec // G101: a disposable password for a test account
	oidcIssuer     = "https://login.example.test"
)

// rebind stands in for the HTTP layer's login format, "pass=<stamp>".
func rebind(data []byte, user string) ([]byte, string, error) {
	stamp, found := strings.CutPrefix(string(data), "pass=")
	if !found {
		return nil, "", errors.New("not a test login")
	}
	return []byte("user=" + user + ";" + string(data)), stamp, nil
}

// addNetwork saves a network through a bouncer, the one writer of history.
func addNetwork(t *testing.T, store *history.Store, config domain.NetworkConfig) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{})
	done := make(chan error, 1)
	go func() {
		err := chat.Run(ctx)
		select {
		case done <- err:
		default:
		}
	}()
	_, err := chat.AddNetwork(ctx, config)
	stop()
	if err = errors.Join(err, <-done); err != nil {
		t.Fatal(err)
	}
}

// legacyFolder builds a data folder the way a single-user server left it:
// blabbrr.db with the account, a password sign-in from before sign-in ids,
// a provider sign-in, a lapsed sign-in, a saved credential, the key file and
// an upload. It returns the account's stamp.
func legacyFolder(t *testing.T, data string) string {
	t.Helper()
	ctx := t.Context()
	scratch := openControl(t, t.TempDir())
	holder, err := auth.New(scratch, auth.Options{}).AddUser(ctx, auth.Credentials{Username: "ivy", Password: legacyPassword}, control.Admin)
	if err != nil {
		t.Fatal(err)
	}
	account, err := scratch.User(ctx, holder.UserID)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(data, DatabaseName)
	store, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	addNetwork(t, store, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:1", Nick: "ivy", Disabled: true, Secrets: domain.NetworkSecrets{AccountPassword: "sealed with the old key"}})
	if err := store.Close(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	login := []byte("pass=" + account.Stamp)
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO account (id, username, password_hash, stamp) VALUES (1, ?, ?, ?)`, []any{account.Username, account.PasswordHash, account.Stamp}},
		{`INSERT INTO sessions (token, data, expiry) VALUES ('phone', ?, julianday('now', '+1 hour'))`, []any{login}},
		{`INSERT INTO sessions (token, data, expiry, sign_in_id, method, stamp, issuer, subject) VALUES ('laptop', ?, julianday('now', '+1 hour'), 'stale-id', 'oidc', ?, ?, 'Ivy')`, []any{login, account.Stamp, oidcIssuer}},
		{`INSERT INTO sessions (token, data, expiry) VALUES ('lapsed', ?, julianday('now', '-1 hour'))`, []any{login}},
	} {
		if _, err := db.ExecContext(ctx, statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	upload := filepath.Join(data, "uploads", "token", "notes.txt")
	if err := os.MkdirAll(filepath.Dir(upload), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(upload, []byte("an upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	return account.Stamp
}

func openControl(t *testing.T, dir string) *control.SQLite {
	t.Helper()
	store, err := control.OpenSQLite(t.Context(), filepath.Join(dir, control.FileName))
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

func TestASingleUserFolderMovesIntoAUserFolderWithItsAccountSignInsAndFiles(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	stamp := legacyFolder(t, data)
	store := openControl(t, data)

	migration, err := MigrateLegacy(ctx, data, history.Options{}, store, rebind)
	if err != nil {
		t.Fatal(err)
	}
	if migration.User == "" || migration.Username != "ivy" || migration.Sessions != 2 {
		t.Fatalf("the migration reported %+v, want ivy with her two live sign-ins", migration)
	}
	dir := Dir(data, migration.User)
	for _, moved := range []string{DatabaseName, history.KeyFileName, filepath.Join("uploads", "token", "notes.txt")} {
		if _, err := os.Stat(filepath.Join(data, moved)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still in the data folder: %v", moved, err)
		}
		if _, err := os.Stat(filepath.Join(dir, moved)); err != nil {
			t.Errorf("%s did not reach the user folder: %v", moved, err)
		}
	}

	policy, err := auth.NewOIDCPolicy(oidcIssuer, "", "")
	if err != nil {
		t.Fatal(err)
	}
	accounts := auth.New(store, auth.Options{OIDC: policy})
	holder, _, err := accounts.SignIn(ctx, auth.Credentials{Username: "ivy", Password: legacyPassword})
	if err != nil || holder.UserID != migration.User || holder.Role != control.Admin {
		t.Fatalf("ivy signed in as %+v %v, want the admin who owns the moved folder", holder, err)
	}
	for _, token := range []string{"phone", "laptop"} {
		session, err := accounts.Resume(ctx, token, auth.Pass(stamp))
		if err != nil || session.UserID != migration.User {
			t.Fatalf("the %s sign-in after the move gave %+v %v, want it kept", token, session, err)
		}
	}
	if data, found, err := store.Logins().FindCtx(ctx, "phone"); err != nil || !found || !strings.HasPrefix(string(data), "user="+migration.User+";") {
		t.Fatalf("the phone's login data is %q %v %v, want it bound to ivy", data, found, err)
	}
	if _, err := accounts.Resume(ctx, "lapsed", auth.Pass(stamp)); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("the lapsed sign-in gave %v, want it left behind", err)
	}
	if session, err := accounts.CheckSession(ctx, auth.SessionID("laptop")); err != nil || session.Method != domain.OIDC {
		t.Fatalf("the provider sign-in lost its id or method: %+v %v", session, err)
	}
	if user, err := store.IdentityUser(ctx, oidcIssuer, "Ivy"); err != nil || user != migration.User {
		t.Fatalf("the provider identity links to %+v %v, want ivy", user, err)
	}
	if first, err := store.Meta(ctx, auth.FirstUserMeta); err != nil || first != migration.User {
		t.Fatalf("the first user meta is %q %v", first, err)
	}

	config := Config{Log: zerolog.Nop(), Session: accounts.SessionOf}
	runtime, err := config.Open(ctx, migration.User, dir)
	if err != nil {
		t.Fatal(err)
	}
	networks, err := runtime.Store.Networks(ctx)
	if err != nil || len(networks) != 1 || networks[0].Config.Secrets.AccountPassword != "sealed with the old key" {
		t.Fatalf("the moved database gave %d networks %v, want the network with its credential", len(networks), err)
	}
	if legacy, err := runtime.Store.LegacyAccount(ctx); err != nil || legacy.Found {
		t.Fatalf("the tenant kept the old account: %+v %v", legacy, err)
	}
	if err := runtime.Close(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}

	if again, err := MigrateLegacy(ctx, data, history.Options{}, store, rebind); err != nil || again != (Migration{}) {
		t.Fatalf("a second start migrated again: %+v %v", again, err)
	}
	if err := os.WriteFile(filepath.Join(data, DatabaseName), []byte("restored by hand"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateLegacy(ctx, data, history.Options{}, store, rebind); !errors.Is(err, ErrBothLayouts) {
		t.Fatalf("a restored single-user database gave %v, want ErrBothLayouts", err)
	}
}

func TestAnInterruptedMoveFinishesOnTheNextStart(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	legacyFolder(t, data)
	store := openControl(t, data)
	const user = "0123456789abcdef"
	if err := store.SetMeta(ctx, auth.FirstUserMeta, user); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(Dir(data, user), "uploads")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateLegacy(ctx, data, history.Options{}, store, rebind); err == nil {
		t.Fatal("the move went through over an existing uploads folder")
	}
	if state, err := store.Meta(ctx, LegacyStateMeta); err != nil || state != movingState {
		t.Fatalf("the interrupted move left state %q %v, want moving", state, err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	migration, err := MigrateLegacy(ctx, data, history.Options{}, store, rebind)
	if err != nil || migration.User != user {
		t.Fatalf("the next start gave %+v %v, want the move finished for %s", migration, err, user)
	}
	if state, err := store.Meta(ctx, LegacyStateMeta); err != nil || state != doneState {
		t.Fatalf("the finished move left state %q %v", state, err)
	}
	users, err := store.Users(ctx)
	if err != nil || len(users) != 1 || users[0].ID != user {
		t.Fatalf("after resuming there are users %+v %v, want ivy once", users, err)
	}
	if _, err := os.Stat(filepath.Join(Dir(data, user), "uploads", "token", "notes.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderWithoutASingleUserDatabaseStaysAsItIs(t *testing.T) {
	data := t.TempDir()
	store := openControl(t, data)
	migration, err := MigrateLegacy(t.Context(), data, history.Options{}, store, rebind)
	if err != nil || migration != (Migration{}) {
		t.Fatalf("an empty folder gave %+v %v", migration, err)
	}
	if entries, err := os.ReadDir(data); err != nil || len(entries) != 3 {
		t.Fatalf("an empty folder now holds %v %v, want only auth.db and its journals", entries, err)
	}
}
