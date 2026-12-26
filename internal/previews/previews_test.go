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
	"net/url"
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

func TestACardNeedsOnlyTheHeadOfAPage(t *testing.T) {
	p, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"slow.example.com/": func(response http.ResponseWriter, request *http.Request) {
			response.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			_, _ = response.Write([]byte("<html><head><title>Caf\xe9 " + strings.Repeat("o", 2000) + "</title></head><body>"))
			_ = http.NewResponseController(response).Flush()
			<-request.Context().Done()
		},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	preview, err := p.Preview(ctx, "https://slow.example.com/", allowAll)
	if err != nil || !strings.HasPrefix(preview.Title, "Café ooo") {
		t.Fatalf("a page whose body never ends gave %q: %v", preview.Title, err)
	}
}

func TestAPageThatBreaksOffInItsHeadHasNoCard(t *testing.T) {
	p, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"broken.example.com/": func(response http.ResponseWriter, _ *http.Request) {
			response.Header().Set("Content-Type", "text/html")
			response.Header().Set("Content-Length", "5000")
			_, _ = response.Write([]byte("<html><head><title>Half a page</title>"))
		},
	})
	if preview, err := p.Preview(t.Context(), "https://broken.example.com/", allowAll); err == nil {
		t.Fatalf("a page that broke off gave the card %+v", preview)
	}
}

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

func oembedKey(endpoint, link string, extra map[string]string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		panic(err)
	}
	values := parsed.Query()
	for key, value := range extra {
		values.Set(key, value)
	}
	values.Set("url", link)
	parsed.RawQuery = values.Encode()
	return parsed.Host + parsed.RequestURI()
}

func TestYouTubeUsesOEmbedBeforeHTMLAndFallsBackWhenUnavailable(t *testing.T) {
	thumb := picture(t, 480, 360)
	videoURL := "https://www.youtube.com/watch?v=vid1"
	liveURL := "https://www.youtube.com/watch?v=live1"
	blockedURL := "https://www.youtube.com/watch?v=noembed1"

	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		oembedKey("https://www.youtube.com/oembed", videoURL, map[string]string{"format": "json"}): func(response http.ResponseWriter, request *http.Request) {
			if got := request.Header.Get("Accept"); got != "application/json" {
				t.Errorf("oembed Accept = %q, want application/json", got)
			}
			if got := request.Header.Get("Accept-Language"); got != "en-US,en;q=0.9" {
				t.Errorf("oembed Accept-Language = %q, want en-US,en;q=0.9", got)
			}
			serve("application/json", []byte(`{
				"type": "video",
				"title": "Me at the zoo",
				"author_name": "jawed",
				"provider_name": "YouTube",
				"thumbnail_url": "https://i.ytimg.com/vi/vid1/hqdefault.jpg"
			}`))(response, request)
		},
		"i.ytimg.com/vi/vid1/hqdefault.jpg": serve("image/png", thumb),
		"www.youtube.com/watch?v=vid1":      page(`<title> - YouTube</title>`),
		oembedKey("https://www.youtube.com/oembed", liveURL, map[string]string{"format": "json"}): serve("application/json", []byte(`{
			"type": "video",
			"provider_name": "YouTube",
			"html": "<iframe src=\"https://www.youtube.com/embed/live1\"></iframe>"
		}`)),
		"www.youtube.com/watch?v=live1": page(`<meta property="og:title" content="lofi hip hop radio"><meta property="og:site_name" content="YouTube">`),
		oembedKey("https://www.youtube.com/oembed", blockedURL, map[string]string{"format": "json"}): func(response http.ResponseWriter, _ *http.Request) {
			http.Error(response, "forbidden", http.StatusForbidden)
		},
		"www.youtube.com/watch?v=noembed1": page(`<meta property="og:title" content="Embed Disabled Video">`),
	})

	got, err := previewer.Preview(t.Context(), videoURL, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != Page || got.Name != "YouTube" || got.Title != "Me at the zoo" || got.Description != "jawed" || got.Picture.Width != 480 {
		t.Fatalf("got %+v", got)
	}
	for _, asked := range web.requests() {
		if asked == "www.youtube.com/watch?v=vid1" {
			t.Errorf("video watch HTML should not be fetched when oEmbed succeeds: %v", web.requests())
		}
	}

	live, err := previewer.Preview(t.Context(), liveURL, allowAll)
	if err != nil || live.Title != "lofi hip hop radio" {
		t.Fatalf("live stream fallback got %+v, %v", live, err)
	}

	blocked, err := previewer.Preview(t.Context(), blockedURL, allowAll)
	if err != nil || blocked.Title != "Embed Disabled Video" {
		t.Fatalf("403 fallback got %+v, %v", blocked, err)
	}
}

func TestCrossHostOEmbedRespectsAllowAndCacheRevalidation(t *testing.T) {
	shortURL := "https://youtu.be/abc123"
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		oembedKey("https://www.youtube.com/oembed", shortURL, map[string]string{"format": "json"}): serve("application/json", []byte(`{
			"type": "video",
			"title": "Short Link Video",
			"provider_name": "YouTube",
			"thumbnail_url": "https://i.ytimg.com/vi/abc123/hqdefault.jpg"
		}`)),
		"i.ytimg.com/vi/abc123/hqdefault.jpg": serve("image/png", picture(t, 480, 360)),
	})

	refuseYouTube := func(site string) error {
		if site == "youtube.com" {
			return errors.New("you chose never to preview youtube.com")
		}
		return nil
	}
	refuseThumb := func(site string) error {
		if site == "ytimg.com" {
			return errors.New("you chose never to preview ytimg.com")
		}
		return nil
	}

	if _, err := previewer.Preview(t.Context(), shortURL, refuseYouTube); !errors.Is(err, ErrRefused) {
		t.Fatalf("expected refusal when youtube.com is blocked, got %v", err)
	}
	if len(web.requests()) != 0 {
		t.Fatalf("refused cross-host oEmbed made requests: %v", web.requests())
	}

	got, err := previewer.Preview(t.Context(), shortURL, allowAll)
	if err != nil || got.Title != "Short Link Video" || got.Site != "youtu.be" || got.Picture.Token == "" {
		t.Fatalf("got %+v, %v", got, err)
	}

	if _, err := previewer.Preview(t.Context(), shortURL, refuseYouTube); !errors.Is(err, ErrRefused) {
		t.Errorf("cached preview was not refused when youtube.com is blocked: %v", err)
	}
	if _, err := previewer.Preview(t.Context(), shortURL, refuseThumb); !errors.Is(err, ErrRefused) {
		t.Errorf("cached preview was not refused when ytimg.com is blocked: %v", err)
	}
}

func TestXAndRedditShortlinkUseOEmbed(t *testing.T) {
	tweetURL := "https://x.com/Interior/status/463440424141459456"
	redditFinal := "https://www.reddit.com/r/pics/comments/92dd8/great_photo/"
	previewer, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		oembedKey("https://publish.x.com/oembed", tweetURL, map[string]string{"omit_script": "1"}): serve("application/json", []byte(`{
			"type": "rich",
			"author_name": "U.S. Department of the Interior",
			"provider_name": "X",
			"cache_age": "3153600000",
			"height": null,
			"html": "<blockquote class=\"twitter-tweet\"><p>Sunsets don&#39;t get better.</p></blockquote>"
		}`)),
		"redd.it/92dd8": redirect(redditFinal),
		"www.reddit.com/r/pics/comments/92dd8/great_photo/": page(`<title>Reddit</title>`),
		oembedKey("https://www.reddit.com/oembed", redditFinal, nil): serve("application/json", []byte(`{
			"type": "rich",
			"title": "A great photo",
			"author_name": "alice",
			"provider_name": "reddit"
		}`)),
	})

	tweet, err := previewer.Preview(t.Context(), tweetURL, allowAll)
	if err != nil || tweet.Name != "X" || tweet.Title != "U.S. Department of the Interior" || tweet.Description != "Sunsets don't get better." {
		t.Fatalf("tweet got %+v, %v", tweet, err)
	}

	post, err := previewer.Preview(t.Context(), "https://redd.it/92dd8", allowAll)
	if err != nil || post.Site != "redd.it" || post.Name != "reddit" || post.Title != "A great photo" || post.Description != "alice" {
		t.Fatalf("reddit shortlink got %+v, %v", post, err)
	}
}

func TestFallbackOEmbedKeepsRichHTMLAndRescuesFailures(t *testing.T) {
	richTrack := "https://open.spotify.com/track/rich1"
	downTrack := "https://open.spotify.com/track/down1"
	vimeoURL := "https://vimeo.com/76979871"

	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"open.spotify.com/track/rich1": page(`<meta property="og:title" content="Never Gonna Give You Up"><meta property="og:description" content="Rick Astley · Song · 1987"><meta property="og:site_name" content="Spotify">`),
		"open.spotify.com/track/down1": func(response http.ResponseWriter, _ *http.Request) {
			http.Error(response, "busy", http.StatusServiceUnavailable)
		},
		oembedKey("https://open.spotify.com/oembed", downTrack, nil): serve("application/json", []byte(`{
			"type": "rich",
			"title": "Rescued Track",
			"provider_name": "Spotify",
			"thumbnail_url": "https://i.scdn.co/cover.png"
		}`)),
		"i.scdn.co/cover.png": serve("image/png", picture(t, 300, 300)),
		"vimeo.com/76979871":  page(`<title>Vimeo</title>`),
		oembedKey("https://vimeo.com/api/oembed.json", vimeoURL, map[string]string{"width": "640"}): serve("application/json", []byte(`{
			"type": "video",
			"title": "The New Vimeo Player",
			"author_name": "Vimeo Staff",
			"provider_name": "Vimeo",
			"thumbnail_url": "https://i.vimeocdn.com/640x360.png"
		}`)),
		"i.vimeocdn.com/640x360.png": serve("image/png", picture(t, 640, 360)),
	})

	rich, err := previewer.Preview(t.Context(), richTrack, allowAll)
	if err != nil || rich.Description != "Rick Astley · Song · 1987" {
		t.Fatalf("rich HTML got %+v, %v", rich, err)
	}
	for _, asked := range web.requests() {
		if strings.Contains(asked, "/oembed") {
			t.Errorf("rich Spotify HTML should not have called oEmbed: %v", web.requests())
		}
	}

	down, err := previewer.Preview(t.Context(), downTrack, allowAll)
	if err != nil || down.Title != "Rescued Track" || down.Picture.Width != 300 {
		t.Fatalf("503 fallback got %+v, %v", down, err)
	}

	vimeo, err := previewer.Preview(t.Context(), vimeoURL, allowAll)
	if err != nil || vimeo.Title != "The New Vimeo Player" || vimeo.Description != "Vimeo Staff" || vimeo.Picture.Width != 640 {
		t.Fatalf("vimeo fallback got %+v, %v", vimeo, err)
	}
}

func TestPhotoOEmbedAndBidiStripping(t *testing.T) {
	giphyURL := "https://giphy.com/gifs/cat-1"
	flickrURL := "https://flic.kr/p/2pA1bC"
	staticWebPURL := "https://flic.kr/p/static1"

	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"giphy.com/gifs/cat-1": page(`<title>GIPHY</title>`),
		oembedKey("https://giphy.com/services/oembed", giphyURL, nil): serve("application/json", []byte(`{
			"type": "photo",
			"title": "Cat GIF",
			"provider_name": "GIPHY",
			"url": "https://media2.giphy.com/media/1/giphy.gif"
		}`)),
		"media2.giphy.com/media/1/giphy.gif": serve("image/gif", fixture(t, "circle.gif")),
		"flic.kr/p/2pA1bC":                   page(`<title>Flickr</title>`),
		oembedKey("https://www.flickr.com/services/oembed/", flickrURL, map[string]string{"format": "json"}): serve("application/json", []byte(`{
			"type": "photo",
			"title": "Family 👨\u200d👩\u200d👧",
			"author_name": "\u202e\u202d\u202cbees\u202c",
			"provider_name": "Flickr",
			"url": "https://live.staticflickr.com/1/full.png",
			"thumbnail_url": "https://live.staticflickr.com/1/thumb.png"
		}`)),
		"live.staticflickr.com/1/full.png":  serve("image/png", picture(t, 500, 300)),
		"live.staticflickr.com/1/thumb.png": serve("image/png", picture(t, 150, 150)),
		"flic.kr/p/static1":                 page(`<title>Flickr</title>`),
		oembedKey("https://www.flickr.com/services/oembed/", staticWebPURL, map[string]string{"format": "json"}): serve("application/json", []byte(`{
			"type": "photo",
			"title": "Still Photo",
			"author_name": "Alice",
			"provider_name": "Flickr",
			"url": "https://live.staticflickr.com/1/still.webp"
		}`)),
		"live.staticflickr.com/1/still.webp": serve("image/webp", fixture(t, "still.webp")),
	})

	gif, err := previewer.Preview(t.Context(), giphyURL, allowAll)
	if err != nil || gif.Kind != Image || !gif.Picture.Animated || gif.Title != "" {
		t.Fatalf("giphy got %+v, %v", gif, err)
	}

	photo, err := previewer.Preview(t.Context(), flickrURL, allowAll)
	if err != nil || photo.Kind != Page || photo.Title != "Family 👨\u200d👩\u200d👧" || photo.Description != "bees" || photo.Picture.Width != 500 {
		t.Fatalf("flickr got %+v, %v", photo, err)
	}
	for _, asked := range web.requests() {
		if asked == "live.staticflickr.com/1/thumb.png" {
			t.Errorf("second candidate picture should not be fetched after first succeeds: %v", web.requests())
		}
	}

	still, err := previewer.Preview(t.Context(), staticWebPURL, allowAll)
	if err != nil || still.Kind != Page || still.Title != "Still Photo" || still.Description != "Alice" || still.Name != "Flickr" || still.Picture.Animated || still.Picture.Token == "" {
		t.Fatalf("titled static webp photo should stay Page with metadata, got %+v, %v", still, err)
	}
}

func TestHTMLOEmbedDiscoveryRequiresSameSiteHTTPSAndNeverOverridesOG(t *testing.T) {
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"blog.example.com/post": page(`<title>Blog</title><link rel="alternate" type="application/json+oembed" href="/wp-json/oembed/1.0/embed?url=https%3A%2F%2Fblog.example.com%2Fpost">`),
		"blog.example.com/wp-json/oembed/1.0/embed?url=https%3A%2F%2Fblog.example.com%2Fpost": serve("application/json", []byte(`{
			"type": "rich",
			"title": "Release &#8220;Vince&#8221;",
			"author_name": "Alex",
			"provider_name": "Example Blog"
		}`)),
		"mastodon.example.com/@a/1": page(`<meta property="og:title" content="Alice"><meta property="og:description" content="Real post text"><link rel="alternate" type="application/json+oembed" href="https://mastodon.example.com/api/oembed?url=1">`),
		"example.com/cross":         page(`<title>Cross</title><link rel="alternate" type="application/json+oembed" href="https://evil.example.org/oembed">`),
		"example.com/plainhttp":     page(`<title>Plain HTTP</title><link rel="alternate" type="application/json+oembed" href="http://example.com/oembed">`),
	})

	wp, err := previewer.Preview(t.Context(), "https://blog.example.com/post", allowAll)
	if err != nil || wp.Title != "Release “Vince”" || wp.Description != "Alex" || wp.Name != "Example Blog" {
		t.Fatalf("wordpress discovery got %+v, %v", wp, err)
	}

	masto, err := previewer.Preview(t.Context(), "https://mastodon.example.com/@a/1", allowAll)
	if err != nil || masto.Title != "Alice" || masto.Description != "Real post text" {
		t.Fatalf("mastodon OG got %+v, %v", masto, err)
	}

	cross, err := previewer.Preview(t.Context(), "https://example.com/cross", allowAll)
	if err != nil || cross.Title != "Cross" {
		t.Fatalf("cross-site discovery fallback got %+v, %v", cross, err)
	}

	plain, err := previewer.Preview(t.Context(), "https://example.com/plainhttp", allowAll)
	if err != nil || plain.Title != "Plain HTTP" {
		t.Fatalf("http discovery fallback got %+v, %v", plain, err)
	}

	for _, asked := range web.requests() {
		if strings.Contains(asked, "mastodon.example.com/api/oembed") || strings.Contains(asked, "evil.example.org") || asked == "example.com/oembed" {
			t.Errorf("disallowed or skipped discovery endpoint was requested: %s", asked)
		}
	}
}
