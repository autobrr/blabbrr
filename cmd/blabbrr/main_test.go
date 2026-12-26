package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
	"github.com/s0up4200/blabbrr/internal/tenant"
)

// openAccounts opens the users of the data folder until the test ends.
func openAccounts(t *testing.T, data string, options auth.Options) *auth.Accounts {
	t.Helper()
	store, err := control.OpenSQLite(t.Context(), filepath.Join(data, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return auth.New(store, options)
}

// ownDir is the folder of the data folder's only user, or of the first user
// to sign up.
func ownDir(t *testing.T, data string) string {
	t.Helper()
	store, err := control.OpenSQLite(t.Context(), filepath.Join(data, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	id, err := tenantOf(t.Context(), store, "")
	if err = errors.Join(err, store.Close()); err != nil {
		t.Fatal(err)
	}
	return tenant.Dir(data, id)
}

// userDatabase is the history database of username, ready to open.
func userDatabase(t *testing.T, data, username string) string {
	t.Helper()
	user, err := openAccounts(t, data, auth.Options{}).Find(t.Context(), username)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tenant.Dir(data, user.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	return tenant.Database(data, user.ID)
}

func runBlabbrr(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	command := rootCommand()
	var out bytes.Buffer
	command.SetIn(strings.NewReader(stdin))
	command.SetOut(&out)
	command.SetErr(&out)
	command.SetArgs(args)
	err := command.ExecuteContext(t.Context())
	return out.String(), err
}

func TestTheUserCommandsAddUsersResetTheirPasswordsAndDeleteThem(t *testing.T) {
	data := t.TempDir()
	if out, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", "silt", "--password", "correct horse"); err != nil || !strings.Contains(out, `admin "silt"`) {
		t.Fatalf("create-user said %q %v, want the first user as an admin", out, err)
	}
	if _, err := runBlabbrr(t, "someone\nanother password\n", "change-password", "--data-dir", data); err == nil {
		t.Fatal("change-password for a name that is not a user went through")
	}
	if out, err := runBlabbrr(t, "silt\nanother password\n", "change-password", "--data-dir", data); err != nil {
		t.Fatalf("change-password with typed answers said %q %v", out, err)
	}
	if _, err := runBlabbrr(t, "", "change-password", "--data-dir", data, "--username", "silt", "--new-password", "short"); err == nil {
		t.Fatal("change-password took a password shorter than 8 characters")
	}
	if out, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", "ivy", "--password", "ivy's password"); err != nil || !strings.Contains(out, `user "ivy"`) {
		t.Fatalf("a second create-user said %q %v, want a plain user", out, err)
	}
	if out, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", "silt", "--password", "correct horse"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a repeated username said %q %v, want a refusal", out, err)
	}
	if _, err := runBlabbrr(t, "", "change-password", "--data-dir", data, "--new-password", "a third password"); err == nil || !strings.Contains(err.Error(), "--username") {
		t.Fatalf("change-password without a name on a server with two users gave %v, want it to ask for --username", err)
	}
	out, err := runBlabbrr(t, "", "list-users", "--data-dir", data)
	if err != nil || !strings.Contains(out, "silt") || !strings.Contains(out, "ivy") {
		t.Fatalf("list-users said %q %v", out, err)
	}
	accounts := openAccounts(t, data, auth.Options{})
	if _, _, err := accounts.SignIn(t.Context(), auth.Credentials{Username: "silt", Password: "another password"}); err != nil {
		t.Fatalf("the new password does not sign in: %v", err)
	}
	ivy := userDatabase(t, data, "ivy")
	if _, err := runBlabbrr(t, "", "delete-user", "--data-dir", data, "ivy"); err == nil {
		t.Fatal("delete-user went through without --yes")
	}
	if _, err := runBlabbrr(t, "", "delete-user", "--data-dir", data, "ivy", "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(ivy)); !os.IsNotExist(err) {
		t.Fatalf("the deleted user's folder is still there: %v", err)
	}
	if _, err := accounts.Find(t.Context(), "ivy"); !errors.Is(err, auth.ErrNoUser) {
		t.Fatalf("the deleted user is still found: %v", err)
	}
}

func TestServeOnATakenPortSaysSoOnceAndIsNeverReady(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	output, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	args, stderr := os.Args, os.Stderr
	defer func() { os.Args, os.Stderr = args, stderr }()
	os.Args, os.Stderr = []string{"blabbrr", "serve", "--data-dir", t.TempDir(), "--listen", taken.Addr().String()}, output

	code := execute()
	printed, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if said := string(printed); code != 1 || strings.Count(said, taken.Addr().String()+": bind") != 1 || strings.Contains(said, "web client ready") {
		t.Fatalf("serve on a taken port ended with %d and said %s", code, said)
	}
}

func TestServeRefusesABaseURLThatIsNotAPath(t *testing.T) {
	if _, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--base-url", "https://example.invalid/blabbrr"); err == nil || !strings.Contains(err.Error(), "base URL") {
		t.Fatalf("serve with a full URL as the base gave %v, want a refusal before it starts", err)
	}
}

func TestDataDirectoryUsesOnlyTheDoubleUnderscorePrefixAndFlagsWin(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("SNUG_DATA_DIR", t.TempDir())
	t.Setenv("BLABBRR_DATA_DIR", t.TempDir())
	t.Setenv("BLABBRR_SERVICE_HOST", "192.0.2.1")
	t.Setenv("BLABBRR_SERVICE_PORT", "7478")
	t.Setenv("BLABBRR_PORT", "tcp://192.0.2.1:7478")
	create := []string{"create-user", "--username", "owner", "--password", "local test only"}
	for _, test := range []struct{ env, dir string }{{"", "data"}, {"custom", "custom"}} {
		t.Setenv("BLABBRR__DATA_DIR", test.env)
		if _, err := runBlabbrr(t, "", create...); err != nil {
			t.Fatal(err)
		}
		if _, err := runBlabbrr(t, "", append(create, "--data-dir", test.dir)...); err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("expected the account in %q, got %v", test.dir, err)
		}
	}
	if _, err := runBlabbrr(t, "", append(create, "--data-dir", t.TempDir())...); err != nil {
		t.Fatalf("explicit --data-dir should select an empty directory: %v", err)
	}
}

func TestAnUploadLimitThatIsNotAWholeNumberOfMegabytesStopsTheServer(t *testing.T) {
	for _, row := range []struct {
		typed string
		want  int64
	}{{"25", 25 << 20}, {"0", 0}, {" 100 ", 100 << 20}, {"1048576", 1 << 40}} {
		if limit, err := uploadLimit(row.typed); err != nil || limit != row.want {
			t.Errorf("uploadLimit(%q) = %d (%v), want %d bytes", row.typed, limit, err, row.want)
		}
	}
	for _, typed := range []string{"", "1.5", "25MB", "-1", "1048577", "ten"} {
		if limit, err := uploadLimit(typed); err == nil {
			t.Errorf("uploadLimit(%q) = %d, want it refused", typed, limit)
		}
	}
	if out, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--upload-limit", "-1"); err == nil || !strings.Contains(err.Error(), "upload limit") {
		t.Fatalf("serve with a negative limit said %q %v, want it to stop and say why", out, err)
	}
	t.Setenv("BLABBRR__UPLOAD_LIMIT", "25MB")
	if out, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir()); err == nil || !strings.Contains(err.Error(), `"25MB"`) {
		t.Fatalf("serve with BLABBRR__UPLOAD_LIMIT=25MB said %q %v, want it to stop and name the value", out, err)
	}
}

func TestOIDCRequiresThePublicCallbackUnderTheBasePath(t *testing.T) {
	t.Setenv("BLABBRR__OIDC_ENABLED", "true")
	t.Setenv("BLABBRR__OIDC_ISSUER", "https://login.example.test")
	t.Setenv("BLABBRR__OIDC_CLIENT_ID", "chat")
	t.Setenv("BLABBRR__OIDC_CLIENT_SECRET", "fixture")
	t.Setenv("BLABBRR__OIDC_REDIRECT_URL", "https://chat.example.test/api/auth/oidc/callback")
	if _, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--base-url", "/chat/", "--listen", "invalid"); err == nil || !strings.Contains(err.Error(), "redirect URL") {
		t.Fatal("wrong public callback was not refused at startup")
	}
}

func TestOIDCStartupPolicy(t *testing.T) {
	t.Setenv("BLABBRR__OIDC_ISSUER", "https://login.example.test")
	t.Setenv("BLABBRR__OIDC_CLIENT_ID", "chat")
	t.Setenv("BLABBRR__OIDC_CLIENT_SECRET", "direct-fixture")
	t.Setenv("BLABBRR__OIDC_REDIRECT_URL", "https://chat.example.test/api/auth/oidc/callback")
	t.Setenv("BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN", "true")
	for _, test := range []struct {
		flags []string
		want  string
	}{
		{nil, "oidc-enabled"},
		{[]string{"--oidc-enabled", "--oidc-allowed-email=a@example.test", "--oidc-allowed-subject=A"}, "only one"},
		{[]string{"--oidc-enabled", "--public-url=https://other.example.test/"}, "redirect URL"},
		{[]string{"--oidc-enabled", "--oidc-client-id="}, "client ID"},
		{[]string{"--oidc-enabled", "--oidc-client-secret="}, "client secret"},
		{[]string{"--oidc-enabled", "--oidc-issuer="}, "issuer"},
		{[]string{"--oidc-enabled", "--oidc-redirect-url="}, "redirect URL"},
	} {
		args := []string{"serve", "--data-dir", t.TempDir(), "--listen", "invalid"}
		out, err := runBlabbrr(t, "", append(args, test.flags...)...)
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(out, "direct-fixture") {
			t.Errorf("expected a safe startup refusal naming %s", test.want)
		}
	}
	t.Setenv("BLABBRR__OIDC_ENABLED", "true")
	file := filepath.Join(t.TempDir(), "mounted")
	t.Setenv("BLABBRR__OIDC_CLIENT_SECRET_FILE", file)
	for _, contents := range []string{"", " \n"} {
		if contents != "" {
			if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--listen", "invalid"); err == nil || !strings.Contains(err.Error(), "secret file") {
			t.Fatal("configured file must take precedence even when missing or empty")
		}
	}
}

func TestPasswordlessStartupAndConsoleRecovery(t *testing.T) {
	data := t.TempDir()
	t.Setenv("BLABBRR__DATA_DIR", data)
	t.Setenv("BLABBRR__OIDC_ENABLED", "true")
	t.Setenv("BLABBRR__OIDC_ISSUER", "http://127.0.0.1:1")
	t.Setenv("BLABBRR__OIDC_CLIENT_ID", "chat")
	t.Setenv("BLABBRR__OIDC_CLIENT_SECRET", "fixture")
	t.Setenv("BLABBRR__OIDC_REDIRECT_URL", "http://127.0.0.1:7478/api/auth/oidc/callback")
	if _, err := runBlabbrr(t, "", "create-user", "--username", "visitor", "--password", "wrong person"); err == nil {
		t.Fatal("create-user claimed a fresh OIDC installation")
	}
	ctx := t.Context()
	open := func() *history.Store {
		t.Helper()
		store, err := history.Open(ctx, userDatabase(t, data, "blabbrr"))
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	start := func() {
		t.Helper()
		if _, err := runBlabbrr(t, "", "serve", "--listen", "invalid"); err == nil || !strings.Contains(err.Error(), "missing port") {
			t.Fatalf("server did not reach listen with discovery unavailable: %v", err)
		}
	}
	start()
	store := open()
	if err := seedDemo(ctx, store, simnet.NewCorpus(demoSeed), "127.0.0.1:1", "silt", 51, false); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMentionWords(ctx, []string{"maple"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	start()
	t.Setenv("BLABBRR__OIDC_ENABLED", "false")
	start()
	out, err := runBlabbrr(t, "a local password\n", "change-password")
	if err != nil || !strings.Contains(out, `"blabbrr"`) {
		t.Fatalf("recovery without a username: %q, %v", out, err)
	}
	if _, err := runBlabbrr(t, "", "change-password", "--new-password", "another password"); err != nil {
		t.Fatalf("reset without a username: %v", err)
	}
	store = open()
	defer store.Close(ctx)
	accounts := openAccounts(t, data, auth.Options{})
	if _, _, err := accounts.SignIn(ctx, auth.Credentials{Username: "blabbrr", Password: "another password"}); err != nil {
		t.Fatal(err)
	}
	if networks, err := store.Networks(ctx); err != nil || len(networks) != 1 || networks[0].Config.Nick != "silt" || networks[0].Config.Secrets.AccountPassword != demoAccountPass {
		t.Fatalf("lost the saved network or its credentials: %v", err)
	}
	if words, err := store.MentionWords(ctx); err != nil || len(words) != 1 || words[0] != "maple" {
		t.Fatalf("lost mention words: %v", err)
	}
	if head, err := store.Reader().Head(ctx); err != nil || head < 51 {
		t.Fatalf("history after recovery ends at %d: %v", head, err)
	}
}

func TestTheNextFirstUserNeverInheritsADeletedUsersFolder(t *testing.T) {
	data := t.TempDir()
	if _, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", "silt", "--password", "correct horse"); err != nil {
		t.Fatal(err)
	}
	silt := filepath.Dir(userDatabase(t, data, "silt"))
	secret := filepath.Join(silt, "uploads", "private.txt")
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("silt's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The deletion commits, and the process stops before the folder goes.
	if _, err := openAccounts(t, data, auth.Options{}).DeleteUser(t.Context(), "silt"); err != nil {
		t.Fatal(err)
	}
	if next := ownDir(t, data); next == silt {
		t.Fatalf("the next first user would take %s, the deleted user's folder", next)
	}
	if _, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", "ivy", "--password", "ivy's password"); err != nil {
		t.Fatal(err)
	}
	if ivy := filepath.Dir(userDatabase(t, data, "ivy")); ivy == silt {
		t.Fatalf("ivy took the deleted user's folder %s", ivy)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("the interrupted deletion's folder went away before a retry: %v", err)
	}
	if _, err := runBlabbrr(t, "", "delete-user", "--data-dir", data, "ivy", "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(silt); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the retry left the first deleted user's folder behind: %v", err)
	}
}
