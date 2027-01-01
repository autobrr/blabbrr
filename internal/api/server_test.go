package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"github.com/tmaxmax/go-sse"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/simnet"
	"github.com/s0up4200/blabbrr/internal/tenant"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

const (
	waitLimit   = 10 * time.Second
	uploadLimit = 2 << 20
)

var fastTiming = ircconn.Timing{
	Timeout:        2 * time.Second,
	KeepAlive:      4 * time.Second,
	ReconnectDelay: 50 * time.Millisecond,
	InitialBackoff: 20 * time.Millisecond,
	MaxBackoff:     100 * time.Millisecond,
	AuthWait:       300 * time.Millisecond,
	SendInterval:   time.Millisecond,
	StopWait:       time.Second,
	AnswerWait:     300 * time.Millisecond,
}

type rig struct {
	parts    *fixture
	store    *history.Store
	notifier *push.Notifier
	handler  http.Handler
	raw      http.Handler
	chat     *bouncer.Bouncer
	reader   *history.Reader
	irc      *simnet.Server
}

var owner = `{"username":"silt","password":"correct horse"}`

type signedIn struct {
	next   http.Handler
	cookie *http.Cookie
}

func (s signedIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r = r.Clone(r.Context())
	r.AddCookie(s.cookie)
	r.Header.Set("X-Requested-With", "blabbrr-test")
	s.next.ServeHTTP(w, r)
}

// fixture serves one history store and bouncer as the tenant of whoever signs
// in. Its accounts live in auth.db beside the store, so a test that reopens the
// store also finds its users again. The tenant fields are read when the first
// user signs in, so a test can replace them before then.
type fixture struct {
	Parts
	control      control.ControlStore
	registry     *tenant.Registry
	store        *history.Store
	chat         *bouncer.Bouncer
	Notifier     *push.Notifier
	Uploads      *uploads.Store
	Destinations *bouncer.UploadDestinations
	Storage      *capacity.Budget
}

func newParts(t *testing.T, store *history.Store, chat *bouncer.Bouncer, site fs.FS) *fixture {
	t.Helper()
	ctx := t.Context()
	controlStore, err := control.OpenSQLite(ctx, filepath.Join(filepath.Dir(store.KeyFilePath()), control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := controlStore.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &fixture{control: controlStore, store: store, chat: chat}
	f.registry = tenant.NewRegistry(ctx, t.TempDir(), f.open, zerolog.Nop())
	t.Cleanup(func() {
		if err := f.registry.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	f.accounts(auth.Options{})
	pushOptions := push.Options{CheckSession: f.check, Hold: 50 * time.Millisecond}
	if chat != nil {
		pushOptions.DoNotDisturb = chat.DoNotDisturb
	}
	f.Notifier, err = push.New(ctx, store, store.Reader(), zerolog.Nop(), pushOptions)
	if err != nil {
		t.Fatal(err)
	}
	files, err := uploads.Open(filepath.Join(t.TempDir(), "uploads"), uploadLimit)
	if err != nil {
		t.Fatal(err)
	}
	f.Uploads = files
	t.Cleanup(func() {
		if err := files.Close(); err != nil {
			t.Error(err)
		}
	})
	f.Destinations = bouncer.NewUploadDestinations(store, f.check, nil)
	f.Parts = Parts{Tenants: f.registry, Accounts: f.Accounts, Logins: controlStore.Logins(), ExternalUploads: true, UploadLimit: uploadLimit, Web: site, Log: zerolog.Nop()}
	return f
}

// accounts replaces the fixture's accounts with ones that tell its tenants
// about ended sessions and changed passwords.
func (f *fixture) accounts(options auth.Options) *auth.Accounts {
	options.SessionEnded = f.registry.SessionEnded
	options.PasswordChanged = f.registry.PasswordChanged
	f.Accounts = auth.New(f.control, options)
	return f.Accounts
}

func (f *fixture) check(ctx context.Context, id string) (bool, error) {
	_, err := f.Accounts.CheckSession(ctx, id)
	if errors.Is(err, auth.ErrRefused) {
		return false, nil
	}
	return err == nil, err
}

func (f *fixture) open(_ context.Context, user, dir string) (*tenant.Runtime, error) {
	return &tenant.Runtime{
		User: user, Dir: dir, Store: f.store, Chat: f.chat, Notifier: f.Notifier,
		Destinations: f.Destinations, Uploads: f.Uploads, Storage: f.Storage,
		Run:   func(ctx context.Context) error { <-ctx.Done(); return nil },
		Close: func(context.Context) error { return nil },
	}, nil
}

func (f *fixture) serve(config Config) http.Handler { return New(f.Parts, config) }

func setUp(t *testing.T, handler http.Handler, base string) *http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, base+"api/auth/setup", strings.NewReader(owner))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Requested-With", "blabbrr-test")
	handler.ServeHTTP(response, request)
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == SessionCookie {
			return cookie
		}
	}
	t.Fatalf("setting up the account answered %d %s with no session cookie", response.Code, response.Body.String())
	return nil
}

func startRig(t *testing.T, config Config) rig {
	t.Helper()
	return startRigOn(t, config, simnet.Options{}, zerolog.Nop())
}

func startRigOn(t *testing.T, config Config, network simnet.Options, log zerolog.Logger) rig {
	t.Helper()
	r := freshRig(t, config, network, log)
	r.handler = signedIn{next: r.raw, cookie: setUp(t, r.raw, config.Base.Path())}
	return r
}

func freshRig(t *testing.T, config Config, network simnet.Options, log zerolog.Logger) rig {
	t.Helper()
	ctx := t.Context()
	network.Channels = []simnet.ChannelOptions{{Name: "#lounge"}}
	irc, err := simnet.Listen(ctx, "127.0.0.1:0", network)
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	chat := bouncer.New(store, hub.New(), log, bouncer.Options{Timing: fastTiming, Move: bouncer.MoveTiming{Hold: 200 * time.Millisecond}})
	runCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := chat.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})
	site := fstest.MapFS{
		"index.html":      {Data: []byte("<title>blabbrr</title>")},
		"assets/app.js":   {Data: []byte("1")},
		"themes/nord.css": {Data: []byte(`[data-theme="nord"] {}`)},
	}
	parts := newParts(t, store, chat, site)
	parts.Log = log
	raw := parts.serve(config)
	return rig{store: store, notifier: parts.Notifier, parts: parts, raw: raw, chat: chat, reader: store.Reader(), irc: irc}
}

func (r rig) joinLounge(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	_, watching, err := r.chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watching.Close()
	if _, err := r.chat.AddNetwork(ctx, domain.NetworkConfig{Name: "simnet", Address: r.irc.Addr(), Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#lounge"}}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event := <-watching.Events():
			if changed, ok := event.(domain.NetworkChanged); ok && changed.Status.Phase == domain.PhaseReady {
				r.irc.Join("zeph", "#lounge")
				return
			}
		case <-deadline.C:
			t.Fatal("the network never became ready")
		}
	}
}

func TestEveryPrivateRouteTurnsAwayAVisitorWhoHasNotSignedIn(t *testing.T) {
	started := startRig(t, Config{})
	routes, ok := started.raw.(chi.Routes)
	if !ok {
		t.Fatal("the handler does not list its routes, so this test cannot see a new one")
	}
	public := map[string]bool{"GET /api/auth/check-setup": true, "POST /api/auth/setup": true, "POST /api/auth/login": true, "POST /api/auth/logout": true, "GET /uploads/{token}/{name}": true, "HEAD /uploads/{token}/{name}": true}
	checked := 0
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(route, "/")
		if public[method+" "+route] {
			return nil
		}
		path := strings.NewReplacer("{buffer}", "1", "{message}", "1", "{network}", "1").Replace(route)
		response := httptest.NewRecorder()
		answerBy, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		request := httptest.NewRequestWithContext(answerBy, method, path, strings.NewReader("{}"))
		request.Header.Set("X-Requested-With", "blabbrr-test")
		request.Header.Set("Content-Type", "application/json")
		started.raw.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s %s answered %d without a session, want 401", method, route, response.Code)
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 25 {
		t.Fatalf("only %d private routes were checked, so the walk missed some", checked)
	}
}

type browser struct {
	t      *testing.T
	client *http.Client
	server *httptest.Server
	base   string
}

func newBrowser(t *testing.T, server *httptest.Server, base string) browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return browser{t: t, client: &http.Client{Jar: jar, Timeout: waitLimit, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, server: server, base: base}
}

type answer struct {
	status  int
	cookies []*http.Cookie
	body    string
}

func (b browser) call(method, path, body string, headers ...string) answer {
	b.t.Helper()
	got, err := b.send(method, path, body, headers...)
	if err != nil {
		b.t.Fatal(err)
	}
	return got
}

func (b browser) send(method, path, body string, headers ...string) (answer, error) {
	request, err := http.NewRequestWithContext(b.t.Context(), method, b.server.URL+b.base+path, strings.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-Requested-With", "blabbrr-test")
	for pair := range slices.Chunk(headers, 2) {
		if pair[1] == "" {
			request.Header.Del(pair[0])
		} else {
			request.Header.Set(pair[0], pair[1])
		}
	}
	response, err := b.client.Do(request)
	if err != nil {
		return answer{}, err
	}
	defer response.Body.Close()
	read, _ := io.ReadAll(response.Body)
	return answer{status: response.StatusCode, cookies: response.Cookies(), body: string(read)}, nil
}

func (b browser) expect(name, method, path, body string, want int, headers ...string) string {
	b.t.Helper()
	got := b.call(method, path, body, headers...)
	if got.status != want {
		b.t.Fatalf("%s answered %d %s, want %d", name, got.status, got.body, want)
	}
	return got.body
}

func TestTheFirstVisitorCreatesTheAccountAndSignsIn(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming})
	server := httptest.NewServer(newParts(t, store, chat, fstest.MapFS{}).serve(Config{}))
	t.Cleanup(server.Close)
	visitor := newBrowser(t, server, "/")
	const search = "api/search?q=hello"

	if answer := visitor.expect("asking whether to set up", http.MethodGet, "api/auth/check-setup", "", http.StatusOK); !strings.Contains(answer, `"setupRequired":true`) {
		t.Fatalf("a new server said %s, want setupRequired", answer)
	}
	visitor.expect("a search before any account exists", http.MethodGet, search, "", http.StatusUnauthorized)
	visitor.expect("signing in before any account exists", http.MethodPost, "api/auth/login", owner, http.StatusPreconditionRequired)
	visitor.expect("an account with a short password", http.MethodPost, "api/auth/setup", `{"username":"silt","password":"short"}`, http.StatusBadRequest)
	visitor.expect("an account sent as a form", http.MethodPost, "api/auth/setup", "username=silt", http.StatusUnsupportedMediaType, "Content-Type", "application/x-www-form-urlencoded")
	visitor.expect("an account without X-Requested-With", http.MethodPost, "api/auth/setup", owner, http.StatusForbidden, "X-Requested-With", "")
	visitor.expect("an account from another site", http.MethodPost, "api/auth/setup", owner, http.StatusForbidden, "Sec-Fetch-Site", "cross-site")
	if answer := visitor.expect("creating the account", http.MethodPost, "api/auth/setup", owner, http.StatusCreated); !strings.Contains(answer, `"username":"silt"`) {
		t.Fatalf("creating the account said %s", answer)
	}
	visitor.expect("a search right after creating the account", http.MethodGet, search, "", http.StatusOK)
	if answer := visitor.expect("asking who is signed in", http.MethodGet, "api/auth/me", "", http.StatusOK); !strings.Contains(answer, `"username":"silt"`) {
		t.Fatalf("me said %s", answer)
	}

	stranger := newBrowser(t, server, "/")
	if answer := stranger.expect("asking whether to set up after it was", http.MethodGet, "api/auth/check-setup", "", http.StatusOK); !strings.Contains(answer, `"setupRequired":false`) {
		t.Fatalf("a set-up server said %s", answer)
	}
	stranger.expect("a second account", http.MethodPost, "api/auth/setup", `{"username":"intruder","password":"correct horse"}`, http.StatusConflict)
	stranger.expect("a search by a stranger", http.MethodGet, search, "", http.StatusUnauthorized)
	stranger.expect("a wrong password", http.MethodPost, "api/auth/login", `{"username":"silt","password":"wrong horse"}`, http.StatusUnauthorized)
	stranger.expect("a search after a wrong password", http.MethodGet, search, "", http.StatusUnauthorized)

	visitor.expect("signing out", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
	visitor.expect("a search after signing out", http.MethodGet, search, "", http.StatusUnauthorized)
	visitor.expect("signing in again", http.MethodPost, "api/auth/login", owner, http.StatusOK)
	visitor.expect("a search after signing in again", http.MethodGet, search, "", http.StatusOK)
}

func TestTheSessionCookieIsLockedDownAndKeptOnlyWhenAsked(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming})
	base, err := ParseBase("/irc/blabbrr")
	if err != nil {
		t.Fatal(err)
	}
	parts := newParts(t, store, chat, fstest.MapFS{})
	server := httptest.NewServer(parts.serve(Config{Base: base, SecureCookies: true}))
	t.Cleanup(server.Close)
	visitor := newBrowser(t, server, "/irc/blabbrr/")
	cookieOf := func(got answer) *http.Cookie {
		t.Helper()
		for _, cookie := range got.cookies {
			if cookie.Name == SessionCookie {
				return cookie
			}
		}
		t.Fatalf("no %s cookie in the answer %d %s", SessionCookie, got.status, got.body)
		return nil
	}
	cookie := cookieOf(visitor.call(http.MethodPost, "api/auth/setup", owner))
	accounts := parts.Accounts
	if _, err := accounts.CheckSession(t.Context(), auth.SessionID(cookie.Value)); err != nil {
		t.Fatalf("no session when the server issued the setup cookie: %v", err)
	}
	if cookie.Path != "/irc/blabbrr/" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge <= 0 {
		t.Fatalf("the cookie after setting up is %+v, want path /irc/blabbrr/, HttpOnly, Secure, SameSite=Lax and kept", cookie)
	}
	for remember, kept := range map[string]bool{"true": true, "false": false} {
		signedIn := visitor.call(http.MethodPost, "api/auth/login", `{"username":"silt","password":"correct horse","rememberMe":`+remember+`}`)
		if signedIn.status != http.StatusOK {
			t.Fatalf("signing in answered %d %s", signedIn.status, signedIn.body)
		}
		cookie := cookieOf(signedIn)
		if _, err := accounts.CheckSession(t.Context(), auth.SessionID(cookie.Value)); err != nil {
			t.Fatalf("no session when the server issued the login cookie: %v", err)
		}
		if (cookie.MaxAge > 0) != kept || cookie.Value == "" {
			t.Errorf("rememberMe %s gave the cookie %+v, want kept=%v", remember, cookie, kept)
		}
	}
}

func TestChangingThePasswordKeepsThisDeviceAndEndsTheOthersAcrossARestart(t *testing.T) {
	database := filepath.Join(t.TempDir(), "api.db")
	var server *httptest.Server
	var store *history.Store
	var accounts *auth.Accounts
	now := time.Now().UTC().Truncate(time.Second)
	var advance atomic.Int64
	start := func() {
		t.Helper()
		var err error
		store, err = history.Open(t.Context(), database)
		if err != nil {
			t.Fatal(err)
		}
		chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming})
		parts := newParts(t, store, chat, fstest.MapFS{})
		accounts = parts.accounts(auth.Options{Now: func() time.Time { return now.Add(time.Duration(advance.Load())) }})
		handler := parts.serve(Config{})
		if server == nil {
			server = httptest.NewServer(handler)
		} else {
			server.Config.Handler = handler
		}
	}
	stop := func() {
		t.Helper()
		if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	start()
	t.Cleanup(func() { server.Close(); stop() })
	phone, laptop := newBrowser(t, server, "/"), newBrowser(t, server, "/")
	const search = "api/search?q=hello"
	phone.expect("creating the account on the phone", http.MethodPost, "api/auth/setup", owner, http.StatusCreated)
	login := func() string {
		t.Helper()
		signedIn := laptop.call(http.MethodPost, "api/auth/login", owner)
		if signedIn.status != http.StatusOK || len(signedIn.cookies) != 1 {
			t.Fatalf("laptop sign-in answered %d with %d cookies", signedIn.status, len(signedIn.cookies))
		}
		return signedIn.cookies[0].Value
	}
	signedOut := login()
	laptop.expect("signing out on the laptop", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
	revoked := login()
	if err := accounts.RevokeSession(t.Context(), auth.SessionID(revoked)); err != nil {
		t.Fatal(err)
	}
	expired := login()
	advance.Store(int64(30 * 24 * time.Hour))
	laptop.expect("the laptop at expiry", http.MethodGet, search, "", http.StatusUnauthorized)
	advance.Store(0)
	login()
	stop()
	start()
	for reason, token := range map[string]string{"signed out": signedOut, "revoked": revoked, "expired": expired} {
		visitor := newBrowser(t, server, "/")
		visitor.expect(reason+" before restart", http.MethodGet, search, "", http.StatusUnauthorized, "Cookie", SessionCookie+"="+token)
	}
	phone.expect("the phone after a restart", http.MethodGet, search, "", http.StatusOK)
	laptop.expect("the laptop after a restart", http.MethodGet, search, "", http.StatusOK)
	phone.expect("a change with the wrong current password", http.MethodPut, "api/auth/password", `{"currentPassword":"wrong horse","newPassword":"another password"}`, http.StatusForbidden)
	phone.expect("the phone after a refused change", http.MethodGet, search, "", http.StatusOK)
	phone.expect("changing the password on the phone", http.MethodPut, "api/auth/password", `{"currentPassword":"correct horse","newPassword":"another password"}`, http.StatusOK)
	phone.expect("the phone after its change", http.MethodGet, search, "", http.StatusOK)
	laptop.expect("the laptop after the change", http.MethodGet, search, "", http.StatusUnauthorized)
	laptop.expect("the old password", http.MethodPost, "api/auth/login", owner, http.StatusUnauthorized)
	stop()
	start()
	phone.expect("the phone after another restart", http.MethodGet, search, "", http.StatusOK)
	laptop.expect("the new password on the laptop", http.MethodPost, "api/auth/login", `{"username":"silt","password":"another password"}`, http.StatusOK)
	if _, err := accounts.ResetPassword(t.Context(), "silt", "reset password"); err != nil {
		t.Fatal(err)
	}
	stop()
	start()
	phone.expect("phone after password reset and restart", http.MethodGet, search, "", http.StatusUnauthorized)
	laptop.expect("laptop after password reset and restart", http.MethodGet, search, "", http.StatusUnauthorized)
}

func TestAnOpenStreamEndsSoonAfterThePasswordChanges(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming})
	runCtx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = chat.Run(runCtx)
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	parts := newParts(t, store, chat, fstest.MapFS{})
	server := httptest.NewServer(parts.serve(Config{heartbeat: 20 * time.Millisecond}))
	t.Cleanup(server.Close)
	phone, laptop := newBrowser(t, server, "/"), newBrowser(t, server, "/")
	phone.expect("creating the account", http.MethodPost, "api/auth/setup", owner, http.StatusCreated)
	laptop.expect("signing in on the laptop", http.MethodPost, "api/auth/login", owner, http.StatusOK)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	streamed, err := laptop.client.Do(request) //nolint:bodyclose // the goroutine below reads the body to its end and closes it
	if err != nil {
		t.Fatal(err)
	}
	if streamed.StatusCode != http.StatusOK {
		t.Fatalf("the laptop's stream answered %d", streamed.StatusCode)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer streamed.Body.Close()
		_, _ = io.Copy(io.Discard, streamed.Body)
	}()
	select {
	case <-ended:
		t.Fatal("the laptop's stream ended before the password changed")
	case <-time.After(200 * time.Millisecond):
	}
	phone.expect("changing the password on the phone", http.MethodPut, "api/auth/password", `{"currentPassword":"correct horse","newPassword":"another password"}`, http.StatusOK)
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("the laptop's stream kept going for a second after the password changed, past 50 heartbeats")
	}
}

func TestStoppingTheServerDoesNotWaitForOpenStreams(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming})
	runCtx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = chat.Run(runCtx)
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	parts := newParts(t, store, chat, fstest.MapFS{})
	stopping := make(chan struct{})
	parts.Stopping = stopping
	server := httptest.NewServer(parts.serve(Config{}))
	t.Cleanup(server.Close)
	laptop := newBrowser(t, server, "/")
	laptop.expect("creating the account", http.MethodPost, "api/auth/setup", owner, http.StatusCreated)
	streamWith(t, laptop.client, server.URL+"/api/events").next(t, "snapshot")

	close(stopping)
	ctx, cancelShutdown := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelShutdown()
	if err := server.Config.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown waited for the open stream: %v", err)
	}
}

func TestADeviceSignsUpForNotificationsAndLeavesAgain(t *testing.T) {
	started := startRig(t, Config{})
	call := func(method, path, body string) (int, string) {
		t.Helper()
		response := httptest.NewRecorder()
		started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body)))
		return response.Code, response.Body.String()
	}
	status, body := call(http.MethodGet, "/api/push", "")
	var answer struct {
		PublicKey  string `json:"publicKey"`
		Session    string `json:"session"`
		RecordSize int    `json:"recordSize"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || status != http.StatusOK || len(answer.PublicKey) < 80 || answer.Session == "" || answer.RecordSize != 2048 {
		t.Fatalf("the notification key came back as %d %q", status, body)
	}
	again, _ := call(http.MethodGet, "/api/push", "")
	if _, second := call(http.MethodGet, "/api/push", ""); again != http.StatusOK || second != body {
		t.Fatalf("the notification key changed between two calls: %q then %q", body, second)
	}
	const device = `{"endpoint":"https://push.example.invalid/device","keys":{"p256dh":"BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM","auth":"AAAAAAAAAAAAAAAAAAAAAA"}}`
	steps := []struct {
		name, method, path, body string
		want                     int
	}{
		{"a device with a plain http address", http.MethodPut, "/api/push/devices", strings.Replace(device, "https://", "http://", 1), http.StatusBadRequest},
		{"a device", http.MethodPut, "/api/push/devices", device, http.StatusNoContent},
		{"the same device again", http.MethodPut, "/api/push/devices", device, http.StatusNoContent},
		{"leaving", http.MethodDelete, "/api/push/devices?endpoint=https%3A%2F%2Fpush.example.invalid%2Fdevice", "", http.StatusNoContent},
	}
	for _, step := range steps {
		if got, answered := call(step.method, step.path, step.body); got != step.want {
			t.Fatalf("%s answered %d %s, want %d", step.name, got, answered, step.want)
		}
	}
}

func TestTheSiteIsServedAndUnknownAPIPathsAreNot(t *testing.T) {
	const keptForever, askedAgain = "public, max-age=31536000, immutable", "no-cache"
	for _, base := range []string{"/", "/irc/blabbrr/"} {
		parsed, err := ParseBase(base)
		if err != nil {
			t.Fatal(err)
		}
		started := startRig(t, Config{Base: parsed})
		cases := []struct {
			path     string
			code     int
			body     string
			cache    string
			location string
		}{
			{base, http.StatusOK, "<title>blabbrr</title>", askedAgain, ""},
			{base + "assets/app.js", http.StatusOK, "1", keptForever, ""},
			{base + "themes/nord.css", http.StatusOK, `[data-theme="nord"]`, askedAgain, ""},
			{base + "a/page/that/is/not/there", http.StatusFound, "", "", base},
			{base + "themes/gone.css", http.StatusNotFound, "no such file", "", ""},
			{base + "assets/gone.js", http.StatusNotFound, "no such file", "", ""},
			{base + "../../etc/passwd", http.StatusBadRequest, "invalid URL path", "", ""},
			{base + "api/nothing-here", http.StatusNotFound, "", "", ""},
			{base + "api/auth/check-setup", http.StatusOK, `"setupRequired":false`, "", ""},
		}
		if base != "/" {
			cases = append(cases, []struct {
				path     string
				code     int
				body     string
				cache    string
				location string
			}{
				{"/irc/blabbrr", http.StatusMovedPermanently, "", "", "/irc/blabbrr/"},
				{"/", http.StatusNotFound, "blabbrr is served at /irc/blabbrr/", "", ""},
				{"/api/auth/check-setup", http.StatusNotFound, "blabbrr is served at /irc/blabbrr/", "", ""},
				{"/assets/app.js", http.StatusNotFound, "", "", ""},
				{"/irc/blabbrrger/", http.StatusNotFound, "", "", ""},
			}...)
		}
		for _, check := range cases {
			response := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			request.URL.Path = check.path
			started.raw.ServeHTTP(response, request)
			if response.Code != check.code || (check.body != "" && !strings.Contains(response.Body.String(), check.body)) {
				t.Errorf("GET %s answered %d %q, want %d with %q", check.path, response.Code, response.Body.String(), check.code, check.body)
			}
			if cache := response.Header().Get("Cache-Control"); check.code == http.StatusOK && check.cache != "" && cache != check.cache {
				t.Errorf("GET %s has Cache-Control %q, want %q", check.path, cache, check.cache)
			}
			if location := response.Header().Get("Location"); location != check.location {
				t.Errorf("GET %s sent Location %q, want %q", check.path, location, check.location)
			}
		}
	}
}

func TestABaseURLIsAPathAndNothingElse(t *testing.T) {
	for raw, want := range map[string]string{"": "/", "/": "/", "  ": "/", "blabbrr": "/blabbrr/", "/blabbrr": "/blabbrr/", "/blabbrr/": "/blabbrr/", "//blabbrr//": "/blabbrr/", "/irc/blabbrr-1.2_~x/": "/irc/blabbrr-1.2_~x/"} {
		base, err := ParseBase(raw)
		if err != nil || base.Path() != want {
			t.Errorf("ParseBase(%q) gave %q %v, want %q", raw, base.Path(), err, want)
		}
	}
	for _, raw := range []string{"https://example.invalid/blabbrr", "/blabbrr?x=1", "/blabbrr#top", "/a//b", "/a/../b", "/./blabbrr", "/sn ug", "/snüg", "/blabbrr%2F", `/sn\ug`, "/<script>"} {
		if base, err := ParseBase(raw); !errors.Is(err, ErrBadBase) {
			t.Errorf("ParseBase(%q) gave %q %v, want ErrBadBase", raw, base.Path(), err)
		}
	}
}

func waitForLine(t *testing.T, watching *hub.Subscription, text string) {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event := <-watching.Events():
			if appended, ok := event.(domain.MessageAppended); ok && appended.Message.Text == text {
				return
			}
		case <-deadline.C:
			t.Fatalf("the line %q never reached the store", text)
		}
	}
}

type streamEvent struct {
	kind string
	id   string
	data string
}

type stream struct {
	events chan streamEvent
	close  func()
}

func openStream(t *testing.T, server *httptest.Server, query string) stream {
	t.Helper()
	return streamWith(t, server.Client(), server.URL+"/api/events"+query)
}

func streamWith(t *testing.T, client *http.Client, url string) stream {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request) //nolint:bodyclose // the stream stays open after this function; its close func closes the body
	if err != nil {
		t.Fatal(err)
	}
	opened := stream{events: make(chan streamEvent, 256)}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer close(opened.events)
		lines := bufio.NewScanner(response.Body)
		lines.Buffer(make([]byte, 0, 64<<10), 4<<20)
		var event streamEvent
		for lines.Scan() {
			line := lines.Text()
			switch {
			case line == "":
				if event.kind != "" {
					select {
					case opened.events <- event:
					case <-ctx.Done():
						return
					}
				}
				event = streamEvent{}
			case strings.HasPrefix(line, "event: "):
				event.kind = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "id: "):
				event.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				event.data += strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	opened.close = func() {
		cancel()
		<-finished
		_ = response.Body.Close()
	}
	t.Cleanup(opened.close)
	return opened
}

func (s stream) next(t *testing.T, kind string) streamEvent {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event, ok := <-s.events:
			if !ok {
				t.Fatalf("stream ended before %q", kind)
			}
			if event.kind == kind {
				return event
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for a %q event", kind)
		}
	}
}

func (s stream) lineIDs(t *testing.T, until string) []domain.MessageID {
	t.Helper()
	var ids []domain.MessageID
	for {
		event := s.next(t, "message")
		var message domain.Message
		if err := json.Unmarshal([]byte(event.data), &message); err != nil {
			t.Fatal(err)
		}
		if strconv.FormatInt(int64(message.ID), 10) != event.id {
			t.Fatalf("the event id %q does not name its message %d, so a reconnect would resume from the wrong place", event.id, message.ID)
		}
		ids = append(ids, message.ID)
		if message.Text == until {
			return ids
		}
	}
}

func TestEndingASessionStopsLiveChatOnOneDevice(t *testing.T) {
	for _, end := range []string{"sign out", "revoke", "expire"} {
		t.Run(end, func(t *testing.T) {
			ctx := t.Context()
			started := startRig(t, Config{})
			started.joinLounge(t)
			grant, err := bouncer.IssueAutobrrGrant(ctx, started.store, "simnet", []string{"#lounge"})
			if err != nil {
				t.Fatal(err)
			}
			checkGrant := func(want bool) {
				t.Helper()
				if active, err := started.store.AutobrrActive(ctx, sha256.Sum256([]byte(grant))); active != want || err != nil {
					t.Fatalf("autobrr grant active=%v, err=%v, want %v", active, err, want)
				}
			}

			start := time.Now().UTC().Truncate(time.Second)
			var clock atomic.Int64
			parts := newParts(t, started.store, started.chat, fstest.MapFS{})
			parts.accounts(auth.Options{Now: func() time.Time { return start.Add(time.Duration(clock.Load())) }})
			server := httptest.NewServer(parts.serve(Config{}))
			t.Cleanup(server.Close)
			phone, laptop := newBrowser(t, server, "/"), newBrowser(t, server, "/")
			open := func(device browser) (stream, string) {
				t.Helper()
				login := device.call(http.MethodPost, "api/auth/login", owner)
				if login.status != http.StatusOK || len(login.cookies) != 1 {
					t.Fatalf("sign-in answered %d with %d cookies", login.status, len(login.cookies))
				}
				events := streamWith(t, &http.Client{Jar: device.client.Jar}, server.URL+"/api/events?notifications=1")
				events.next(t, "snapshot")
				return events, login.cookies[0].Value
			}
			first, token := open(phone)
			clock.Store(int64(24 * time.Hour))
			second, _ := open(laptop)
			clock.Store(int64(30*24*time.Hour - time.Millisecond))
			started.irc.Say("zeph", "#lounge", "both devices")
			first.lineIDs(t, "both devices")
			second.lineIDs(t, "both devices")

			switch end {
			case "sign out":
				phone.expect("sign out", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
			case "revoke":
				if err := parts.Accounts.RevokeSession(ctx, auth.SessionID(token)); err != nil {
					t.Fatal(err)
				}
			case "expire":
				clock.Store(int64(30 * 24 * time.Hour))
			}
			started.irc.Say("zeph", "#lounge", "only the laptop")
			second.lineIDs(t, "only the laptop")
			select {
			case event, ok := <-first.events:
				if ok {
					t.Fatalf("phone received %q after its session ended", event.kind)
				}
			case <-time.After(time.Second):
				t.Fatal("phone stream stayed open after its session ended")
			}
			phone.expect("reconnect", http.MethodGet, "api/events", "", http.StatusUnauthorized)
			laptop.expect("laptop still signed in", http.MethodGet, "api/auth/me", "", http.StatusOK)
			checkGrant(true)
			laptop.expect("change password", http.MethodPut, "api/auth/password", `{"currentPassword":"correct horse","newPassword":"another password"}`, http.StatusOK)
			checkGrant(false)
		})
	}
}

func TestAReconnectedStreamReplaysWhatWasMissedOnceAndInOrder(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)

	first := openStream(t, server, "")
	first.next(t, "snapshot")
	for index := range 5 {
		started.irc.Say("zeph", "#lounge", "early "+strconv.Itoa(index))
	}
	seen := first.lineIDs(t, "early 4")
	first.close()
	lastSeen := seen[len(seen)-1]

	_, stored, err := started.chat.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	for index := range 30 {
		started.irc.Say("zeph", "#lounge", "while away "+strconv.Itoa(index))
	}
	waitForLine(t, stored, "while away 29")
	second := openStream(t, server, "?after="+strconv.FormatInt(int64(lastSeen), 10))
	second.next(t, "snapshot")
	for index := range 5 {
		started.irc.Say("zeph", "#lounge", "after return "+strconv.Itoa(index))
	}
	got := second.lineIDs(t, "after return 4")

	kept, complete, err := started.reader.Since(t.Context(), lastSeen, 10_000)
	if err != nil || !complete {
		t.Fatalf("reading the store back failed: complete=%v err=%v", complete, err)
	}
	var want []domain.MessageID
	for _, message := range kept {
		if message.ID <= got[len(got)-1] {
			want = append(want, message.ID)
		}
	}
	if len(want) < 35 {
		t.Fatalf("the store holds only %d lines after the reconnect point, so the replay proves little", len(want))
	}
	if len(got) != len(want) {
		t.Fatalf("the stream delivered %d lines after %d, the store holds %d: %v vs %v", len(got), lastSeen, len(want), got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("line %d on the stream is %d, the store has %d there", index, got[index], want[index])
		}
	}
}

func TestALineThatWasAlreadySentIsNotSentAgain(t *testing.T) {
	response := httptest.NewRecorder()
	session, err := sse.Upgrade(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/events", nil))
	if err != nil {
		t.Fatal(err)
	}
	writer := &eventWriter{session: session, controller: http.NewResponseController(response), lastSent: 10}
	for _, id := range []domain.MessageID{9, 10, 11, 11, 12} {
		if err := writer.event(domain.MessageAppended{Message: domain.Message{ID: id}}); err != nil {
			t.Fatal(err)
		}
	}
	_ = session.Flush()
	var sent []string
	for line := range strings.Lines(response.Body.String()) {
		if id, isID := strings.CutPrefix(strings.TrimSpace(line), "id: "); isID {
			sent = append(sent, id)
		}
	}
	if strings.Join(sent, " ") != "11 12" {
		t.Fatalf("after line 10 was sent, the stream carried %q, want only 11 and 12, once each", sent)
	}
}

func TestTextThatIsNotUTF8StillReachesTheDevice(t *testing.T) {
	response := httptest.NewRecorder()
	session, err := sse.Upgrade(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/events", nil))
	if err != nil {
		t.Fatal(err)
	}
	writer := &eventWriter{session: session, controller: http.NewResponseController(response)}
	snapshot := bouncer.Snapshot{Buffers: []domain.Buffer{{ID: 1, Name: "*", Kind: domain.BufferServer, Topic: domain.Topic{Text: "//\xa0irc.p2p"}}}}
	if err := writer.write("snapshot", "1", snapshot); err != nil {
		t.Fatalf("the start-up data was not sent: %v", err)
	}
	_ = session.Flush()
	if !strings.Contains(response.Body.String(), "\"text\":\"//\ufffdirc.p2p\"") {
		t.Fatalf("the stream carried %q, want the stray byte as a replacement mark", response.Body.String())
	}
	page := httptest.NewRecorder()
	respond(page, http.StatusOK, domain.Message{ID: 2, Text: "caf\xe9"})
	if !strings.Contains(page.Body.String(), "\"text\":\"caf\ufffd\"") {
		t.Fatalf("the answer carried %q, want the stray byte as a replacement mark", page.Body.String())
	}
}

func TestAStreamThatAsksForTheFutureIsToldToStartOver(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	opened := openStream(t, server, "?after="+strconv.FormatInt(1<<52, 10))
	opened.next(t, "snapshot")
	opened.next(t, "reset")
}

func TestANetworkThatIsNotInTheTrackerListCanBeAdded(t *testing.T) {
	started := startRig(t, Config{})
	post := func(body string) (int, string) {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/networks", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		started.handler.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	if code, body := post(`{"preset":"custom","values":{"nick":"reader"},"channels":["#lounge"]}`); code != http.StatusBadRequest {
		t.Errorf("a network with no server answered %d %s, want 400", code, body)
	}
	added := `{"preset":"custom","values":{"nick":"reader"},"channels":["#lounge"],"address":"` + started.irc.Addr() + `","tls":false}`
	code, body := post(added)
	if code != http.StatusCreated || !strings.Contains(body, `"name":"127.0.0.1"`) {
		t.Fatalf("adding the network answered %d %s, want 201 with the host as its name", code, body)
	}
	if code, body := post(added); code != http.StatusBadRequest {
		t.Errorf("adding the same network twice answered %d %s, want 400", code, body)
	}
}

func TestANetworkCanBeEditedDisconnectedAndRemoved(t *testing.T) {
	started := startRig(t, Config{})
	call := func(method, path, body string) (int, string) {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		started.handler.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	code, body := call(http.MethodPost, "/api/networks", `{"preset":"custom","values":{"nick":"reader","auth.password":"hunter2"},"channels":["#lounge"],"address":"`+started.irc.Addr()+`","tls":false}`)
	if code != http.StatusCreated {
		t.Fatalf("adding the network answered %d %s", code, body)
	}
	var added struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &added); err != nil {
		t.Fatal(err)
	}
	path := "/api/networks/" + strconv.FormatInt(added.ID, 10)

	code, body = call(http.MethodGet, path, "")
	if code != http.StatusOK || !strings.Contains(body, `"pins":[]`) || !strings.Contains(body, `"hasAccountPassword":true`) || strings.Contains(body, "hunter2") {
		t.Fatalf("the settings answered %d %s, want them without the password itself", code, body)
	}
	invites := `{"address":"` + started.irc.Addr() + `","nick":"reader","invites":[{"text":"Gate enter #chat reader ${secret:irc_key}"},{"text":"Gate unlock disposable-whole"}],"inviteSecrets":{"irc_key":"disposable-key"}}`
	if code, body = call(http.MethodPut, path, invites); code != http.StatusOK || strings.Contains(body, "disposable-") {
		t.Fatalf("saving invite commands answered %d %s, want the status without a saved value", code, body)
	}
	code, body = call(http.MethodGet, path, "")
	if code != http.StatusOK || strings.Contains(body, "disposable-") || !strings.Contains(body, `"inviteCommands":[]`) ||
		!strings.Contains(body, `"template":"Gate enter #chat reader ${secret:irc_key}"`) || !strings.Contains(body, `"inviteSecrets":[{"name":"irc_key","state":"saved","usedBy":["c1"]}]`) ||
		!strings.Contains(body, `{"id":"c2","state":"saved"}`) {
		t.Fatalf("the settings answered %d %s, want the template, the name of its value and a saved whole command, and no value", code, body)
	}
	var read struct {
		InviteRevision string `json:"inviteRevision"`
	}
	if err := json.Unmarshal([]byte(body), &read); err != nil || read.InviteRevision == "" {
		t.Fatal("the editor did not get the new invite revision")
	}
	if code, _ = call(http.MethodPut, path, invites); code != http.StatusBadRequest {
		t.Errorf("a stale key replacement answered %d, want the whole edit rejected", code)
	}
	for _, command := range []string{" /msg OperServ login disposable-key", "/mode +R", "/oper reader disposable-password", "/sajoin #chat"} {
		change := `{"address":"` + started.irc.Addr() + `","nick":"ignored","inviteRevision":"` + read.InviteRevision + `","invites":[{"text":"` + command + `"}]}`
		if code, body = call(http.MethodPut, path, change); code != http.StatusBadRequest || !strings.Contains(body, "without /msg") || strings.Contains(body, "disposable-") {
			t.Fatalf("a slash command answered %d, want instructions for sending a bot message without repeating the command", code)
		}
	}
	if code, body = call(http.MethodPut, path, `{"address":"`+started.irc.Addr()+`","nick":"reader","inviteRevision":"`+read.InviteRevision+`","invites":[{"id":"c1","text":"Gate enter\nQUIT ${secret:irc_key}"}],"inviteSecrets":{"irc_key":"disposable-next"}}`); code != http.StatusBadRequest || strings.Contains(body, "disposable-") {
		t.Fatalf("a command over two lines answered %d %s, want a refusal that repeats no value", code, body)
	}
	if code, _ = call(http.MethodPut, path, `{"address":"`+started.irc.Addr()+`","nick":"stale","inviteRevision":"`+read.InviteRevision+`","inviteBase":[],"invites":[]}`); code != http.StatusBadRequest {
		t.Fatalf("outdated invite list answered %d, want the whole edit rejected", code)
	}
	for _, commands := range []string{`[]`, `["Gate enter disposable-legacy"]`} {
		change := `{"address":"` + started.irc.Addr() + `","nick":"ignored","inviteCommands":` + commands + `}`
		if code, body = call(http.MethodPut, path, change); code != http.StatusBadRequest || !strings.Contains(body, "update") || strings.Contains(body, "disposable-") {
			t.Errorf("a legacy edit answered %d, want an explicit update request without command contents", code)
		}
	}
	if code, body = call(http.MethodGet, path, ""); code != http.StatusOK || !strings.Contains(body, `"nick":"reader"`) {
		t.Fatal("a refused edit also changed the nick")
	}
	if code, body = call(http.MethodPut, path, `{"address":"`+started.irc.Addr()+`","nick":"renamed"}`); code != http.StatusOK || !strings.Contains(body, `"nick":"renamed"`) {
		t.Fatalf("the edit answered %d %s, want the new nick", code, body)
	}
	if code, body = call(http.MethodGet, path, ""); code != http.StatusOK || !strings.Contains(body, `"id":"c1"`) || !strings.Contains(body, `{"id":"c2","state":"saved"}`) {
		t.Fatalf("after an edit from an earlier client the settings answered %d %s, want the invite commands it could not show kept", code, body)
	}
	if code, body = call(http.MethodPut, path, `{"address":"","nick":"renamed"}`); code != http.StatusBadRequest {
		t.Errorf("an edit without a server answered %d %s, want 400", code, body)
	}
	if code, body = call(http.MethodPut, path+"/connected", `{"connected":false}`); code != http.StatusOK || !strings.Contains(body, `"phase":"stopped"`) {
		t.Fatalf("the disconnect answered %d %s, want it stopped", code, body)
	}
	if code, body = call(http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Fatalf("the removal answered %d %s, want 204", code, body)
	}
	if code, body = call(http.MethodGet, path, ""); code != http.StatusBadRequest {
		t.Errorf("the settings of a removed network answered %d %s, want 400", code, body)
	}
}

func TestTheServerBufferTakesCommandsAndSaysPlainlyWhatItCannotDo(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	buffers, err := started.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	server := buffers[slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.Kind == domain.BufferServer })]
	sends := 0
	send := func(text string) (int, string) {
		sends++
		body, err := json.Marshal(map[string]string{"text": text, "clientTag": "line-" + strconv.Itoa(sends)})
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/buffers/"+strconv.FormatInt(int64(server.ID), 10)+"/messages", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		started.handler.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}

	code, body := send("hello")
	if code != http.StatusBadRequest || !strings.Contains(body, `"the server buffer takes commands, such as /msg NickServ help or /join #channel"`) {
		t.Errorf("plain text in the server buffer answered %d %s, want only the hint", code, body)
	}
	code, body = send("/quote JOIN #a\nJOIN #b")
	if code != http.StatusBadRequest || !strings.Contains(body, `"a raw line is one line of text"`) {
		t.Errorf("a raw line with a line break answered %d %s, want it refused as one line", code, body)
	}
	code, body = send("/motd irc.example")
	if code != http.StatusOK || strings.Contains(body, "irc.example") || strings.Contains(body, "motd") {
		t.Errorf("a server command answered %d %s, want no echo of the input", code, body)
	}
	code, body = send("/msg nobody hello")
	if code != http.StatusConflict || !strings.Contains(body, `"No such nick/channel"`) {
		t.Errorf("a message the network refused answered %d %s, want the reason the network gave", code, body)
	}
	code, body = send("/join #help")
	var joined struct {
		Opened domain.BufferID `json:"opened"`
	}
	if err := json.Unmarshal([]byte(body), &joined); err != nil || code != http.StatusOK || joined.Opened == 0 {
		t.Fatalf("/join answered %d %s, want the buffer of #help to open", code, body)
	}
}

func TestAChannelIsModeratedFromTheMenuAndFromSlashCommands(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	buffers, err := started.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	idOf := func(kind domain.BufferKind) string {
		return strconv.FormatInt(int64(buffers[slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.Kind == kind })].ID), 10)
	}
	lounge, server := idOf(domain.BufferChannel), idOf(domain.BufferServer)
	call := func(method, path, body string) (int, string) {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		started.handler.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	if _, body := call(http.MethodGet, "/api/buffers/"+lounge+"/members", ""); !strings.Contains(body, `"may":["topic","invite"]`) {
		t.Fatalf("without a rank the member list says %s, want only the topic and invites", body)
	}
	started.irc.Mode("ChanServ", "#lounge", "+o", "reader")
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		if _, body := call(http.MethodGet, "/api/buffers/"+lounge+"/members", ""); strings.Contains(body, `"may":["kick",`) {
			if !strings.Contains(body, `"byAccount":{"ban":"~a:"}`) {
				t.Fatalf("the member list should say how this server bans an account, got %s", body)
			}
			break
		}
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatal("the member list never offered kicks after reader got op")
		}
	}

	moderate := func(buffer, action string) (int, string) {
		return call(http.MethodPost, "/api/buffers/"+buffer+"/moderate", action)
	}
	if code, body := moderate(lounge, `{"kind":"kick","nick":"zeph","reason":"bye"}`); code != http.StatusOK || body != `{"confirmed":true}` {
		t.Fatalf("the kick answered %d %s, want it confirmed", code, body)
	}
	if code, body := moderate(lounge, `{"kind":"kick","nick":"zeph"}`); code != http.StatusConflict || body != `{"error":"zeph is not in #lounge."}` {
		t.Fatalf("a second kick answered %d %s, want the plain reason", code, body)
	}
	if code, body := moderate(lounge, `{"kind":"ban","nick":"zeph"}`); code != http.StatusOK || body != `{"confirmed":true}` {
		t.Fatalf("the ban answered %d %s, want it confirmed", code, body)
	}
	if code, body := moderate(lounge, `{"kind":"ban","nick":"zeph"}`); code != http.StatusOK || body != `{"confirmed":false,"note":"The server did not confirm it. It may be set already."}` {
		t.Fatalf("the same ban again answered %d %s, want a note that the server stayed quiet", code, body)
	}
	if code, body := moderate(server, `{"kind":"kick","nick":"zeph"}`); code != http.StatusBadRequest || body != `{"error":"kicks, bans and modes work in a channel"}` {
		t.Fatalf("a kick in the server buffer answered %d %s", code, body)
	}

	sends := 0
	send := func(buffer, text string) (int, string) {
		sends++
		encoded, err := json.Marshal(map[string]string{"text": text, "clientTag": "mod-" + strconv.Itoa(sends)})
		if err != nil {
			t.Fatal(err)
		}
		return call(http.MethodPost, "/api/buffers/"+buffer+"/messages", string(encoded))
	}
	if code, body := send(lounge, "/topic Be kind"); code != http.StatusOK {
		t.Fatalf("/topic answered %d %s", code, body)
	}
	if code, body := send(lounge, "/unban zeph!*@*"); code != http.StatusOK || strings.Contains(body, "note") {
		t.Fatalf("/unban with a mask answered %d %s, want it confirmed", code, body)
	}
	if code, body := send(lounge, "/op"); code != http.StatusConflict || !strings.Contains(body, `"Say who should get op."`) {
		t.Fatalf("/op with no nick answered %d %s", code, body)
	}
	if code, body := send(server, "/kick zeph"); code != http.StatusBadRequest || !strings.Contains(body, `"/kick works in a channel"`) {
		t.Fatalf("/kick in the server buffer answered %d %s", code, body)
	}

	if code, body := send(lounge, "/join #help"); code != http.StatusOK {
		t.Fatalf("/join answered %d %s", code, body)
	}
	buffers, err = started.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	help := strconv.FormatInt(int64(buffers[slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.Name == "#help" })].ID), 10)
	for _, buffer := range []string{help, server} {
		if code, body := send(buffer, "/kick #lounge nobody"); code != http.StatusConflict || !strings.Contains(body, `"nobody is not in #lounge."`) {
			t.Fatalf("/kick naming #lounge from another buffer answered %d %s, want it to look in #lounge", code, body)
		}
		if code, body := send(buffer, "/topic #lounge"); code != http.StatusBadRequest || !strings.Contains(body, "write /topic and the new topic") {
			t.Fatalf("/topic with only a channel answered %d %s, want no topic changed", code, body)
		}
	}
	if code, body := send(server, "/topic #Lounge Be kind here"); code != http.StatusOK {
		t.Fatalf("/topic naming #lounge from the server buffer answered %d %s", code, body)
	}

	if code, body := send(lounge, "/mode +m"); code != http.StatusOK || strings.Contains(body, "note") {
		t.Fatalf("/mode +m answered %d %s, want it confirmed", code, body)
	}
	code, body := call(http.MethodGet, "/api/buffers/"+lounge+"/settings", "")
	if code != http.StatusOK || !strings.HasPrefix(body, `{"settings":{"moderated":true,`) || !strings.Contains(body, `{"name":"bans","entries":[]}`) || !strings.Contains(body, `"may":["kick",`) {
		t.Fatalf("the settings of #lounge answered %d %s", code, body)
	}
	if code, body := call(http.MethodGet, "/api/buffers/"+server+"/settings", ""); code != http.StatusBadRequest || body != `{"error":"only a channel has settings"}` {
		t.Fatalf("the settings of the server buffer answered %d %s", code, body)
	}
}

func TestSojuNetworksAreListedAndImportedWithoutTheirPasswordComingBack(t *testing.T) {
	started := startRig(t, Config{})
	soju, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts:  map[string]string{"silt": "hunter2"},
		Upstreams: []simnet.Upstream{{Name: "Libera", Host: "irc.libera.test", Port: 6697, TLS: true, Nick: "lib", State: "connected"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	post := func(path string, body map[string]any) (int, string) {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(encoded))
		request.Header.Set("Content-Type", "application/json")
		started.handler.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	login := map[string]any{"address": soju.Addr(), "tls": false, "username": "silt", "password": "hunter2"}

	code, body := post("/api/soju/networks", login)
	if code != http.StatusOK || !strings.Contains(body, `"name":"Libera"`) || !strings.Contains(body, `"host":"irc.libera.test:6697"`) || strings.Contains(body, "hunter2") {
		t.Fatalf("listing answered %d %s, want Libera and its host, and no password", code, body)
	}
	code, body = post("/api/soju/networks", map[string]any{"address": soju.Addr(), "username": "silt", "password": "nope"})
	if code != http.StatusBadRequest || !strings.Contains(body, `"soju did not accept that username and password"`) {
		t.Fatalf("a wrong password answered %d %s, want it said plainly", code, body)
	}
	review := maps.Clone(login)
	review["id"], review["name"] = "1", "Libera"
	code, body = post("/api/soju/review", review)
	var preview struct {
		Token   string `json:"token"`
		Address string `json:"address"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &preview) != nil || preview.Token == "" || preview.Address != "irc.libera.test:6697" || strings.Contains(body, "hunter2") {
		t.Fatalf("review %d should contain a destination without a password", code)
	}
	code, body = post("/api/soju/move", map[string]any{"token": preview.Token, "target": 0, "address": "127.0.0.1:1", "nick": "reader", "serverPassword": "fresh-pass"})
	if code != http.StatusBadRequest || !strings.Contains(body, "back up") || strings.Contains(body, "fresh-pass") {
		t.Fatalf("unconfirmed switch returned %d", code)
	}
	code, body = post("/api/soju/move", map[string]any{"token": preview.Token, "inviteCommands": []string{"Bot invite USERNAME fresh-key"}})
	if code != http.StatusBadRequest || !strings.Contains(body, "placeholders") || strings.Contains(body, "fresh-key") {
		t.Fatalf("unfilled invite returned %d", code)
	}
	imported := maps.Clone(login)
	imported["names"] = []string{"Libera"}
	code, body = post("/api/soju/imports", imported)
	if code != http.StatusCreated || !strings.Contains(body, `"name":"Libera"`) || strings.Contains(body, "hunter2") {
		t.Fatalf("importing answered %d %s, want Libera added and no password", code, body)
	}
	var added struct {
		Networks []struct {
			ID int64 `json:"id"`
		} `json:"networks"`
	}
	if err := json.Unmarshal([]byte(body), &added); err != nil || len(added.Networks) != 1 {
		t.Fatalf("importing answered %s: %v", body, err)
	}
	code, body = post("/api/soju/networks", login)
	if want := fmt.Sprintf(`"network":%d,"history":"available"`, added.Networks[0].ID); code != http.StatusOK || !strings.Contains(body, want) {
		t.Fatalf("listing an added network answered %d %s, want %s", code, body, want)
	}
	code, body = post("/api/soju/history", map[string]any{"network": added.Networks[0].ID})
	if code != http.StatusAccepted || !strings.Contains(body, `"state":"waiting"`) || strings.Contains(body, "hunter2") {
		t.Fatalf("asking for old messages answered %d %s", code, body)
	}
	if code, body = post("/api/soju/history", map[string]any{"network": 99}); code != http.StatusBadRequest {
		t.Fatalf("asking a network that is not there answered %d %s", code, body)
	}
}

func TestMentionWordsAreSavedReadAndPreviewed(t *testing.T) {
	started := startRig(t, Config{})
	call := func(method, path, body string) (int, string) {
		t.Helper()
		response := httptest.NewRecorder()
		started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body)))
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	const kept = `{"words":["qui","release day"]}`
	if status, body := call(http.MethodPut, "/api/mention-words", `{"words":["  qui ","QUI","release day"]}`); status != http.StatusOK || body != kept {
		t.Fatalf("saving answered %d %s, want the cleaned words %s", status, body, kept)
	}
	if status, body := call(http.MethodGet, "/api/mention-words", ""); status != http.StatusOK || body != kept {
		t.Fatalf("reading answered %d %s, want %s", status, body, kept)
	}
	status, body := call(http.MethodPut, "/api/mention-words", `{"words":["x"]}`)
	if status != http.StatusBadRequest || !strings.Contains(body, "too short") || strings.Contains(body, "bouncer") {
		t.Fatalf("a word too short answered %d %s, want 400 with a reason a person can read", status, body)
	}
	status, body = call(http.MethodGet, "/api/mention-words/preview?word=qui&word=nowhere", "")
	var preview struct {
		Scanned int              `json:"scanned"`
		Count   int              `json:"count"`
		Hits    []map[string]any `json:"hits"`
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil || status != http.StatusOK || preview.Hits == nil || !strings.Contains(body, `"hits":[]`) {
		t.Fatalf("a preview with no hits answered %d %s, want an empty list", status, body)
	}
}

func TestTheOtherDeviceSeesBookmarksReadMarkersAndConversationSettings(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	phone := newBrowser(t, server, "/api/")
	laptop := openStream(t, server, "")
	laptop.next(t, "snapshot")
	started.irc.Say("zeph", "reader", "save this for later")
	ids := laptop.lineIDs(t, "save this for later")
	line, err := started.reader.Message(t.Context(), ids[len(ids)-1])
	if err != nil {
		t.Fatal(err)
	}
	message := strconv.FormatInt(int64(line.ID), 10)
	room := strconv.FormatInt(int64(line.Buffer), 10)
	path := "buffers/" + room + "/"
	phone.expect("saving the line", http.MethodPut, "messages/"+message+"/bookmark", `{"saved":true}`, http.StatusNoContent)
	var revised struct {
		Buffer   domain.BufferID  `json:"buffer"`
		Messages []domain.Message `json:"messages"`
	}
	if err := json.Unmarshal([]byte(laptop.next(t, "revised").data), &revised); err != nil {
		t.Fatal(err)
	}
	if revised.Buffer != line.Buffer || len(revised.Messages) != 1 || revised.Messages[0].ID != line.ID || !revised.Messages[0].Bookmarked {
		t.Fatalf("the other device got the wrong bookmark: %+v", revised)
	}
	reconnected := openStream(t, server, "?after="+message)
	var snapshot struct {
		Bookmarks []domain.MessageID `json:"bookmarks"`
	}
	if err := json.Unmarshal([]byte(reconnected.next(t, "snapshot").data), &snapshot); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(snapshot.Bookmarks, []domain.MessageID{line.ID}) {
		t.Fatalf("no bookmark for %d after reconnect: %v", line.ID, snapshot.Bookmarks)
	}
	read := func(body string, version int64, unread int) {
		t.Helper()
		response := phone.expect("setting the read position", http.MethodPut, path+"read", body, http.StatusOK)
		event := laptop.next(t, "read")
		var state domain.ReadState
		if err := json.Unmarshal([]byte(event.data), &state); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(response) != event.data || state.Buffer != line.Buffer || state.ReadVersion != version || state.Unread != unread {
			t.Fatalf("read marker on the phone %s, laptop %s, want version %d and %d unread", response, event.data, version, unread)
		}
	}
	phone.expect("conflicting mention and room positions", http.MethodPut, path+"read", `{"upTo":1,"mentionsUpTo":1}`, http.StatusBadRequest)
	phone.expect("conflicting mentions and room position", http.MethodPut, path+"read", `{"upTo":1,"mentions":[1]}`, http.StatusBadRequest)
	read(`{"mentions":[`+message+`],"readVersion":0}`, 0, 0)
	read(`{"mentionsUpTo":`+message+`,"readVersion":0}`, 0, 0)
	read(`{"upTo":`+message+`}`, 0, 0)
	read(`{"from":`+message+`}`, 1, 1)
	read(`{"upTo":`+message+`,"readVersion":0}`, 1, 1)
	phone.expect("conflicting read positions", http.MethodPut, path+"read", `{"upTo":1,"from":1}`, http.StatusBadRequest)
	phone.expect("pinning the chat", http.MethodPut, path+"order", `{"pinned":true,"buffers":[`+room+`]}`, http.StatusNoContent)
	var order domain.BuffersOrdered
	if err := json.Unmarshal([]byte(laptop.next(t, "buffers-ordered").data), &order); err != nil {
		t.Fatal(err)
	}
	if !order.Pinned || !slices.Equal(order.Buffers, []domain.BufferID{line.Buffer}) {
		t.Fatalf("the other device got the wrong order: %+v", order)
	}
	phone.expect("muting the chat", http.MethodPut, path+"muted", `{"muted":true,"minutes":15}`, http.StatusOK)
	var updated domain.Buffer
	if err := json.Unmarshal([]byte(laptop.next(t, "buffer").data), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.ID != line.Buffer || !updated.Pinned || !updated.Muted || updated.MutedUntil == 0 || updated.Unread != 1 {
		t.Fatalf("the mute lost a conversation change: %+v", updated)
	}
}

func TestTheMentionChoicesReachTheOtherDeviceAndOlderClients(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	phone := newBrowser(t, server, "/api/")
	laptop := openStream(t, server, "")
	laptop.next(t, "snapshot")
	started.irc.Say("zeph", "reader", "a private hello")
	private := laptop.lineIDs(t, "a private hello")
	started.irc.Notice("HelpServ", "reader", "reader: a memo")
	notice := laptop.lineIDs(t, "reader: a memo")
	line, err := started.reader.Message(t.Context(), notice[len(notice)-1])
	if err != nil {
		t.Fatal(err)
	}
	chat, err := started.reader.Message(t.Context(), private[len(private)-1])
	if err != nil {
		t.Fatal(err)
	}
	listed := func(want ...string) {
		t.Helper()
		for _, path := range []string{"mentions?limit=10", "search?q=is%3Amention&limit=10"} {
			var found struct {
				Messages []domain.Message `json:"messages"`
				Hits     []domain.Message `json:"hits"`
			}
			if err := json.Unmarshal([]byte(phone.expect("listing mentions", http.MethodGet, path, "", http.StatusOK)), &found); err != nil {
				t.Fatal(err)
			}
			var texts []string
			for _, message := range append(found.Messages, found.Hits...) {
				texts = append(texts, message.Text)
			}
			if !slices.Equal(texts, want) {
				t.Fatalf("%s lists %q, want %q", path, texts, want)
			}
		}
	}
	snapshot := openStream(t, server, "").next(t, "snapshot").data
	if !strings.Contains(snapshot, `"mentionsExcluded":false`) || strings.Count(snapshot, `"mentionsExcluded":`) != strings.Count(snapshot, `"readUpTo":`) {
		t.Fatalf("a conversation arrived without its mention choice: %s", snapshot)
	}
	choose := func(buffer domain.BufferID, body string) domain.Buffer {
		t.Helper()
		response := phone.expect("choosing "+body, http.MethodPut, "buffers/"+strconv.FormatInt(int64(buffer), 10)+"/mentions", body, http.StatusOK)
		event := laptop.next(t, "buffer")
		var changed domain.Buffer
		if err := json.Unmarshal([]byte(event.data), &changed); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(response) != event.data || changed.ID != buffer {
			t.Fatalf("the phone got %s, the laptop %s", response, event.data)
		}
		return changed
	}
	listed("a private hello")
	if window := choose(line.Buffer, `{"excluded":false}`); window.MentionsExcluded || window.Mentions != 1 || window.HistoryVersion != 1 {
		t.Fatalf("including network notices gave %+v", window)
	}
	listed("reader: a memo", "a private hello")
	if room := choose(chat.Buffer, `{"excluded":true}`); !room.MentionsExcluded || room.Mentions != 0 || room.Unread != 1 || room.HistoryVersion != 1 {
		t.Fatalf("excluding the chat gave %+v", room)
	}
	listed("reader: a memo")
	room := "buffers/" + strconv.FormatInt(int64(chat.Buffer), 10)
	muted := phone.expect("an older client muting the chat", http.MethodPut, room+"/muted", `{"muted":true}`, http.StatusOK)
	if !strings.Contains(muted, `"mentionsExcluded":true`) {
		t.Fatalf("muting changed the mention choice: %s", muted)
	}
	window, err := started.reader.Buffer(t.Context(), line.Buffer)
	if err != nil {
		t.Fatal(err)
	}
	lounge, err := started.reader.BufferNamed(t.Context(), window.Network, "#lounge")
	if err != nil {
		t.Fatal(err)
	}
	phone.expect("a channel", http.MethodPut, "buffers/"+strconv.FormatInt(int64(lounge.ID), 10)+"/mentions", `{"excluded":true}`, http.StatusBadRequest)
	phone.expect("a missing conversation", http.MethodPut, "buffers/999/mentions", `{"excluded":true}`, http.StatusNotFound)
}

func TestPreferencesAreReadChangedAndStreamed(t *testing.T) {
	started := startRig(t, Config{})
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	watching := openStream(t, server, "")
	if snapshot := watching.next(t, "snapshot"); !strings.Contains(snapshot.data, `"preferences":{"imageMode":"optimized","imageFormat":"webp","imageQuality":85,"imageEdge":2048,"revision":0,"statusMessages":"grouped","networkClick":"messages","networkIcons":true,"unreadBadges":"all","gatherMuted":true,"emoticons":true,"emojiTone":0,"linkPreviews":false,"gifPlayback":"automatic","alertTiming":"away","neverPreview":[]}`) {
		t.Fatalf("the snapshot carries the preferences, got %s", snapshot.data)
	}
	call := func(method, body string) (int, string) {
		t.Helper()
		response := httptest.NewRecorder()
		started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), method, "/api/preferences", strings.NewReader(body)))
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	if status, body := call(http.MethodGet, ""); status != http.StatusOK || body != `{"imageMode":"optimized","imageFormat":"webp","imageQuality":85,"imageEdge":2048,"revision":0,"statusMessages":"grouped","networkClick":"messages","networkIcons":true,"unreadBadges":"all","gatherMuted":true,"emoticons":true,"emojiTone":0,"linkPreviews":false,"gifPlayback":"automatic","alertTiming":"away","neverPreview":[]}` {
		t.Fatalf("reading answered %d %s, want the defaults", status, body)
	}
	const hidden = `{"imageMode":"optimized","imageFormat":"webp","imageQuality":85,"imageEdge":2048,"revision":1,"statusMessages":"hidden","networkClick":"messages","networkIcons":true,"unreadBadges":"mentions","gatherMuted":true,"emoticons":true,"emojiTone":0,"linkPreviews":false,"gifPlayback":"hover-or-tap","alertTiming":"away","neverPreview":[]}`
	if status, body := call(http.MethodPatch, `{"statusMessages":"hidden","gifPlayback":"hover-or-tap","unreadBadges":"mentions"}`); status != http.StatusOK || body != hidden {
		t.Fatalf("changing answered %d %s, want %s", status, body, hidden)
	}
	if shared := watching.next(t, "preferences"); shared.data != hidden {
		t.Errorf("open streams hear about the change, got %s", shared.data)
	}
	status, body := call(http.MethodPatch, `{"statusMessages":"sometimes"}`)
	if status != http.StatusBadRequest || !strings.Contains(body, "grouped") || strings.Contains(body, "bouncer") {
		t.Errorf("an unknown mode answered %d %s, want 400 that names the modes", status, body)
	}
	if status, body := call(http.MethodGet, ""); status != http.StatusOK || body != hidden {
		t.Errorf("reading after a refused change answered %d %s, want %s", status, body, hidden)
	}
}

func TestAClientReportsActivityForItsOwnOpenStream(t *testing.T) {
	started := startRig(t, Config{})
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	watching := openStream(t, server, "")
	var opened struct {
		Connection string `json:"connection"`
	}
	if err := json.Unmarshal([]byte(watching.next(t, "snapshot").data), &opened); err != nil || opened.Connection == "" {
		t.Fatalf("the snapshot names no connection: %v", err)
	}
	for body, want := range map[string]int{
		`{"connection":"` + opened.Connection + `","active":true}`: http.StatusNoContent,
		`{"connection":"unknown","active":true}`:                   http.StatusNotFound,
		`[]`:                                                       http.StatusBadRequest,
	} {
		response := httptest.NewRecorder()
		started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/activity", strings.NewReader(body)))
		if response.Code != want {
			t.Errorf("%s answered %d %s, want %d", body, response.Code, response.Body, want)
		}
	}
}

func TestNetworksAreReorderedAndEveryDeviceHearsTheNewOrder(t *testing.T) {
	started := startRig(t, Config{})
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	call := func(method, path, body string) (int, string) {
		t.Helper()
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		started.handler.ServeHTTP(response, request)
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	ids := make([]string, 0, 2)
	for _, name := range []string{"one", "two"} {
		added, err := started.chat.AddNetwork(t.Context(), domain.NetworkConfig{
			Name: name, Address: started.irc.Addr(), Nick: "reader", Disabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, strconv.FormatInt(int64(added.ID), 10))
	}
	watching := openStream(t, server, "")
	watching.next(t, "snapshot")
	want := `{"networks":[` + ids[1] + `,` + ids[0] + `]}`
	if code, body := call(http.MethodPut, "/api/networks/order", want); code != http.StatusOK || body != want {
		t.Fatalf("the reorder answered %d %s, want 200 %s", code, body, want)
	}
	if heard := watching.next(t, "networks-ordered"); heard.data != want {
		t.Errorf("open streams heard %s, want %s", heard.data, want)
	}
	if code, body := call(http.MethodPut, "/api/networks/order", `{"networks":"first"}`); code != http.StatusBadRequest {
		t.Errorf("an order that is not a list answered %d %s, want 400", code, body)
	}
}

func TestNotificationsOnlyReachListeningStreamsAndDoNotAdvanceHistory(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server := httptest.NewServer(started.handler)
	t.Cleanup(server.Close)
	desktop := openStream(t, server, "?notifications=1")
	browser := openStream(t, server, "")
	desktop.next(t, "snapshot")
	browser.next(t, "snapshot")

	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = started.notifier.Run(t.Context(), func(ctx context.Context) (push.Feed, error) {
			_, feed, err := started.chat.Watch(ctx)
			if err == nil {
				started.irc.Say("zeph", "#lounge", "reader: hello")
			}
			return feed, err
		})
	}()
	t.Cleanup(func() {
		select {
		case <-done:
			if runErr != nil {
				t.Error(runErr)
			}
		case <-time.After(waitLimit):
			t.Error("notifier did not stop after cancellation")
		}
	})
	browser.lineIDs(t, "reader: hello")
	ids := desktop.lineIDs(t, "reader: hello")
	event := desktop.next(t, "notification")
	var got push.Note
	if event.id != "" || json.Unmarshal([]byte(event.data), &got) != nil || got.Message != ids[len(ids)-1] || got.Buffer == 0 || got.Title != "zeph in #lounge" || got.Body != "reader: hello" {
		t.Fatalf("expected a notification without a replay cursor, got %+v", event)
	}
	started.irc.Join("mira", "#attic")
	started.irc.Invite("mira", "reader", "#attic")
	event = desktop.next(t, "notification")
	var invite push.Note
	if err := json.Unmarshal([]byte(event.data), &invite); err != nil || invite.Title != "mira" || invite.Body != "You are invited to #attic." || invite.Kind != domain.BufferServer {
		t.Fatalf("the invite notified %+v", event)
	}
	started.irc.Say("zeph", "#lounge", "next line")
	deadline := time.After(waitLimit)
	for {
		select {
		case event := <-browser.events:
			if event.kind == "notification" {
				t.Fatalf("a browser using push received an extra event: %+v", event)
			}
			if event.kind == "message" && strings.Contains(event.data, "next line") {
				return
			}
		case <-deadline:
			t.Fatal("browser missed the next line")
		}
	}
}
