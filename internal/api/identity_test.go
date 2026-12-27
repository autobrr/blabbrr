package api

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

func userIDIn(t *testing.T, name, reply string) string {
	t.Helper()
	var holder struct {
		UserID string `json:"userId"`
	}
	if err := json.Unmarshal([]byte(reply), &holder); err != nil {
		t.Fatalf("%s said %s: %v", name, reply, err)
	}
	return holder.UserID
}

func TestEveryAuthenticatedReplyNamesTheSameUser(t *testing.T) {
	users := startTwoUsers(t)
	if users.adaID == "" || users.adaID == users.brynID {
		t.Fatalf("ada is %q and bryn is %q, want two IDs", users.adaID, users.brynID)
	}
	same := func(name, want, reply string) {
		t.Helper()
		if got := userIDIn(t, name, reply); got != want {
			t.Errorf("%s named user %q, want %q", name, got, want)
		}
	}
	ada := newBrowser(t, users.server, "/")
	const me = "api/auth/me"
	same("a new sign-in", users.adaID, ada.expect("ada signs in again", http.MethodPost, "api/auth/login", `{"username":"ada","password":"ada's password"}`, http.StatusOK))
	same("a restored session", users.adaID, ada.expect("ada returns", http.MethodGet, me, "", http.StatusOK))
	same("the session from setup", users.adaID, users.ada.expect("ada returns to the first browser", http.MethodGet, me, "", http.StatusOK))
	same("a password change", users.brynID, users.bryn.expect("bryn changes their password", http.MethodPut, "api/auth/password", `{"currentPassword":"bryn's password","newPassword":"bryn's new password"}`, http.StatusOK))
	same("the renewed session", users.brynID, users.bryn.expect("bryn returns", http.MethodGet, me, "", http.StatusOK))
}

func TestSetupNamesTheUserItCreated(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming})
	server := httptest.NewServer(newParts(t, store, chat, fstest.MapFS{}).serve(Config{}))
	t.Cleanup(server.Close)
	visitor := newBrowser(t, server, "/")
	created := userIDIn(t, "setup", visitor.expect("creating the account", http.MethodPost, "api/auth/setup", `{"username":"ada","password":"ada's password"}`, http.StatusCreated))
	if created == "" {
		t.Fatal("setup named no user")
	}
	if got := userIDIn(t, "me", visitor.expect("asking who is signed in", http.MethodGet, "api/auth/me", "", http.StatusOK)); got != created {
		t.Fatalf("me named user %q, setup named %q", got, created)
	}
}

func TestRepliesWithoutASessionNameNoUser(t *testing.T) {
	users := startTwoUsers(t)
	stranger := newBrowser(t, users.server, "/")
	for name, reply := range map[string]string{
		"check-setup": stranger.expect("asking whether to set up", http.MethodGet, "api/auth/check-setup", "", http.StatusOK),
		"me":          stranger.expect("asking who is signed in", http.MethodGet, "api/auth/me", "", http.StatusUnauthorized),
		"login":       stranger.expect("a wrong password", http.MethodPost, "api/auth/login", `{"username":"ada","password":"not ada's password"}`, http.StatusUnauthorized),
	} {
		if strings.Contains(reply, "userId") || strings.Contains(reply, users.adaID) {
			t.Errorf("%s said %s to a stranger", name, reply)
		}
	}
}

func TestAReusedUsernameGetsANewID(t *testing.T) {
	users := startTwoUsers(t)
	const login = `{"username":"bryn","password":"bryn's password"}`
	if _, err := users.accounts.DeleteUser(t.Context(), "bryn"); err != nil {
		t.Fatal(err)
	}
	if _, err := users.accounts.AddUser(t.Context(), auth.Credentials{Username: "bryn", Password: "bryn's password"}, control.Member); err != nil {
		t.Fatal(err)
	}
	next := newBrowser(t, users.server, "/")
	if got := userIDIn(t, "the next bryn", next.expect("the next bryn signs in", http.MethodPost, "api/auth/login", login, http.StatusOK)); got == "" || got == users.brynID {
		t.Fatalf("the next bryn has ID %q, the deleted bryn had %q", got, users.brynID)
	}
}
