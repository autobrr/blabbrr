package api

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

const day = 24 * time.Hour

func TestOnlyANativeClientGetsALastingSignIn(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	parts := newParts(t, store, bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming}), fstest.MapFS{})
	start := time.Now()
	var elapsed atomic.Int64
	parts.accounts(auth.Options{Now: func() time.Time { return start.Add(time.Duration(elapsed.Load())) }})
	server := httptest.NewServer(parts.serve(Config{}))
	t.Cleanup(server.Close)

	const login = "api/auth/login"
	remembered := func(password string) string {
		return `{"username":"silt","password":"` + password + `","rememberMe":true}`
	}
	asks := func(password string) string {
		return `{"username":"silt","password":"` + password + `","rememberMe":true,"lasting":true}`
	}
	signIn := func(device browser, path, body string, headers ...string) {
		t.Helper()
		got := device.call(http.MethodPost, path, body, headers...)
		if (got.status != http.StatusOK && got.status != http.StatusCreated) || len(got.cookies) != 1 {
			t.Fatalf("%s answered %d %s", path, got.status, got.body)
		}
		if age := got.cookies[0].MaxAge; age <= 0 || age > math.MaxInt32 {
			t.Fatalf("the cookie lasts %d seconds, want a positive number that fits 32 bits", age)
		}
	}
	ends := func(name string, device browser, lasts bool) {
		t.Helper()
		defer elapsed.Store(0)
		for _, after := range []time.Duration{29 * day, 31 * day, 366 * day} {
			elapsed.Store(int64(after))
			want := http.StatusOK
			if after > 30*day && !lasts {
				want = http.StatusUnauthorized
			}
			if got := device.call(http.MethodGet, "api/auth/me", ""); got.status != want {
				t.Fatalf("%s answered %d after %d days, want %d", name, got.status, after/day, want)
			}
		}
	}

	first := newBrowser(t, server, "/")
	signIn(first, "api/auth/setup", `{"username":"silt","password":"correct horse","lasting":true}`)
	ends("a native client that created the account", first, true)

	for name, tc := range map[string]struct {
		body    string
		headers []string
		lasts   bool
	}{
		"a native client that asks":                          {asks("correct horse"), nil, true},
		"a native client that does not ask":                  {remembered("correct horse"), nil, false},
		"a browser that asks":                                {asks("correct horse"), []string{"Origin", server.URL, "Sec-Fetch-Site", "same-origin"}, false},
		"a browser that asks without fetch metadata":         {asks("correct horse"), []string{"Origin", server.URL}, false},
		"a browser that asks without an origin":              {asks("correct horse"), []string{"Sec-Fetch-Site", "same-origin"}, false},
		"a browser that asks under the name of a phone":      {asks("correct horse"), []string{"Origin", server.URL, clientHeader, "ios/1.2.0"}, false},
		"a native client that asks without naming a version": {asks("correct horse"), []string{clientHeader, ""}, true},
	} {
		device := newBrowser(t, server, "/")
		signIn(device, login, tc.body, tc.headers...)
		ends(name, device, tc.lasts)
	}

	brief := newBrowser(t, server, "/")
	brief.expect("signing in without staying signed in", http.MethodPost, login, `{"username":"silt","password":"correct horse","lasting":true}`, http.StatusOK)
	ends("a native client that asks but does not stay signed in", brief, false)

	reused := newBrowser(t, server, "/")
	signIn(reused, login, asks("correct horse"))
	signIn(reused, login, remembered("correct horse"))
	ends("a sign-in that replaced a lasting one without asking", reused, false)

	phone, laptop := newBrowser(t, server, "/"), newBrowser(t, server, "/")
	signIn(phone, login, asks("correct horse"))
	phone.expect("changing the password on the phone", http.MethodPut, "api/auth/password", `{"currentPassword":"correct horse","newPassword":"another password"}`, http.StatusOK)
	first.expect("another lasting sign-in after the change", http.MethodGet, "api/auth/me", "", http.StatusUnauthorized)
	signIn(laptop, login, remembered("another password"))
	ends("the phone that changed the password", phone, true)

	signIn(laptop, login, asks("another password"))
	signIn(laptop, login, remembered("another password"))
	laptop.expect("changing the password in the browser", http.MethodPut, "api/auth/password", `{"currentPassword":"another password","newPassword":"a third password"}`, http.StatusOK)
	phone.expect("the phone after the change in the browser", http.MethodGet, "api/auth/me", "", http.StatusUnauthorized)
	ends("the browser that changed the password", laptop, false)

	signIn(phone, login, asks("a third password"))
	phone.expect("signing out", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
	phone.expect("the phone after signing out", http.MethodGet, "api/auth/me", "", http.StatusUnauthorized)
}
