package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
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

type pause struct {
	control.LoginStore
	found, deleting atomic.Pointer[stop]
}

type stop struct{ reached, leave chan struct{} }

func hold(at *atomic.Pointer[stop]) *stop {
	s := &stop{make(chan struct{}), make(chan struct{})}
	at.Store(s)
	return s
}

func (s *stop) arrive(t *testing.T) {
	t.Helper()
	select {
	case <-s.reached:
	case <-time.After(waitLimit):
		t.Fatal("no request reached the login store")
	}
}

func wait(ctx context.Context, at *atomic.Pointer[stop]) {
	if s := at.Swap(nil); s != nil {
		close(s.reached)
		select {
		case <-s.leave:
		case <-ctx.Done():
		}
	}
}

func (p *pause) FindCtx(ctx context.Context, token string) ([]byte, bool, error) {
	data, found, err := p.LoginStore.FindCtx(ctx, token)
	wait(ctx, &p.found)
	return data, found, err
}

func (p *pause) DeleteCtx(ctx context.Context, token string) error {
	wait(ctx, &p.deleting)
	return p.LoginStore.DeleteCtx(ctx, token)
}

func TestARefusalDuringAPasswordChangeKeepsTheRenewedSignIn(t *testing.T) {
	const signIn = `{"username":"silt","password":"correct horse","rememberMe":true,"lasting":true}`
	const change = `{"currentPassword":"correct horse","newPassword":"another password"}`
	for name, race := range map[string]func(*testing.T, *pause, func() answer, func() answer) (renewal, refusal answer){
		"answered after the new cookie": func(t *testing.T, logins *pause, renew, ask func() answer) (answer, answer) {
			t.Helper()
			held := hold(&logins.found)
			refused := later(ask)
			held.arrive(t)
			renewal := renew()
			close(held.leave)
			return renewal, <-refused
		},
		"answered before the new cookie": func(t *testing.T, logins *pause, renew, ask func() answer) (answer, answer) {
			t.Helper()
			held := hold(&logins.deleting)
			renewed := later(renew)
			held.arrive(t)
			refusal := ask()
			close(held.leave)
			return <-renewed, refusal
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			store, err := history.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
			parts := newParts(t, store, bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming}), fstest.MapFS{})
			logins := &pause{LoginStore: parts.Logins}
			parts.Logins = logins
			server := httptest.NewServer(parts.serve(Config{}))
			t.Cleanup(server.Close)
			device := newBrowser(t, server, "/")
			device.expect("creating the account", http.MethodPost, "api/auth/setup", signIn, http.StatusCreated)
			site, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			held := func() string { return auth.SessionID(device.client.Jar.Cookies(site)[0].Value) }
			retired := held()
			if err := store.SavePushDevice(ctx, domain.PushDevice{Endpoint: "https://push.test/phone", SessionID: retired}, 1, 5); err != nil {
				t.Fatal(err)
			}

			send := func(method, path, body string) func() answer {
				return func() answer {
					got, err := device.send(method, path, body)
					if err != nil {
						got.body = err.Error()
					}
					return got
				}
			}
			renewal, refusal := race(t, logins, send(http.MethodPut, "api/auth/password", change), send(http.MethodGet, "api/auth/me", ""))
			if renewal.status != http.StatusOK || len(renewal.cookies) != 1 {
				t.Fatalf("the password change answered %d %s with %d cookies", renewal.status, renewal.body, len(renewal.cookies))
			}
			if refusal.status != http.StatusUnauthorized || len(refusal.cookies) != 0 {
				t.Fatalf("the request with the retired cookie answered %d %s with the cookies %v, want 401 and none", refusal.status, refusal.body, refusal.cookies)
			}
			device.expect("the device after the password change", http.MethodGet, "api/auth/me", "", http.StatusOK)
			if devices, err := store.PushDevices(ctx); err != nil || len(devices) != 1 || devices[0].SessionID != held() {
				t.Fatalf("alerts go to %+v (%v), want the renewed sign-in", devices, err)
			}
			if _, err := parts.control.Session(ctx, retired); !errors.Is(err, control.ErrNotFound) {
				t.Fatalf("the retired sign-in is still saved: %v", err)
			}
			device.expect("signing out", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
			if devices, err := store.PushDevices(ctx); err != nil || len(devices) != 0 {
				t.Fatalf("alerts still go to %+v after signing out (%v)", devices, err)
			}
		})
	}
}

func later(call func() answer) <-chan answer {
	done := make(chan answer, 1)
	go func() {
		defer close(done)
		select {
		case done <- call():
		default:
		}
	}()
	return done
}

func TestARefusedSignInLeavesNothingOnTheServer(t *testing.T) {
	ctx := t.Context()
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
	parts := newParts(t, store, bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming}), fstest.MapFS{})
	handler := parts.serve(Config{})
	cookie := setUp(t, handler, "/")
	id := auth.SessionID(cookie.Value)
	session, err := parts.control.Session(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := parts.control.ReplacePassword(ctx, control.PasswordChange{User: session.User.ID, From: session.Stamp, Hash: "hash", Stamp: "stamp", KeepSession: id}); err != nil || !changed {
		t.Fatalf("replacing the password: %t, %v", changed, err)
	}
	response := httptest.NewRecorder()
	signedIn{next: handler, cookie: cookie}.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/auth/me", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("a renewal that never finished answered %d, want 401", response.Code)
	}
	if _, err := parts.control.Session(ctx, id); !errors.Is(err, control.ErrNotFound) {
		t.Fatalf("a renewal that never finished is still saved: %v", err)
	}
}
