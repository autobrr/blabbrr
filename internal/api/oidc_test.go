package api

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/oidc"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type testProvider struct {
	issuer      string
	callback    string
	key         *rsa.PrivateKey
	offset      atomic.Int64
	discoveries atomic.Int64
	down        atomic.Bool
}

func localProvider(t *testing.T, callback string) *testProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &testProvider{key: key, callback: callback}
	server := httptest.NewUnstartedServer(p)
	p.issuer = "http://" + server.Listener.Addr().String()
	server.Start()
	t.Cleanup(server.Close)
	return p
}

func (p *testProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		p.discoveries.Add(1)
		if p.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.MarshalWrite(w, map[string]string{
			"issuer": p.issuer, "authorization_endpoint": p.issuer + "/authorize", "token_endpoint": p.issuer + "/token",
			"jwks_uri": p.issuer + "/keys", "userinfo_endpoint": p.issuer + "/userinfo",
		})
	case "/keys":
		_ = json.MarshalWrite(w, map[string]any{"keys": []map[string]string{{"kty": "RSA", "e": "AQAB", "n": base64.RawURLEncoding.EncodeToString(p.key.N.Bytes())}}})
	case "/authorize":
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" || q.Get("response_type") != "code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		identity := q.Get("login_hint")
		code := identity + "." + q.Get("nonce") + "." + q.Get("code_challenge")
		result := url.Values{"state": {q.Get("state")}, "code": {code}}
		if identity == "cancel" {
			result.Del("code")
			result.Set("error", "access_denied")
		}
		if q.Get("redirect_uri") != p.callback {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Location", p.callback+"?"+result.Encode())
		w.WriteHeader(http.StatusSeeOther)
	case "/token":
		client, secret, _ := r.BasicAuth()
		parts := strings.Split(r.FormValue("code"), ".")
		challenge := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("redirect_uri") != p.callback || client != "chat" || secret != "fixture" || len(parts) != 3 || parts[2] != base64.RawURLEncoding.EncodeToString(challenge[:]) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		name := parts[0]
		now := time.Now()
		claims := jwt.MapClaims{"sub": name, "iss": p.issuer, "nonce": parts[1], "aud": "chat", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "preferred_username": "different"}
		switch name {
		case "wrong-issuer":
			claims["iss"] = "https://other.example.test"
		case "wrong-audience":
			claims["aud"] = "other"
		case "wrong-party":
			claims["azp"] = "other"
		case "multiple":
			claims["aud"], claims["azp"] = []string{"other", "chat"}, "chat"
		case "ambiguous-audience":
			claims["aud"] = []string{"other", "chat"}
		case "wrong-hash":
			claims["at_hash"] = "other"
		case "wrong-nonce":
			claims["nonce"] = "other"
		case "expired":
			claims["exp"] = now.Add(-time.Hour).Unix()
		case "no-subject":
			delete(claims, "sub")
		case "similar":
			claims["email"], claims["email_verified"] = "owner@example.teſt", true
		case "verified":
			claims["email"], claims["email_verified"] = "OWNER@example.test", true
		case "unverified", "split":
			claims["email"] = "owner@example.test"
		case "exchange-error":
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(p.key)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if name == "bad-signature" {
			signed += "broken"
		}
		_ = json.MarshalWrite(w, map[string]string{"id_token": signed, "access_token": name, "token_type": "Bearer"})
	case "/userinfo":
		name := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		info := map[string]any{"sub": name}
		switch name {
		case "mismatch", "userinfo":
			info["email"], info["email_verified"] = "owner@example.test", true
			if name == "mismatch" {
				info["sub"] = "someone-else"
			}
		case "split":
			info["email_verified"] = true
		}
		_ = json.MarshalWrite(w, info)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func oidcServer(t *testing.T, started rig, subject, email string) (*httptest.Server, *testProvider) {
	t.Helper()
	return configuredServer(t, started, subject, email, false)
}

func configuredServer(t *testing.T, started rig, subject, email string, required bool) (*httptest.Server, *testProvider) {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	base, err := ParseBase("/chat/")
	if err != nil {
		t.Fatal(err)
	}
	p := localProvider(t, "http://"+server.Listener.Addr().String()+"/chat/api/auth/oidc/callback")
	policy, err := auth.NewOIDCPolicy(p.issuer, subject, email)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	provider, err := oidc.New(oidc.Config{
		Issuer: p.issuer, ClientID: "chat", ClientSecret: "fixture",
		RedirectURL: p.callback,
		Now:         func() time.Time { return now.Add(time.Duration(p.offset.Load())) },
	}, base.OIDCCallback())
	if err != nil {
		t.Fatal(err)
	}
	parts := newParts(t, started.store, started.chat, nil)
	parts.Accounts = auth.New(started.store, auth.Options{OIDC: policy, DisableBuiltInLogin: required, AutoRedirect: required})
	if err := parts.Accounts.ApplyPolicy(t.Context()); err != nil {
		t.Fatal(err)
	}
	parts.OIDC = provider
	server.Config.Handler = New(parts, Config{Base: base})
	server.Start()
	return server, p
}

func follow(t *testing.T, b browser, target string) *url.URL {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal("invalid destination")
	}
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal("could not reach sign-in endpoint")
	}
	defer res.Body.Close()
	next, err := res.Location()
	if err != nil || res.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected a redirect, got %d", res.StatusCode)
	}
	return next
}

func authorize(t *testing.T, b browser, p *testProvider, name string) *url.URL {
	t.Helper()
	provider := follow(t, b, b.server.URL+b.base+"api/auth/oidc/start?remember=true")
	if provider.Scheme+"://"+provider.Host != p.issuer || provider.Query().Get("redirect_uri") != b.server.URL+b.base+"api/auth/oidc/callback" {
		t.Fatal("wrong issuer or callback")
	}
	query := provider.Query()
	query.Set("login_hint", name)
	provider.RawQuery = query.Encode()
	return follow(t, b, provider.String())
}

func TestOIDCSignIn(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server, p := oidcServer(t, started, "", "")
	device := func(name string) browser {
		t.Helper()
		b := newBrowser(t, server, "/chat/")
		if !strings.Contains(b.expect("configured", http.MethodGet, "api/auth/check-setup", "", 200), `"oidc":true`) {
			t.Fatal("no provider offered")
		}
		callback := authorize(t, b, p, name)
		if next := follow(t, b, callback.String()); next.String() != server.URL+b.base+"?signin=complete" {
			t.Fatal("did not return to chat")
		}
		if !strings.Contains(b.expect("shared account", http.MethodGet, "api/auth/me", "", 200), `"username":"silt"`) {
			t.Fatal("lost the original username")
		}
		return b
	}
	a, b := device("Ada"), device("Bryn")
	a.expect("no password rotation from OpenID Connect", http.MethodPut, "api/auth/password", `{"currentPassword":"correct horse","newPassword":"another password"}`, http.StatusForbidden)
	a.expect("sign out one device", http.MethodPost, "api/auth/logout", "", 204)
	a.expect("signed out", http.MethodGet, "api/auth/me", "", 401)
	b.expect("still signed in", http.MethodGet, "api/auth/me", "", 200)
}

func TestOIDCReturnsToTheRequestedMessage(t *testing.T) {
	started := startRig(t, Config{})
	server, p := oidcServer(t, started, "Ada", "")
	const target = "buffer=12&message=345"
	for _, tc := range []struct{ query, name, want string }{
		{target, "Ada", target + "&remember=false&signin=complete"},
		{target, "cancel", target + "&remember=false&signin=failed"},
		{target, "Bryn", target + "&remember=false&signin=failed"},
		{"message=345", "Ada", "remember=false&signin=complete"},
		{"buffer=12&message=-3", "Ada", "remember=false&signin=complete"},
		{"return=https://example.test/&buffer=12&message=345", "Ada", target + "&remember=false&signin=complete"},
	} {
		b := newBrowser(t, server, "/chat/")
		start := server.URL + b.base + "api/auth/oidc/start?remember=false&" + tc.query
		location := follow(t, b, start)
		if location.Query().Has("buffer") || location.Query().Has("message") || location.Query().Get("redirect_uri") != p.callback {
			t.Fatal("sent a chat destination to the provider")
		}
		callback := follow(t, b, location.String()+"&login_hint="+tc.name)
		next := follow(t, b, callback.String()+"&buffer=8&message=9")
		if next.String() != server.URL+b.base+"?"+tc.want {
			t.Errorf("%s returned to %s, want /chat/?%s", tc.name, next.RequestURI(), tc.want)
		}
	}
}

func TestOIDCCallbackRequiresOneVerifiedIdentity(t *testing.T) {
	started := startRig(t, Config{})
	for _, rule := range []struct {
		subject, email   string
		allowed, refused []string
	}{
		{"", "", []string{"any", "multiple"}, []string{
			"cancel", "wrong-issuer", "wrong-audience", "wrong-party", "ambiguous-audience", "wrong-hash",
			"wrong-nonce", "no-subject", "expired", "exchange-error", "bad-signature", "mismatch",
		}},
		{"Ada", "", []string{"Ada"}, []string{"ada", "other"}},
		{"", "owner@example.test", []string{"verified", "userinfo"}, []string{"unverified", "similar", "split", "mismatch"}},
	} {
		server, provider := oidcServer(t, started, rule.subject, rule.email)
		for _, name := range rule.allowed {
			b := newBrowser(t, server, "/chat/")
			callback := authorize(t, b, provider, name)
			follow(t, b, callback.String())
			b.expect(name, http.MethodGet, "api/auth/me", "", 200)
		}
		for _, name := range rule.refused {
			b := newBrowser(t, server, "/chat/")
			callback := authorize(t, b, provider, name)
			refused(t, b, callback, name, true)
		}
	}
}

func refused(t *testing.T, b browser, callback *url.URL, name string, remember bool) {
	t.Helper()
	next := follow(t, b, callback.String())
	want := "?signin=failed"
	if !remember {
		want = "?remember=false&signin=failed"
	}
	if next.String() != b.server.URL+b.base+want {
		t.Fatalf("%s did not return to sign-in", name)
	}
	b.expect(name, http.MethodGet, "api/auth/me", "", 401)
	b.expect(name, http.MethodGet, "api/events", "", 401)
}

func TestOIDCTabsKeepIndependentAttempts(t *testing.T) {
	started := startRig(t, Config{})
	server, p := oidcServer(t, started, "", "")
	b := newBrowser(t, server, "/chat/")
	first := authorize(t, b, p, "cancel")
	second := authorize(t, b, p, "Ada")
	refused(t, b, first, "first tab cancelled", true)
	follow(t, b, second.String())
	b.expect("second tab completed", http.MethodGet, "api/auth/me", "", 200)
}

func TestOIDCExpiredAttemptKeepsTheMessageForRetry(t *testing.T) {
	started := startRig(t, Config{})
	server, p := oidcServer(t, started, "", "")
	b := newBrowser(t, server, "/chat/")
	start := server.URL + b.base + "api/auth/oidc/start?remember=true&buffer=3&message=7"
	location := follow(t, b, start)
	callback := follow(t, b, location.String()+"&login_hint=Ada")
	p.offset.Store(int64(oidc.AttemptLifetime + time.Second))
	authorize(t, newBrowser(t, server, "/chat/"), p, "Bryn")
	next := follow(t, b, callback.String())
	if next.String() != server.URL+b.base+"?buffer=3&message=7&signin=failed" {
		t.Errorf("expired attempt returned to %s", next.RequestURI())
	}
	b.expect("expired attempt", http.MethodGet, "api/auth/me", "", 401)
}

func TestOIDCAttemptsAreBoundToOneBrowserAndExpire(t *testing.T) {
	started := startRig(t, Config{})
	server, p := oidcServer(t, started, "", "")
	first := newBrowser(t, server, "/chat/")
	other := newBrowser(t, server, "/chat/")
	callback := authorize(t, first, p, "Ada")
	refused(t, other, callback, "another browser", false)
	binding := first.client.Jar.Cookies(callback)
	follow(t, first, callback.String())
	first.expect("first completion", http.MethodGet, "api/auth/me", "", 200)
	first.expect("logout", http.MethodPost, "api/auth/logout", "", 204)
	first.client.Jar.SetCookies(callback, binding)
	refused(t, first, callback, "repeated completion", false)
	next := authorize(t, first, p, "Ada")
	if next.Query().Get("state") == callback.Query().Get("state") {
		t.Fatal("state was reused")
	}
	refused(t, first, callback, "wrong state", false)
	next = authorize(t, first, p, "Ada")
	p.offset.Store(int64(oidc.AttemptLifetime))
	refused(t, first, next, "expired attempt", true)
}

func TestOIDCDiscoveryIsLimitedBeforeContactingTheProvider(t *testing.T) {
	started := startRig(t, Config{})
	server, p := oidcServer(t, started, "", "")
	b := newBrowser(t, server, "/chat/")
	target := server.URL + b.base + "api/auth/oidc/start"
	for range 40 {
		before := p.discoveries.Load()
		if follow(t, b, target).Query().Get("signin") == "failed" {
			if p.discoveries.Load() != before {
				t.Fatal("limited attempt still contacted provider")
			}
			p.offset.Store(int64(time.Second))
			authorize(t, b, p, "Ada")
			return
		}
	}
	t.Fatal("sign-in starts were not limited")
}

func TestOIDCOutageKeepsThePasswordPolicyAndActiveSessions(t *testing.T) {
	started := startRig(t, Config{})
	server, p := configuredServer(t, started, "", "", true)
	device := newBrowser(t, server, "/chat/")
	follow(t, device, authorize(t, device, p, "Ada").String())
	p.down.Store(true)
	b := newBrowser(t, server, "/chat/")
	follow(t, b, server.URL+b.base+"api/auth/oidc/start")
	b.expect("old client setup", http.MethodPost, "api/auth/setup", owner, http.StatusConflict)
	b.expect("old client password", http.MethodPost, "api/auth/login", owner, http.StatusUnauthorized)
	check := func(body string, fields ...string) {
		t.Helper()
		for _, field := range fields {
			if !strings.Contains(body, field) {
				t.Fatalf("missing %s in sign-in policy", field)
			}
		}
	}
	check(b.expect("outage", http.MethodGet, "api/auth/check-setup", "", 200), `"mode":"oidc"`, `"oidcAvailable":false`, `"autoRedirect":true`)
	before := p.discoveries.Load()
	check(device.expect("connected", http.MethodGet, "api/auth/me", "", 200), `"method":"oidc"`, `"mode":"oidc"`)
	if p.discoveries.Load() != before {
		t.Fatal("checking an active device contacted the provider")
	}
	p.down.Store(false)
	check(b.expect("retry", http.MethodGet, "api/auth/check-setup?retry=true", "", 200), `"oidcAvailable":true`)
	follow(t, b, authorize(t, b, p, "Bryn").String())
	b.expect("new sign-in", http.MethodGet, "api/auth/me", "", 200)
}

func TestFreshOIDCSetupStaysClosedAfterProviderRemoval(t *testing.T) {
	started := freshRig(t, Config{}, simnet.Options{}, zerolog.Nop())
	server, p := oidcServer(t, started, "", "")
	b := newBrowser(t, server, "/chat/")
	checkClosed := func(b browser, mode string) {
		t.Helper()
		reply := b.expect("setup", http.MethodGet, "api/auth/check-setup", "", 200)
		if !strings.Contains(reply, `"setupRequired":false`) || !strings.Contains(reply, `"mode":"`+mode+`"`) {
			t.Fatalf("unexpected setup state: %s", reply)
		}
		b.expect("no setup", http.MethodPost, "api/auth/setup", owner, http.StatusConflict)
		b.expect("no password", http.MethodPost, "api/auth/login", owner, http.StatusUnauthorized)
	}
	checkClosed(b, "oidc")
	follow(t, b, authorize(t, b, p, "Ada").String())
	reply := b.expect("first sign-in", http.MethodGet, "api/auth/me", "", 200)
	if !strings.Contains(reply, `"username":"blabbrr"`) || !strings.Contains(reply, `"mode":"oidc"`) {
		t.Fatalf("first sign-in changed the account: %s", reply)
	}
	server.Close()
	local := httptest.NewServer(started.raw)
	t.Cleanup(local.Close)
	checkClosed(newBrowser(t, local, "/"), "none")
}
