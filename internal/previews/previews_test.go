package previews

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

type fakeWeb struct {
	mu    guard.Mutex
	asked []string
	pages map[string]http.HandlerFunc
}

func (w *fakeWeb) requests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.asked)
}

func newFakeWeb(t *testing.T, pages map[string]http.HandlerFunc) (*Previewer, *fakeWeb) {
	t.Helper()
	web := &fakeWeb{pages: pages}
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		key := request.Host + request.URL.RequestURI()
		web.mu.Lock()
		web.asked = append(web.asked, key)
		web.mu.Unlock()
		page, ok := web.pages[key]
		if !ok {
			http.NotFound(response, request)
			return
		}
		page(response, request)
	}))
	t.Cleanup(server.Close)
	client := server.Client()
	transport := client.Transport.(*http.Transport).Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	client.Transport = transport
	return New(publicweb.Unguarded(client, "blabbrr-test")), web
}

func picture(t *testing.T, width, height int) []byte {
	t.Helper()
	drawn := image.NewNRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			drawn.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, drawn); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func serve(kind string, body []byte) http.HandlerFunc {
	return func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", kind)
		_, _ = response.Write(body)
	}
}

func page(head string) http.HandlerFunc {
	return serve("text/html; charset=utf-8", []byte("<!doctype html><html><head>"+head+"</head><body><title>not this</title><meta property=\"og:title\" content=\"nor this\"></body></html>"))
}

func redirect(to string) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		http.Redirect(response, request, to, http.StatusFound)
	}
}

func allowAll(string) error { return nil }

func TestPreviewsAskForEnglishAcrossRedirectsAndPictures(t *testing.T) {
	english := func(next http.HandlerFunc) http.HandlerFunc {
		return func(response http.ResponseWriter, request *http.Request) {
			if got := request.Header.Get("Accept-Language"); got != "en-US,en;q=0.9" {
				t.Errorf("%s%s asked for language %q, want English", request.Host, request.URL, got)
			}
			next(response, request)
		}
	}
	previewer, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"short.example.net/x":   english(redirect("https://example.com/story")),
		"example.com/story":     english(page(`<meta property="og:title" content="News"><meta property="og:image" content="/cover.png">`)),
		"example.com/cover.png": english(serve("image/png", picture(t, 120, 63))),
	})
	got, err := previewer.Preview(t.Context(), "https://short.example.net/x", allowAll)
	if err != nil || got.Title != "News" || got.Picture.Token == "" {
		t.Fatalf("got %+v, %v; want the story and its picture", got, err)
	}
}

func TestAPageGivesItsTitleDescriptionAndPicture(t *testing.T) {
	cover := picture(t, 120, 63)
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"news.example.com/story?id=7": page(`<title>Fallback title</title>
			<meta property="og:title" content="  The   big
			story ">
			<meta property="og:description" content="What happened, in short.">
			<meta property="og:site_name" content="Example News">
			<meta property="og:image" content="//images.example.net/cover.png">`),
		"images.example.net/cover.png": serve("image/png", cover),
	})
	got, err := previewer.Preview(t.Context(), "https://news.example.com/story?id=7#comments", allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if got.Link != "https://news.example.com/story?id=7" || got.Site != "example.com" || got.Kind != Page {
		t.Errorf("got %+v, want the link without its fragment, on example.com, as a page", got)
	}
	if got.Title != "The big story" || got.Description != "What happened, in short." || got.Name != "Example News" {
		t.Errorf("got title %q, description %q, name %q", got.Title, got.Description, got.Name)
	}
	if got.Picture.Width != 120 || got.Picture.Height != 63 || got.Picture.Token == "" {
		t.Fatalf("got picture %+v, want the 120x63 cover", got.Picture)
	}
	data, err := previewer.Picture(t.Context(), got.Picture.Token)
	if err != nil || data.Type != "image/png" || !bytes.Equal(data.Data, cover) {
		t.Fatalf("got %s with %d bytes, %v; want the cover as image/png", data.Type, len(data.Data), err)
	}
	if _, err := previewer.Picture(t.Context(), "made-up"); !errors.Is(err, ErrNoPicture) {
		t.Errorf("a token blabbrr never gave out said %v", err)
	}
	if asked := web.requests(); len(asked) != 2 {
		t.Errorf("the web was asked %v, want the page and its picture once each", asked)
	}
}

func TestTheTitleTagStandsInAndAnEmptyPageShowsNothing(t *testing.T) {
	long := strings.Repeat("word ", 100)
	previewer, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/plain": page(`<title>Just a &amp; title</title><meta name="description" content="Just a &amp; title">`),
		"example.com/long":  page(`<title>` + long + `</title>`),
		"example.com/bare":  page(``),
		"example.com/file":  serve("application/zip", []byte("PK")),
	})
	got, err := previewer.Preview(t.Context(), "https://example.com/plain", allowAll)
	if err != nil || got.Title != "Just a & title" || got.Description != "" {
		t.Errorf("got %+v, %v; want the title, and no description that repeats it", got, err)
	}
	got, err = previewer.Preview(t.Context(), "https://example.com/long", allowAll)
	if err != nil || len([]rune(got.Title)) != maxTitle || !strings.HasSuffix(got.Title, "…") {
		t.Errorf("got %q, %v; want the title cut to %d characters", got.Title, err, maxTitle)
	}
	for _, link := range []string{"https://example.com/bare", "https://example.com/file", "https://example.com/missing"} {
		if _, err := previewer.Preview(t.Context(), link, allowAll); err == nil {
			t.Errorf("%s gave a preview", link)
		}
	}
	if _, err := previewer.Preview(t.Context(), "https://example.com/bare", allowAll); !errors.Is(err, ErrNothing) {
		t.Errorf("a page with nothing to show said %v", err)
	}
}

func TestALinkToAPictureShowsThePicture(t *testing.T) {
	previewer, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.org/cat.png":  serve("image/png", picture(t, 40, 30)),
		"example.org/fake.png": serve("image/png", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")),
	})
	got, err := previewer.Preview(t.Context(), "https://example.org/cat.png", allowAll)
	if err != nil || got.Kind != Image || got.Picture.Width != 40 || got.Picture.Height != 30 {
		t.Fatalf("got %+v, %v; want the 40x30 picture", got, err)
	}
	if served := picture(t, 40, 30); got.Picture.Type != "image/png" || got.Picture.Bytes != len(served) {
		t.Errorf("got a %s of %d bytes, want the image/png of %d bytes the site sent", got.Picture.Type, got.Picture.Bytes, len(served))
	}
	if _, err := previewer.Preview(t.Context(), "https://example.org/fake.png", allowAll); !errors.Is(err, ErrNothing) {
		t.Errorf("an SVG sent as a PNG said %v, want nothing shown", err)
	}
}

func TestLinksThatLookLikeATrackerOrCarryAKeyAreNeverOpened(t *testing.T) {
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{})
	for _, link := range []string{
		"https://example.com/files/thing.torrent",
		"https://example.com/download.php?id=1",
		"https://example.com/torrents.php?id=5",
		"https://example.com/rss?PassKey=abc",
		"https://example.com/feed?authkey=abc",
		"https://user:secret@example.com/",
		"https://localhost/",
		"https://192.168.1.1/",
		"https://nas.lan/",
		"ftp://example.com/file",
		"magnet:?xt=urn:btih:abc",
	} {
		if _, err := previewer.Preview(t.Context(), link, allowAll); !errors.Is(err, ErrRefused) {
			t.Errorf("%s said %v, want it refused", link, err)
		}
	}
	if asked := web.requests(); len(asked) != 0 {
		t.Errorf("the web was asked %v", asked)
	}
}

func TestARefusedSiteIsNeverAskedEvenThroughARedirectOrAPicture(t *testing.T) {
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"short.example.net/x": redirect("https://www.example.org/t/1"),
		"example.com/story":   page(`<meta property="og:title" content="A story"><meta property="og:image" content="https://cdn.example.org/cover.png">`),
	})
	refuseOrg := func(site string) error {
		if site == "example.org" {
			return errors.New("example.org is the site of one of your networks")
		}
		return nil
	}
	if _, err := previewer.Preview(t.Context(), "https://www.example.org/t/1", refuseOrg); !errors.Is(err, ErrRefused) {
		t.Errorf("a link to a refused site said %v", err)
	}
	if _, err := previewer.Preview(t.Context(), "https://short.example.net/x", refuseOrg); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "one of your networks") {
		t.Errorf("a redirect into a refused site said %v", err)
	}
	got, err := previewer.Preview(t.Context(), "https://example.com/story", refuseOrg)
	if err != nil || got.Title != "A story" || got.Picture.Token != "" {
		t.Errorf("got %+v, %v; want the story without the picture from the refused site", got, err)
	}
	for _, asked := range web.requests() {
		if strings.Contains(asked, "example.org") {
			t.Errorf("the refused site was asked for %s", asked)
		}
	}
}

func TestAPreviewIsKeptForAnHourAndAFailureForTenMinutes(t *testing.T) {
	var mu guard.Mutex
	failing := true
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/ok": page(`<title>Kept</title>`),
		"example.com/flaky": func(response http.ResponseWriter, request *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if failing {
				http.Error(response, "busy", http.StatusServiceUnavailable)
				return
			}
			page(`<title>Back</title>`)(response, request)
		},
	})
	clock := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	previewer.now = func() time.Time { return clock }
	count := func(path string) int {
		return len(slices.DeleteFunc(web.requests(), func(asked string) bool { return asked != "example.com"+path }))
	}
	for range 3 {
		if got, err := previewer.Preview(t.Context(), "https://example.com/ok", allowAll); err != nil || got.Title != "Kept" {
			t.Fatalf("got %+v, %v", got, err)
		}
		_, _ = previewer.Preview(t.Context(), "https://example.com/flaky", allowAll)
	}
	if count("/ok") != 1 || count("/flaky") != 1 {
		t.Fatalf("three asks reached the web %d and %d times, want once each", count("/ok"), count("/flaky"))
	}
	mu.Lock()
	failing = false
	mu.Unlock()
	clock = clock.Add(missKept + time.Second)
	if got, err := previewer.Preview(t.Context(), "https://example.com/flaky", allowAll); err != nil || got.Title != "Back" {
		t.Errorf("after ten minutes the failed page said %+v, %v; want it asked again", got, err)
	}
	if count("/ok") != 1 {
		t.Errorf("the kept preview was asked again within the hour")
	}
	clock = clock.Add(previewKept)
	_, _ = previewer.Preview(t.Context(), "https://example.com/ok", allowAll)
	if count("/ok") != 2 {
		t.Errorf("after an hour the preview was not asked again")
	}
}

func TestManyAsksForOneLinkAtOnceReachTheSiteOnce(t *testing.T) {
	release := make(chan struct{})
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/slow": func(response http.ResponseWriter, request *http.Request) {
			select {
			case <-release:
			case <-request.Context().Done():
			}
			page(`<title>Slow</title>`)(response, request)
		},
	})
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			got, err := previewer.Preview(t.Context(), "https://example.com/slow", allowAll)
			if err == nil && got.Title != "Slow" {
				err = fmt.Errorf("got %+v", got)
			}
			select {
			case results <- err:
			default:
			}
		})
	}
	for len(web.requests()) == 0 {
		select {
		case <-t.Context().Done():
			t.Fatal("the site was never asked")
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(release)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Error(err)
		}
	}
	if asked := web.requests(); len(asked) != 1 {
		t.Errorf("the site was asked %d times, want once", len(asked))
	}
}

func TestACallerThatGivesUpDoesNotSpoilTheFetchForTheNext(t *testing.T) {
	release := make(chan struct{})
	previewer, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/slow": func(response http.ResponseWriter, request *http.Request) {
			select {
			case <-release:
			case <-request.Context().Done():
			}
			page(`<title>Slow</title>`)(response, request)
		},
	})
	impatient, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := previewer.Preview(impatient, "https://example.com/slow", allowAll); !errors.Is(err, context.Canceled) {
		t.Fatalf("a caller that gave up said %v", err)
	}
	close(release)
	if got, err := previewer.Preview(t.Context(), "https://example.com/slow", allowAll); err != nil || got.Title != "Slow" {
		t.Errorf("the next caller got %+v, %v", got, err)
	}
}
