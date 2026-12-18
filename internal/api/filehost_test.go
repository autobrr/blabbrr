package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/oidc"
	"github.com/s0up4200/blabbrr/internal/simnet"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

func TestDedicatedFileHostname(t *testing.T) {
	const chat = "https://chat.test:8443/team/irc/"
	const files = "https://files.test/pub/"
	public, err := ParsePublic(chat, strings.TrimSuffix(files, "/"))
	if err != nil {
		t.Fatal(err)
	}
	base, err := ParseBase("/team/irc/")
	if err != nil {
		t.Fatal(err)
	}
	rig := freshRig(t, Config{}, simnet.Options{}, zerolog.Nop())
	parts := newParts(t, rig.store, rig.chat, fstest.MapFS{"index.html": {Data: []byte("chat")}})
	idp := localProvider(t, chat+"api/auth/oidc/callback")
	parts.OIDC, err = oidc.New(oidc.Config{Issuer: idp.issuer, ClientID: "chat", ClientSecret: "fixture", RedirectURL: idp.callback}, base.OIDCCallback())
	if err != nil {
		t.Fatal(err)
	}
	handler := parts.serve(Config{Base: base, Public: public})
	member := signedIn{next: handler, cookie: setUp(t, handler, chat)}
	checkHosting(t, member, chat, "enabled", files, uploadLimit)
	saved := put(t, member, chat+"api/uploads?name=note", "012345")
	relative, ok := strings.CutPrefix(saved.URL, files)
	if !ok || !strings.HasPrefix(relative, "uploads/") {
		t.Fatalf("wrong link %q", saved.URL)
	}

	backend := httptest.NewServer(handler)
	defer backend.Close()
	upstream, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewTLSServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(upstream)
		r.Out.Header.Set("X-Forwarded-Host", "chat.test:8443")
		r.Out.Header.Set("Forwarded", "host=files.test")
		if r.In.Host != "lost.test" {
			r.Out.Host = r.In.Host
		}
	}})
	defer proxy.Close()
	client := proxy.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	request := func(method, host, path string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, proxy.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if method == "GET" && strings.HasSuffix(path, "/note") {
			req.Header.Set("Range", "bytes=1-3")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header, string(body)
	}
	requirePlain404 := func(method, host, path string) {
		t.Helper()
		code, h, body := request(method, host, path)
		if code != 404 || body != "404 page not found\n" || h.Get("Location") != "" || h.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("%s %s%s: %d %q %v", method, host, path, code, body, h)
		}
	}

	for _, path := range []string{base.Path(), base.Path() + "api/auth/check-setup"} {
		if code, _, _ := request("GET", "CHAT.test.:8443", path); code != 200 {
			t.Fatalf("chat %s: %d", path, code)
		}
	}
	start := base.Path() + "api/auth/oidc/start"
	if code, h, _ := request("GET", "chat.test:8443", start); code != 303 || !strings.HasPrefix(h.Get("Location"), idp.issuer+"/authorize?") {
		t.Fatalf("OIDC start: %d", code)
	}
	path := "/pub/" + relative
	if code, h, body := request("GET", "FILES.test.:443", path); code != 206 || body != "123" || h.Get("Cache-Control") != "private, max-age=31536000, immutable" || h.Get("Set-Cookie") != "" {
		t.Fatalf("range: %d %q %v", code, body, h)
	}
	if code, h, body := request("HEAD", "files.test", path); code != 200 || body != "" || h.Get("Content-Length") != "6" {
		t.Fatalf("HEAD: %d %q %v", code, body, h)
	}
	for _, host := range []string{"chat.test", "chat.test:443", "files.test:80", "files.test:8443", "lost.test", "alias.test", "files.test.evil", "files.test..", "files.test:0443", "127.0.0.1"} {
		for _, p := range []string{path, start, base.prefix(), base.Path() + "api/auth/check-setup"} {
			requirePlain404("GET", host, p)
		}
	}
	for _, p := range []string{"/", "/pub", start, base.OIDCCallback(), "/" + relative, "/pub/uploads/missing/note", base.prefix(), base.Path(), base.Path() + relative, base.Path() + "api/auth/check-setup"} {
		requirePlain404("GET", "files.test", p)
	}
	for _, p := range []string{path, base.Path() + relative, "/pub/uploads", "/" + relative} {
		requirePlain404("GET", "chat.test:8443", p)
	}
	requirePlain404("POST", "files.test", path)
	requirePlain404("POST", "files.test", base.Path()+"api/uploads")
}

func TestDedicatedFileHostnameStaysReservedWhenDisabled(t *testing.T) {
	public, err := ParsePublic("http://chat.test:80/", "https://files.test:9443/")
	if err != nil {
		t.Fatal(err)
	}
	rig := freshRig(t, Config{}, simnet.Options{}, zerolog.Nop())
	parts := newParts(t, rig.store, rig.chat, fstest.MapFS{"index.html": {Data: []byte("chat")}})
	parts.Uploads = &uploads.Store{}
	handler := parts.serve(Config{Public: public})
	for _, host := range []string{"chat.test", "chat.test:80"} {
		if got := send(t, handler, "GET", "http://"+host+"/", nil); got.Code != 200 || got.Body.String() != "chat" {
			t.Fatalf("chat at %s: %d", host, got.Code)
		}
	}
	for _, host := range []string{"files.test:9443", "files.test", "chat.test:443", "alias.test"} {
		for _, path := range []string{"/", "/api/auth/check-setup", "/uploads/abcdefghijklmnop/note"} {
			for _, method := range []string{"GET", "HEAD", "POST"} {
				got := send(t, handler, method, "http://"+host+path, nil, "Range", "bytes=0-1")
				if got.Code != 404 || got.Header().Get("Content-Type") != "text/plain; charset=utf-8" || got.Header().Get("Location") != "" {
					t.Errorf("%s %s%s: %d %v", method, host, path, got.Code, got.Header())
				}
			}
		}
	}
}

func TestFilePathsInsideChatNeverRedirect(t *testing.T) {
	const chat = "https://chat.test/"
	for _, files := range []string{"https://files.test:9443/", "https://files.test:9443/docs/public/"} {
		public, err := ParsePublic(chat, files)
		if err != nil {
			t.Fatal(err)
		}
		rig := freshRig(t, Config{Public: public}, simnet.Options{}, zerolog.Nop())
		member := signedIn{next: rig.raw, cookie: setUp(t, rig.raw, chat)}
		saved := put(t, member, chat+"api/uploads?name=note", "text")
		if got := send(t, rig.raw, "GET", saved.URL, nil); got.Code != 200 || got.Body.String() != "text" {
			t.Fatalf("public download returned %d", got.Code)
		}
		for _, wrong := range []string{strings.Replace(saved.URL, "files.test:9443", "chat.test", 1), strings.Replace(saved.URL, ":9443", "", 1)} {
			if got := send(t, rig.raw, "GET", wrong, nil); got.Code != 404 || got.Body.String() != "404 page not found\n" || got.Header().Get("Location") != "" {
				t.Errorf("wrong host returned %d %q", got.Code, got.Body.String())
			}
		}
	}
}
