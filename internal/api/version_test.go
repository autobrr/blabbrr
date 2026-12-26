package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/compat"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

type clientWrites struct {
	control.ControlStore
	saved   []string
	failure error
}

func (c *clientWrites) SetSessionClient(ctx context.Context, id, client string) error {
	c.saved = append(c.saved, client)
	if c.failure != nil {
		return c.failure
	}
	return c.ControlStore.SetSessionClient(ctx, id, client)
}

func startVersioned(t *testing.T, version string) (*httptest.Server, *fixture, *clientWrites) {
	t.Helper()
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	parts := newParts(t, store, bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming}), fstest.MapFS{})
	writes := &clientWrites{ControlStore: parts.control}
	parts.control = writes
	parts.accounts(auth.Options{})
	server := httptest.NewServer(parts.serve(Config{Version: version}))
	t.Cleanup(server.Close)
	return server, parts, writes
}

func TestOnlySignedInClientsLearnTheServerVersion(t *testing.T) {
	const version = "0.3.1-nightly.20261218153000+8d548ba"
	server, _, _ := startVersioned(t, version)
	visitor := newBrowser(t, server, "/")
	minimum := compat.Read().MinimumClient
	for _, state := range []string{"before setup", "after setup"} {
		var check map[string]any
		signIn := newBrowser(t, server, "/").expect("the sign-in check "+state, http.MethodGet, "api/auth/check-setup", "", http.StatusOK)
		if err := json.Unmarshal([]byte(signIn), &check); err != nil || check["minimumClientVersion"] != minimum {
			t.Fatalf("the sign-in check %s said %s %v, want the minimum client version %s", state, signIn, err, minimum)
		}
		if strings.Contains(signIn, "nightly") || check["version"] != nil || check["features"] != nil {
			t.Fatalf("the sign-in check %s gave away the server version or features: %s", state, signIn)
		}
		newBrowser(t, server, "/").expect("the version without a session "+state, http.MethodGet, "api/version", "", http.StatusUnauthorized)
		if state == "before setup" {
			visitor.expect("creating the account", http.MethodPost, "api/auth/setup", owner, http.StatusCreated)
		}
	}
	var got map[string]any
	reply := visitor.expect("the version", http.MethodGet, "api/version", "", http.StatusOK)
	if err := json.Unmarshal([]byte(reply), &got); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile("../compat/compat.json")
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Features []any `json:"features"`
	}
	if err := json.Unmarshal(file, &listed); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"version": version, "minimumClientVersion": minimum, "features": listed.Features}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the version said %s, want %v", reply, want)
	}
}

func TestTheNewestClientVersionIsKeptWithTheSignIn(t *testing.T) {
	server, parts, writes := startVersioned(t, "dev")
	desktop, phone := newBrowser(t, server, "/"), newBrowser(t, server, "/")
	desktop.expect("creating the account", http.MethodPost, "api/auth/setup", owner, http.StatusCreated)
	phone.expect("signing in on the phone", http.MethodPost, "api/auth/login", owner, http.StatusOK)
	silt, err := parts.Accounts.Find(t.Context(), "silt")
	if err != nil {
		t.Fatal(err)
	}
	want := func(when string, clients ...string) {
		t.Helper()
		got, err := parts.Accounts.Clients(t.Context())
		if err != nil || !slices.Equal(got[silt.ID], clients) {
			t.Fatalf("%s the clients are %q %v, want %q", when, got[silt.ID], err, clients)
		}
	}
	report := func(from browser, client string) {
		t.Helper()
		from.expect("a request from "+client, http.MethodGet, "api/auth/me", "", http.StatusOK, clientHeader, client)
	}
	want("before any client names itself")

	for _, malformed := range []string{
		"", "rune", "rune/", "/1.2.0", "Rune/1.2.0", "rune/1.2", "rune/v1.2.0", "rune/1.2.0 (linux)", "rune/1.2.0, phone/1.2.0",
		"rune/01.2.3", "rune/1.2.3-", "rune/1.2.3-01", "rune/1.2.3-a..b", "rune/1.2.3+.", "rune/1.2.3+a+b",
		"rune/1.2.0-" + strings.Repeat("a", longestClient), strings.Repeat("a", 17) + "/1.2.0",
	} {
		report(desktop, malformed)
	}
	want("after malformed names")

	writes.failure = errors.New("the disk is full")
	report(desktop, "rune/1.2.0")
	writes.failure = nil
	writes.saved = nil

	const nightly = "rune/1.2.1-nightly.20261218153000+8d548ba"
	for _, client := range []string{"rune/1.2.0", "rune/1.2.0", nightly, nightly, "", "rune/dev", nightly} {
		report(desktop, client)
	}
	report(phone, "phone/1.2.0")
	want("after an update", "phone/1.2.0", nightly)
	if saved := []string{"rune/1.2.0", nightly, "rune/dev", nightly, "phone/1.2.0"}; !slices.Equal(writes.saved, saved) {
		t.Fatalf("the server saved %q, want one write per change: %q", writes.saved, saved)
	}

	desktop.expect("signing out", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
	want("after the desktop signed out", "phone/1.2.0")
}
