package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

const pngHead = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

type uploaded struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type unsized struct{ io.Reader }

type counted struct {
	io.Reader
	reads *int
}

func (c counted) Read(part []byte) (int, error) {
	*c.reads++
	return c.Reader.Read(part)
}

func send(t *testing.T, handler http.Handler, method, target string, body io.Reader, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), method, target, body)
	for index := 0; index+1 < len(headers); index += 2 {
		request.Header.Set(headers[index], headers[index+1])
	}
	handler.ServeHTTP(response, request)
	return response
}

func put(t *testing.T, handler http.Handler, target, body string) uploaded {
	t.Helper()
	response := send(t, handler, http.MethodPost, target, strings.NewReader(body))
	var saved uploaded
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil || response.Code != http.StatusCreated {
		t.Fatalf("uploading to %s answered %d %s (%v), want the link", target, response.Code, response.Body.String(), err)
	}
	return saved
}

func uploadServer(t *testing.T, limit int64, config Config) (http.Handler, http.Handler) {
	t.Helper()
	return storedUploadServer(t, limit, config, nil)
}

// budgetServer counts uploads against b.
func budgetServer(t *testing.T, limit int64, b *capacity.Budget) (http.Handler, http.Handler) {
	t.Helper()
	return storedUploadServer(t, limit, Config{}, b)
}

func storedUploadServer(t *testing.T, limit int64, config Config, b *capacity.Budget) (http.Handler, http.Handler) {
	t.Helper()
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	parts := newParts(t, store, bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming}), fstest.MapFS{})
	files, err := uploads.Open(filepath.Join(t.TempDir(), "sized"), limit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = files.Close() })
	parts.Uploads = files
	parts.Storage = b
	raw := parts.serve(config)
	return signedIn{next: raw, cookie: setUp(t, raw, config.Public.ChatAddress(config.Base.Path()))}, raw
}

func TestAnUploadedFileIsServedToAnyoneWhoHasItsLink(t *testing.T) {
	member, stranger := uploadServer(t, uploadLimit, Config{})
	saved := put(t, member, "/api/uploads?name=My+holiday+bl%C3%A5b%C3%A6r.PNG", pngHead+"pixels")
	token, _, _ := strings.Cut(strings.TrimPrefix(saved.URL, "uploads/"), "/")
	if saved.Name != "My-holiday-blåbær.PNG" || saved.Size != int64(len(pngHead)+6) || saved.URL != "uploads/"+token+"/My-holiday-bl%C3%A5b%C3%A6r.PNG" || len(token) != 16 {
		t.Fatalf("the upload answered %+v, want the cleaned name, the size and a link under uploads/", saved)
	}

	shown := send(t, stranger, http.MethodGet, "/"+saved.URL, nil)
	if shown.Code != http.StatusOK || shown.Body.String() != pngHead+"pixels" {
		t.Fatalf("the link answered %d %q, want the file", shown.Code, shown.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type":            "image/png",
		"Content-Disposition":     "inline; filename*=utf-8''My-holiday-bl%C3%A5b%C3%A6r.PNG",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox",
		"Cache-Control":           "private, max-age=31536000, immutable",
	} {
		if got := shown.Header().Get(name); got != want {
			t.Errorf("the file is served with %s %q, want %q", name, got, want)
		}
	}
	if shown.Header().Get("Set-Cookie") != "" {
		t.Errorf("the public link set a cookie: %q", shown.Header().Get("Set-Cookie"))
	}
	if head := send(t, stranger, http.MethodHead, "/"+saved.URL, nil); head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "22" {
		t.Errorf("HEAD answered %d with %d bytes and length %q, want the headers alone", head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
	}
	if part := send(t, stranger, http.MethodGet, "/"+saved.URL, nil, "Range", "bytes=1-3"); part.Code != http.StatusPartialContent || part.Body.String() != "PNG" {
		t.Errorf("a range request answered %d %q, want the three bytes asked for", part.Code, part.Body.String())
	}
	spelled := "/uploads/" + token + "/My%2Dholiday-bl%C3%A5b%C3%A6r.PNG"
	if again := send(t, stranger, http.MethodGet, spelled, nil); again.Code != http.StatusOK || again.Body.String() != pngHead+"pixels" {
		t.Errorf("the link with a letter escaped differently answered %d, want the file", again.Code)
	}

	page := put(t, member, "/api/uploads?name=page.html", "<!DOCTYPE html><script>alert(document.cookie)</script>")
	if served := send(t, stranger, http.MethodGet, "/"+page.URL, nil); served.Header().Get("Content-Type") != "text/plain; charset=utf-8" || served.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("a web page is served as %q, want plain text that no browser runs", served.Header().Get("Content-Type"))
	}
	tool := put(t, member, "/api/uploads?name=tool.exe", "MZ\x90\x00\x03\x00\x00\x00")
	if served := send(t, stranger, http.MethodGet, "/"+tool.URL, nil); served.Header().Get("Content-Type") != "application/octet-stream" || served.Header().Get("Content-Disposition") != "attachment; filename=tool.exe" {
		t.Errorf("a program is served as %q with %q, want a download", served.Header().Get("Content-Type"), served.Header().Get("Content-Disposition"))
	}
	unnamed := put(t, member, "/api/uploads", "words")
	if unnamed.Name != "file" || !strings.HasSuffix(unnamed.URL, "/file") {
		t.Errorf("an upload without a name answered %+v, want it called file", unnamed)
	}

	for _, missing := range []string{
		"/uploads/" + token + "/other.png",
		"/uploads/" + strings.Repeat("a", 16) + "/My-holiday-bl%C3%A5b%C3%A6r.PNG",
		"/uploads/" + token + "/..%2F" + token + "%2FMy-holiday-bl%C3%A5b%C3%A6r.PNG",
	} {
		if answer := send(t, stranger, http.MethodGet, missing, nil); answer.Code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 404", missing, answer.Code)
		}
	}
}

func TestOnlySomeoneSignedInCanUpload(t *testing.T) {
	member, stranger := uploadServer(t, uploadLimit, Config{})
	if answer := send(t, stranger, http.MethodPost, "/api/uploads?name=a.txt", strings.NewReader("words"), "X-Requested-With", "blabbrr-test"); answer.Code != http.StatusUnauthorized {
		t.Fatalf("an upload without a session answered %d, want 401", answer.Code)
	}
	cookie := member.(signedIn).cookie
	if answer := send(t, stranger, http.MethodPost, "/api/uploads?name=a.txt", strings.NewReader("words"), "Cookie", cookie.Name+"="+cookie.Value); answer.Code != http.StatusForbidden {
		t.Fatalf("an upload without X-Requested-With answered %d, want 403", answer.Code)
	}
	if answer := send(t, member, http.MethodPost, "/api/uploads?name=a.txt", strings.NewReader("words"), "Sec-Fetch-Site", "cross-site"); answer.Code != http.StatusForbidden {
		t.Fatalf("an upload from another site answered %d, want 403", answer.Code)
	}
	if answer := send(t, member, http.MethodGet, "/api/uploads", nil); answer.Code != http.StatusNotFound && answer.Code != http.StatusMethodNotAllowed {
		t.Fatalf("listing the uploads answered %d, want no such thing", answer.Code)
	}
}

func TestAnUploadOverTheLimitIsRefusedWithTheLimit(t *testing.T) {
	member, _ := uploadServer(t, uploadLimit, Config{})
	const refusal = `{"error":"the file is larger than the 2 MB this server takes"}`
	exact := strings.Repeat("x", uploadLimit)
	if saved := put(t, member, "/api/uploads?name=exact.txt", exact); saved.Size != uploadLimit {
		t.Fatalf("a file of exactly the limit was saved as %d bytes", saved.Size)
	}
	if answer := send(t, member, http.MethodPost, "/api/uploads?name=big.txt", strings.NewReader(exact+"x")); answer.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(answer.Body.String()) != refusal {
		t.Fatalf("a file one byte over answered %d %s, want 413 and the limit", answer.Code, answer.Body.String())
	}
	if answer := send(t, member, http.MethodPost, "/api/uploads?name=big.txt", unsized{strings.NewReader(exact + "x")}); answer.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(answer.Body.String()) != refusal {
		t.Fatalf("a file one byte over that did not say its size answered %d %s, want 413 and the limit", answer.Code, answer.Body.String())
	}
	reads := 0
	announced := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/uploads?name=big.txt", counted{strings.NewReader("x"), &reads})
	announced.ContentLength = uploadLimit + 1
	early := httptest.NewRecorder()
	member.ServeHTTP(early, announced)
	if early.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(early.Body.String()) != refusal || reads != 0 {
		t.Fatalf("a file that says it is over the limit answered %d %s after %d reads, want 413 before any of it is read", early.Code, early.Body.String(), reads)
	}
	if answer := send(t, member, http.MethodPost, "/api/uploads?name=empty.txt", strings.NewReader("")); answer.Code != http.StatusBadRequest || !strings.Contains(answer.Body.String(), `"the file is empty"`) {
		t.Fatalf("an empty file answered %d %s, want 400", answer.Code, answer.Body.String())
	}
	if me := send(t, member, http.MethodGet, "/api/auth/me", nil); !strings.Contains(me.Body.String(), `"uploadLimit":2097152`) {
		t.Fatalf("the account reads %s, want the upload limit in bytes", me.Body.String())
	}

	small, _ := uploadServer(t, 10, Config{})
	if answer := send(t, small, http.MethodPost, "/api/uploads?name=big.txt", strings.NewReader("12345678901")); !strings.Contains(answer.Body.String(), "larger than the 10 bytes this server takes") {
		t.Fatalf("a limit below a megabyte reads %s, want it in bytes", answer.Body.String())
	}
}

func checkHosting(t *testing.T, member http.Handler, base, status, readBase string, limit int64) {
	t.Helper()
	me := send(t, member, http.MethodGet, base+"api/auth/me", nil)
	var reply struct {
		UploadLimit int64 `json:"uploadLimit"`
		Local       struct {
			Status   string `json:"status"`
			ReadBase string `json:"readBase"`
			Limit    int64  `json:"limit"`
		} `json:"localHosting"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &reply); err != nil || reply.Local.Status != status || reply.Local.ReadBase != readBase || reply.Local.Limit != limit || reply.UploadLimit != limit {
		t.Errorf("want %s, %q and %d bytes, got %s (%v)", status, readBase, limit, me.Body.String(), err)
	}
}

func TestUploadsCanBeTurnedOff(t *testing.T) {
	member, visitor := uploadServer(t, 0, Config{})
	checkHosting(t, member, "/", "disabled", "", 0)
	for _, path := range []string{"/uploads", "/uploads/", "/uploads/report", "/uploads/abcdefghijklmnop/report", "/uploads/other/sub/path"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if got := send(t, visitor, method, path, nil, "Range", "bytes=0-1"); got.Code != http.StatusNotFound {
				t.Errorf("%s %s got %d, want 404", method, path, got.Code)
			}
		}
	}
	if answer := send(t, member, http.MethodPost, "/api/uploads?name=a.txt", strings.NewReader("words")); answer.Code != http.StatusForbidden || !strings.Contains(answer.Body.String(), `"uploads are turned off on this server"`) {
		t.Fatalf("an upload to a server with uploads off answered %d %s, want 403 and the reason", answer.Code, answer.Body.String())
	}
	if me := send(t, member, http.MethodGet, "/api/auth/me", nil); !strings.Contains(me.Body.String(), `"uploadLimit":0`) {
		t.Fatalf("the account reads %s, want an upload limit of 0", me.Body.String())
	}
}

func TestUploadLinksStartAtThePublicAddressOrFollowTheBasePath(t *testing.T) {
	public, err := ParsePublic(" https://chat.example.com/irc ", "")
	if err != nil {
		t.Fatal(err)
	}
	member, _ := uploadServer(t, uploadLimit, Config{Public: public})
	checkHosting(t, member, "/", "enabled", "https://chat.example.com/irc/", uploadLimit)
	if saved := put(t, member, "/api/uploads?name=a.txt", "words"); !strings.HasPrefix(saved.URL, "https://chat.example.com/irc/uploads/") || !strings.HasSuffix(saved.URL, "/a.txt") {
		t.Fatalf("with a public address the link is %q, want it to start there", saved.URL)
	}

	base, err := ParseBase("/blabbrr/")
	if err != nil {
		t.Fatal(err)
	}
	nested, stranger := uploadServer(t, uploadLimit, Config{Base: base})
	checkHosting(t, nested, "/blabbrr/", "enabled", "chat", uploadLimit)
	saved := put(t, nested, "/blabbrr/api/uploads?name=a.txt", "words")
	if !strings.HasPrefix(saved.URL, "uploads/") {
		t.Fatalf("under a base path the link is %q, want it relative to the client", saved.URL)
	}
	if shown := send(t, stranger, http.MethodGet, "/blabbrr/"+saved.URL, nil); shown.Code != http.StatusOK || shown.Body.String() != "words" {
		t.Fatalf("the link under the base path answered %d %q, want the file", shown.Code, shown.Body.String())
	}
	if outside := send(t, stranger, http.MethodGet, "/"+saved.URL, nil); outside.Code != http.StatusNotFound {
		t.Fatalf("the link outside the base path answered %d, want 404", outside.Code)
	}

	for _, check := range []struct{ typed, want string }{
		{"", ""},
		{"https://chat.example.com", "https://chat.example.com/"},
		{"https://chat.example.com/", "https://chat.example.com/"},
		{"http://10.0.0.2:7478/blabbrr/", "http://10.0.0.2:7478/blabbrr/"},
	} {
		parsed, err := ParsePublic(check.typed, "")
		if got := parsed.readBase(); err != nil || got != check.want {
			t.Errorf("ParsePublic(%q) gives read base %q (%v), want %q", check.typed, got, err, check.want)
		}
	}
	for _, bad := range []string{"chat.example.com", "ftp://chat.example.com/", "https://", "/blabbrr/", "https://user:secret@chat.example.com/", "https://chat.example.com/?x=1", "https://chat.example.com/?", "https://chat.example.com/#top", "https://chat .example.com/"} {
		if parsed, err := ParsePublic(bad, ""); !errors.Is(err, ErrBadPublic) {
			t.Errorf("ParsePublic(%q) gave %+v (%v), want it refused", bad, parsed, err)
		}
	}
}

func TestUploadRequiresTheApprovedHostingBeforeReadingTheFile(t *testing.T) {
	const chat = "https://chat.test/"
	var previous string
	for _, files := range []string{"", "https://files.test/pub/", "https://files.test/other/"} {
		public, err := ParsePublic(chat, files)
		if err != nil {
			t.Fatal(err)
		}
		member, _ := uploadServer(t, uploadLimit, Config{Public: public})
		me := send(t, member, http.MethodGet, chat+"api/auth/me", nil)
		var account struct {
			Local struct {
				ReadBase      string `json:"readBase"`
				Configuration string `json:"configuration"`
			} `json:"localHosting"`
		}
		if err := json.Unmarshal(me.Body.Bytes(), &account); err != nil {
			t.Fatal(err)
		}
		revision := account.Local.Configuration
		if revision == "" || revision == previous {
			t.Fatalf("expected a distinct hosting revision, got %q", revision)
		}
		previous = revision
		path := chat + "api/uploads?name=note"
		base := "&readBase=" + url.QueryEscape(account.Local.ReadBase)
		version := "&configuration=" + revision
		for _, identity := range []string{
			base, version, base + "&configuration=old", "&readBase=chat" + version,
			base + base + version, base + version + version,
			"&readBase=&configuration=", "&readBase=%zz&configuration=%zz",
		} {
			reads := 0
			response := send(t, member, http.MethodPost, path+identity, counted{strings.NewReader("words"), &reads})
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"destination_changed"`) || reads != 0 {
				t.Fatalf("%q got %d %s after %d reads", identity, response.Code, response.Body.String(), reads)
			}
		}
		for _, identity := range []string{base + version, ""} {
			if saved := put(t, member, path+identity, "words"); !strings.HasPrefix(saved.URL, account.Local.ReadBase+"uploads/") {
				t.Fatalf("unexpected link %q", saved.URL)
			}
		}
	}
}
