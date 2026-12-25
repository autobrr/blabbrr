package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAnswersAreCompressedOnlyForClientsThatAskForIt(t *testing.T) {
	parts := freshRig(t, Config{}, simnet.Options{}, zerolog.Nop()).parts
	script := strings.Repeat("export const greeting = 'hello';\n", 200)
	parts.Web = fstest.MapFS{
		"index.html":    {Data: []byte("<title>blabbrr</title>")},
		"assets/app.js": {Data: []byte(script)},
		"icon.png":      {Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("0", 4096))},
	}
	handler := parts.serve(Config{})
	handler = signedIn{next: handler, cookie: setUp(t, handler, "/")}

	get := func(path string, headers ...string) *http.Response {
		t.Helper()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		for at := 0; at < len(headers); at += 2 {
			request.Header.Set(headers[at], headers[at+1])
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Result()
	}
	text := func(from io.Reader) string {
		t.Helper()
		body, err := io.ReadAll(from)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	for _, path := range []string{"/assets/app.js", "/api/presets"} {
		plain := get(path)
		if encoding := plain.Header.Get("Content-Encoding"); plain.StatusCode != http.StatusOK || encoding != "" {
			t.Fatalf("GET %s without Accept-Encoding answered %d with encoding %q", path, plain.StatusCode, encoding)
		}
		packed := get(path, "Accept-Encoding", "gzip, deflate, br")
		if encoding := packed.Header.Get("Content-Encoding"); packed.StatusCode != http.StatusOK || encoding != "gzip" {
			t.Fatalf("GET %s with Accept-Encoding answered %d with encoding %q", path, packed.StatusCode, encoding)
		}
		if vary := strings.Join(packed.Header.Values("Vary"), ","); !strings.Contains(vary, "Accept-Encoding") {
			t.Errorf("GET %s has Vary %q, so a cache could mix the two answers", path, vary)
		}
		if length := packed.Header.Get("Content-Length"); length != "" {
			t.Errorf("GET %s kept the Content-Length %s of the plain answer", path, length)
		}
		unpacked, err := gzip.NewReader(packed.Body)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := text(unpacked), text(plain.Body); got != want {
			t.Errorf("GET %s unpacked to %d bytes, want the %d of the plain answer", path, len(got), len(want))
		}
	}

	part := get("/assets/app.js", "Accept-Encoding", "gzip", "Range", "bytes=0-5")
	if body := text(part.Body); part.StatusCode != http.StatusPartialContent || part.Header.Get("Content-Encoding") != "" || body != "export" {
		t.Errorf("a range answered %d with encoding %q and %q", part.StatusCode, part.Header.Get("Content-Encoding"), body)
	}
	if picture := get("/icon.png", "Accept-Encoding", "gzip"); picture.Header.Get("Content-Encoding") != "" {
		t.Error("a picture was compressed again")
	}
}
