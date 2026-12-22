package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/push"
)

type registrationBody struct {
	*strings.Reader
	beforeRead func()
}

func (r *registrationBody) Read(b []byte) (int, error) {
	if r.beforeRead != nil {
		r.beforeRead()
		r.beforeRead = nil
	}
	return r.Reader.Read(b)
}

type alertFeed chan domain.Event

func (f alertFeed) Events() <-chan domain.Event { return f }
func (alertFeed) Lagged() <-chan struct{}       { return nil }
func (alertFeed) Close()                        {}

type pendingAlert chan chan struct{}

func (pendingAlert) MentionRead(context.Context, domain.MessageID) (bool, error) { return false, nil }

func (pendingAlert) UnreadMentions(context.Context) (int, error) { return 0, nil }

func (p pendingAlert) BufferMeta(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	release := make(chan struct{})
	select {
	case p <- release:
	case <-ctx.Done():
		return domain.Buffer{}, ctx.Err()
	}
	select {
	case <-release:
		return domain.Buffer{ID: id, Name: "#lounge"}, nil
	case <-ctx.Done():
		return domain.Buffer{}, ctx.Err()
	}
}

func TestPushFollowsTheSignedInDevice(t *testing.T) {
	ctx := t.Context()
	database := filepath.Join(t.TempDir(), "push.db")
	sent := make(chan string, 16)
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sent <- r.URL.Path:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer service.Close()
	start := time.Now().UTC().Truncate(time.Second)
	var advance atomic.Int64
	var accounts *auth.Accounts
	var store *history.Store
	var server *httptest.Server
	var check func(func(), ...string)
	var shutdown func()
	boot := func() {
		t.Helper()
		var err error
		store, err = history.Open(ctx, database)
		if err != nil {
			t.Fatal(err)
		}
		parts := newParts(t, store, nil, nil)
		accounts = parts.accounts(auth.Options{Now: func() time.Time { return start.Add(time.Duration(advance.Load())) }})
		pending := make(pendingAlert)
		notifier, err := push.New(ctx, store, pending, zerolog.Nop(), push.Options{CheckSession: parts.check, Hold: time.Millisecond, Client: service.Client()})
		if err != nil {
			t.Fatal(err)
		}
		parts.Notifier = notifier
		server = httptest.NewServer(parts.serve(Config{}))
		feed := make(alertFeed, 1)
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			select {
			case done <- notifier.Run(run, func(context.Context) (push.Feed, error) { return feed, nil }):
			default:
			}
		}()
		shutdown = func() {
			server.Close()
			stop()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(waitLimit):
				t.Error("notifier did not stop")
			}
			if err := store.Close(context.WithoutCancel(ctx)); err != nil {
				t.Error(err)
			}
		}
		var id domain.MessageID
		queue := func() chan struct{} {
			t.Helper()
			id++
			select {
			case feed <- domain.MessageAppended{Message: domain.Message{ID: id, Buffer: 1, Highlight: true, Text: "reader: hello"}}:
			case <-time.After(waitLimit):
				t.Fatal("notifier stopped taking messages")
			}
			select {
			case release := <-pending:
				return release
			case <-time.After(waitLimit):
				t.Fatal("alert never reached delivery")
				return nil
			}
		}
		release := queue()
		check = func(end func(), want ...string) {
			t.Helper()
			if end != nil {
				end()
			}
			close(release)
			release = queue()
			var got []string
			for range len(sent) {
				got = append(got, <-sent)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("push reached %v, want %v", got, want)
			}
			t.Logf("push reached %v", got)
		}
	}
	boot()
	defer func() { shutdown() }()
	phone, laptop := newBrowser(t, server, "/"), newBrowser(t, server, "/")
	const devices = "api/push/devices"
	const point = "BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM"
	const secret = "AAAAAAAAAAAAAAAAAAAAAA"
	const keys = `"keys":{"p256dh":"` + point + `","auth":"` + secret + `"}`
	register := func(device browser, path string, status int) {
		t.Helper()
		device.expect("register "+path, http.MethodPut, devices, `{"endpoint":"`+service.URL+path+`",`+keys+`}`, status)
	}
	legacy := domain.PushDevice{Endpoint: service.URL + "/phone", P256dh: point, Auth: secret}
	if err := store.SavePushDevice(ctx, legacy, 1, 16); err != nil {
		t.Fatal(err)
	}
	register(phone, "/phone", http.StatusUnauthorized)
	check(nil)
	phone.expect("setup", http.MethodPost, "api/auth/setup", owner, http.StatusCreated)
	check(nil)
	register(phone, "/phone", http.StatusNoContent)
	advance.Store(int64(24 * time.Hour))
	laptop.expect("sign in", http.MethodPost, "api/auth/login", owner, http.StatusOK)
	register(laptop, "/laptop", http.StatusNoContent)
	phone.expect("cannot unsubscribe the laptop", http.MethodDelete, devices+"?endpoint="+service.URL+"/laptop", "", http.StatusNoContent)
	check(nil, "/laptop", "/phone")
	check(func() { advance.Store(int64(30 * 24 * time.Hour)) }, "/laptop")
	advance.Store(int64(24 * time.Hour))
	check(nil, "/laptop")
	login := func() *http.Cookie {
		t.Helper()
		result := phone.call(http.MethodPost, "api/auth/login", owner)
		if result.status != http.StatusOK || len(result.cookies) != 1 {
			t.Fatal("phone login failed")
		}
		register(phone, "/phone", http.StatusNoContent)
		return result.cookies[0]
	}
	cookie := login()
	check(nil, "/laptop", "/phone")
	check(func() {
		if err := accounts.RevokeSession(ctx, auth.SessionID(cookie.Value)); err != nil {
			t.Fatal(err)
		}
	}, "/laptop")
	login()
	check(func() { phone.expect("logout", http.MethodPost, "api/auth/logout", "", http.StatusNoContent) }, "/laptop")
	register(phone, "/phone", http.StatusUnauthorized)
	shutdown()
	boot()
	laptop.server, phone.server = server, server
	check(nil, "/laptop")
	old := login()
	for i := range 14 {
		register(phone, "/stale-"+strconv.Itoa(i), http.StatusNoContent)
	}
	check(func() {
		late := &registrationBody{strings.NewReader(`{"endpoint":"` + service.URL + `/phone",` + keys + `}`), func() {
			laptop.expect("change password", http.MethodPut, "api/auth/password", `{"currentPassword":"correct horse","newPassword":"another password"}`, http.StatusOK)
			register(laptop, "/extra", http.StatusNoContent)
			phone.expect("new login", http.MethodPost, "api/auth/login", `{"username":"silt","password":"another password"}`, http.StatusOK)
			register(phone, "/phone", http.StatusNoContent)
		}}
		req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/"+devices, late)
		req.Header.Set("X-Requested-With", "blabbrr-test")
		req.AddCookie(old)
		response := httptest.NewRecorder()
		server.Config.Handler.ServeHTTP(response, req)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("registration finishing after password change returned %d", response.Code)
		}
	}, "/extra", "/laptop", "/phone")
	check(func() {
		if _, err := accounts.ResetPassword(ctx, "silt", "reset password"); err != nil {
			t.Fatal(err)
		}
	})
	const again = `{"username":"silt","password":"reset password","rememberMe":true,"lasting":`
	phone.expect("lasting sign-in", http.MethodPost, "api/auth/login", again+`true}`, http.StatusOK)
	register(phone, "/phone", http.StatusNoContent)
	laptop.expect("sign in for thirty days", http.MethodPost, "api/auth/login", again+`false}`, http.StatusOK)
	register(laptop, "/laptop", http.StatusNoContent)
	check(nil, "/laptop", "/phone")
	signedIn := advance.Load()
	check(func() { advance.Store(signedIn + int64(31*24*time.Hour)) }, "/phone")
	check(func() { advance.Store(signedIn + int64(366*24*time.Hour)) }, "/phone")
	check(func() {
		if err := accounts.SetDisabled(ctx, "silt", true); err != nil {
			t.Fatal(err)
		}
	})
}
