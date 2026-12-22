package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRuneOIDC(t *testing.T) {
	started := startRig(t, Config{})
	started.joinLounge(t)
	server, p := oidcServer(t, started, "Ada", "")
	web, desktop := newBrowser(t, server, "/chat/"), newBrowser(t, server, "/chat/")
	follow(t, web, authorize(t, web, p, "Ada").String())
	verifier := rand.Text() + rand.Text()
	challenge := sha256.Sum256([]byte(verifier))
	var random [32]byte
	rand.Read(random[:])
	state := hex.EncodeToString(random[:])
	start := fmt.Sprintf("%s/chat/api/auth/oidc/rune?port=49152&state=%s&challenge=%x", server.URL, state, challenge)
	path := strings.TrimPrefix(start, server.URL+"/chat/")
	web.expect("sibling site", http.MethodGet, path, "", 400, "Sec-Fetch-Site", "same-site")
	web.expect("subresource", http.MethodGet, path, "", 400, "Sec-Fetch-Mode", "no-cors")
	attempt := func(name string) string {
		t.Helper()
		provider := follow(t, web, start)
		if provider.Hostname() != "127.0.0.1" || provider.Query().Get("redirect_uri") != p.callback {
			t.Fatal("did not use shared provider registration")
		}
		q := provider.Query()
		q.Set("login_hint", name)
		provider.RawQuery = q.Encode()
		callback := follow(t, web, provider.String())
		next := follow(t, web, callback.String())
		if next.Scheme != "http" || next.Host != "127.0.0.1:49152" || next.Path != "/blabbrr" || next.Query().Get("state") != state || len(next.Query()) != 2 {
			t.Fatal("invalid loopback return")
		}
		if again := follow(t, web, callback.String()); again.Host == next.Host {
			t.Fatal("callback replayed")
		}
		return next.Query().Get("code")
	}
	const redeem = "api/auth/oidc/rune/redeem"
	body := func(code, proof string, remember bool) string {
		return fmt.Sprintf(`{"code":%q,"verifier":%q,"rememberMe":%t,"lasting":%t}`, code, proof, remember, remember)
	}
	for _, name := range []string{"cancel", "Bryn", "wrong-nonce"} {
		if attempt(name) != "" {
			t.Fatal("grant on refused sign-in")
		}
	}
	code := attempt("Ada")
	if code == "" {
		t.Fatal("missing grant")
	}
	second, _ := oidcServer(t, startRig(t, Config{}), "Ada", "")
	newBrowser(t, second, "/chat/").expect("other server", http.MethodPost, redeem, body(code, verifier, true), 401)
	desktop.expect("wrong app", http.MethodPost, redeem, body(code, rand.Text(), true), 401)
	desktop.expect("not signed in", http.MethodGet, "api/auth/me", "", 401)
	p.offset.Add(int64(61 * time.Second))
	desktop.expect("expired", http.MethodPost, redeem, body(code, verifier, true), 401)
	for _, remember := range []bool{true, false} {
		code := attempt("Ada")
		result := desktop.call(http.MethodPost, redeem, body(code, verifier, remember))
		const year = 366 * 24 * 60 * 60
		if result.status != 200 || !strings.Contains(result.body, `"method":"oidc"`) || len(result.cookies) != 1 {
			t.Fatal("no Rune session", result.status)
		}
		if age := result.cookies[0].MaxAge; remember && age <= year || !remember && age != 0 {
			t.Fatal("wrong Rune session lifetime", remember, age)
		}
		fromPage := newBrowser(t, server, "/chat/").call(http.MethodPost, redeem, body(attempt("Ada"), verifier, true), "Origin", server.URL)
		if fromPage.status != 200 || len(fromPage.cookies) != 1 || fromPage.cookies[0].MaxAge <= 0 || fromPage.cookies[0].MaxAge > year {
			t.Fatal("a page got a lasting sign-in", fromPage.status)
		}
		other := newBrowser(t, server, "/chat/")
		other.expect("code used twice", http.MethodPost, redeem, body(code, verifier, true), 401)
		if !strings.Contains(desktop.expect("same account", http.MethodGet, "api/auth/me", "", 200), `"method":"oidc"`) {
			t.Fatal("not an OIDC session")
		}
		desktop.expect("no password changes", http.MethodPut, "api/auth/password", "{}", 403)
		desktop.expect("sign out", http.MethodPost, "api/auth/logout", "", 204)
		web.expect("browser still signed in", http.MethodGet, "api/auth/me", "", 200)
	}
	for _, port := range []string{"0", "80", "65536", "49152/other", "49152@other.invalid"} {
		web.expect("invalid return", http.MethodGet, "api/auth/oidc/rune?port="+url.QueryEscape(port)+"&state="+state+fmt.Sprintf("&challenge=%x", challenge), "", 400)
	}
}
