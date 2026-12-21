package icons

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

type fakeWeb struct {
	mu     guard.Mutex
	asked  []string
	agents []string
	gone   map[string]bool
	pages  map[string]http.HandlerFunc
}

func (w *fakeWeb) requests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.asked)
}

func newFakeWeb(t *testing.T, pages map[string]http.HandlerFunc, gone ...string) (*Fetcher, *fakeWeb) {
	t.Helper()
	web := &fakeWeb{pages: pages, gone: map[string]bool{}}
	for _, host := range gone {
		web.gone[host] = true
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		key := request.Host + request.URL.Path
		web.mu.Lock()
		web.asked = append(web.asked, key)
		web.agents = append(web.agents, request.UserAgent())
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
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(address)
		if web.gone[host] {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	client.Transport = transport
	return &Fetcher{web: publicweb.Unguarded(client, "blabbrr-test")}, web
}

func picture(t *testing.T, width, height int, paint func(x, y int) color.Color) []byte {
	t.Helper()
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			canvas.Set(x, y, paint(x, y))
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func solid(c color.Color) func(int, int) color.Color {
	return func(int, int) color.Color { return c }
}

var (
	seeThrough = color.NRGBA{}
	red        = color.NRGBA{R: 220, G: 30, B: 30, A: 255}
	black      = color.NRGBA{A: 255}
	white      = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
)

func asICO(t *testing.T, embedded []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	for _, value := range []any{uint16(0), uint16(1), uint16(1), uint8(0), uint8(0), uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(embedded)), uint32(22)} {
		if err := binary.Write(&out, binary.LittleEndian, value); err != nil {
			t.Fatal(err)
		}
	}
	out.Write(embedded)
	return out.Bytes()
}

func serve(kind string, body []byte) http.HandlerFunc {
	return func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", kind)
		_, _ = response.Write(body)
	}
}

func page(links string) http.HandlerFunc {
	return serve("text/html; charset=utf-8", []byte("<!doctype html><html><head><title>site</title>"+links+"</head><body>hi</body></html>"))
}

func decoded(t *testing.T, icon Icon) *image.NRGBA {
	t.Helper()
	read, err := png.Decode(bytes.NewReader(icon.PNG))
	if err != nil {
		t.Fatal(err)
	}
	if read.Bounds() != image.Rect(0, 0, Size, Size) {
		t.Fatalf("the icon is %v, want %d pixels a side", read.Bounds(), Size)
	}
	canvas := image.NewNRGBA(read.Bounds())
	for y := range Size {
		for x := range Size {
			canvas.Set(x, y, read.At(x, y))
		}
	}
	return canvas
}

func TestTheClosestIconAboveTheTileSizeWinsAndIsCutToItsVisiblePart(t *testing.T) {
	banner := picture(t, 160, 160, func(x, y int) color.Color {
		if x >= 40 && x < 120 && y >= 60 && y < 100 {
			return red
		}
		return seeThrough
	})
	fetcher, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/": page(`<link rel="icon" href="/tiny.png" sizes="16x16">` +
			`<link rel="icon" href="/logo.svg" type="image/svg+xml">` +
			`<link rel="icon" href="/huge.png" sizes="512x512">` +
			`<link rel="shortcut icon" href="/right.png" sizes="160x160">`),
		"example.com/right.png": serve("image/png", banner),
		"example.com/huge.png":  serve("image/png", picture(t, 8, 8, solid(black))),
		"example.com/tiny.png":  serve("image/png", picture(t, 8, 8, solid(black))),
	})
	icon, err := fetcher.Fetch(t.Context(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if asked := web.requests(); !slices.Equal(asked, []string{"example.com/", "example.com/right.png"}) {
		t.Errorf("asked for %v, want the page and then the 160 pixel icon only", asked)
	}
	if web.agents[0] != "blabbrr-test" {
		t.Errorf("sent the user agent %q", web.agents[0])
	}
	canvas := decoded(t, icon)
	if top := canvas.NRGBAAt(Size/2, 4); top.A != 0 {
		t.Errorf("the band above a wide logo is %v, want see-through so the logo keeps its shape", top)
	}
	if middle := canvas.NRGBAAt(2, Size/2); middle.A < 250 || middle.R < 200 {
		t.Errorf("the left edge of the logo is %v, want red: the empty margin around the logo is cut away", middle)
	}
	if icon.Hash == "" || len(icon.Hash) != 12 {
		t.Errorf("hash %q, want 12 hex digits", icon.Hash)
	}
}

func TestASiteWithNoIconLinkGivesItsFaviconICO(t *testing.T) {
	fetcher, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/":            page(""),
		"example.com/favicon.ico": serve("image/x-icon", asICO(t, picture(t, 32, 32, solid(red)))),
	})
	icon, err := fetcher.Fetch(t.Context(), "example.com")
	if err != nil {
		t.Fatalf("%v after %v", err, web.requests())
	}
	if got := decoded(t, icon).NRGBAAt(Size/2, Size/2); got != red {
		t.Errorf("the middle of the icon is %v, want the red of the ICO", got)
	}
	if icon.Tone != Plain {
		t.Errorf("a solid square has the tone %q, want none, since it brings its own ground", icon.Tone)
	}
}

func squareBMPForICO(side int) []byte {
	const headerBytes, paletteBytes = 40, 8
	rowBytes := (side + 31) / 32 * 4
	bmp := make([]byte, headerBytes+paletteBytes+rowBytes*side)
	binary.LittleEndian.PutUint32(bmp[0:], headerBytes)
	binary.LittleEndian.PutUint32(bmp[4:], uint32(side))
	binary.LittleEndian.PutUint32(bmp[8:], uint32(side*2))
	binary.LittleEndian.PutUint16(bmp[12:], 1)
	binary.LittleEndian.PutUint16(bmp[14:], 1)
	return bmp
}

func TestTheSizeLimitCountsThePictureInsideAnICO(t *testing.T) {
	for _, tc := range []struct {
		name    string
		picture []byte
		fits    bool
	}{
		{"PNG at the limit", picture(t, maxSide, maxSide, solid(red)), true},
		{"PNG over the limit", picture(t, maxSide+1, maxSide+1, solid(red)), false},
		{"BMP at the limit", squareBMPForICO(maxSide), true},
		{"BMP over the limit", squareBMPForICO(maxSide + 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fetcher, _ := newFakeWeb(t, map[string]http.HandlerFunc{
				"example.com/":            page(""),
				"example.com/favicon.ico": serve("image/x-icon", asICO(t, tc.picture)),
			})
			_, err := fetcher.Fetch(t.Context(), "example.com")
			if tc.fits && err != nil {
				t.Fatalf("got %v, want an icon", err)
			}
			if !tc.fits && !errors.Is(err, ErrNoIcon) {
				t.Fatalf("got %v, want no icon", err)
			}
		})
	}
}

func TestAPageBehindAChallengeStillGivesItsFavicon(t *testing.T) {
	fetcher, _ := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/": func(response http.ResponseWriter, _ *http.Request) {
			http.Error(response, "checking your browser", http.StatusForbidden)
		},
		"example.com/favicon.png": serve("image/png", picture(t, 24, 24, solid(red))),
	})
	if _, err := fetcher.Fetch(t.Context(), "example.com"); err != nil {
		t.Fatal(err)
	}
}

func TestABareDomainWithNoAddressTriesItsWWWName(t *testing.T) {
	fetcher, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"www.example.com/":          page(`<link rel="apple-touch-icon" href="touch.png">`),
		"www.example.com/touch.png": serve("image/png", picture(t, 180, 180, solid(red))),
	}, "example.com")
	if _, err := fetcher.Fetch(t.Context(), "example.com"); err != nil {
		t.Fatalf("%v after %v", err, web.requests())
	}
}

func TestAnIconLinkIsReadFromThePageTheSiteRedirectsTo(t *testing.T) {
	fetcher, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/": func(response http.ResponseWriter, request *http.Request) {
			http.Redirect(response, request, "/home/", http.StatusFound)
		},
		"example.com/home/":         page(`<link rel="icon" href="mark.png">`),
		"example.com/home/mark.png": serve("image/png", picture(t, 48, 48, solid(red))),
	})
	if _, err := fetcher.Fetch(t.Context(), "example.com"); err != nil {
		t.Fatalf("%v after %v", err, web.requests())
	}
}

func TestAnInlineIconInThePageNeedsNoSecondRequest(t *testing.T) {
	inline := base64.StdEncoding.EncodeToString(picture(t, 16, 16, solid(red)))
	fetcher, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/": page(`<link rel="icon" href="data:image/png;base64,` + inline + `">`),
	})
	if _, err := fetcher.Fetch(t.Context(), "example.com"); err != nil {
		t.Fatal(err)
	}
	if asked := web.requests(); len(asked) != 1 {
		t.Errorf("asked for %v, want the page only", asked)
	}
}

func TestSVGBlankHugeAndOversizedIconsAreTurnedDown(t *testing.T) {
	fetcher, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/":                     page(`<link rel="icon" href="/mark.svg"><link rel="icon" href="/logo" type="image/svg+xml"><link rel="icon" href="/blank.png"><link rel="icon" href="/wide.png">`),
		"example.com/mark.svg":             serve("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)),
		"example.com/logo":                 serve("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)),
		"example.com/blank.png":            serve("image/png", picture(t, 32, 32, solid(seeThrough))),
		"example.com/wide.png":             serve("image/png", picture(t, 2000, 10, solid(red))),
		"example.com/favicon.ico":          serve("image/svg+xml", []byte(`<svg/>`)),
		"example.com/favicon.png":          serve("image/png", bytes.Repeat([]byte{1}, maxIconBytes+10)),
		"example.com/apple-touch-icon.png": serve("text/html", []byte("<html>not here</html>")),
	})
	_, err := fetcher.Fetch(t.Context(), "example.com")
	if !errors.Is(err, ErrNoIcon) || !errors.Is(err, errBlank) || !errors.Is(err, errTooLarge) {
		t.Fatalf("got %v, want no icon, naming the blank and the oversized one", err)
	}
	for _, request := range web.requests() {
		if strings.HasSuffix(request, ".svg") || strings.HasSuffix(request, "/logo") {
			t.Errorf("asked for %s, an SVG it cannot draw", request)
		}
	}
	if !strings.Contains(err.Error(), "2000x10") {
		t.Errorf("got %v, want the 2000 pixel icon turned down", err)
	}
}

func TestThePublicFetcherNeverReachesAPrivateAddress(t *testing.T) {
	_, err := NewFetcher("blabbrr-test").Fetch(t.Context(), "localhost")
	if !errors.Is(err, ErrNoIcon) || !strings.Contains(err.Error(), "prohibited") {
		t.Fatalf("got %v, want the loopback address refused", err)
	}
}

func TestATileGoesBehindAllDarkOrAllLightMarks(t *testing.T) {
	ring := func(ink color.Color) func(int, int) color.Color {
		return func(x, y int) color.Color {
			distance := (x-32)*(x-32) + (y-32)*(y-32)
			if distance < 30*30 && distance > 20*20 {
				return ink
			}
			return seeThrough
		}
	}
	for name, want := range map[string]struct {
		paint func(int, int) color.Color
		tone  Tone
	}{
		"a black ring":   {ring(black), Dark},
		"a white ring":   {ring(white), Light},
		"a red ring":     {ring(red), Plain},
		"a black square": {solid(black), Plain},
	} {
		icon, err := Picture(picture(t, 64, 64, want.paint))
		if err != nil {
			t.Fatal(err)
		}
		if icon.Tone != want.tone {
			t.Errorf("%s has the tone %q, want %q", name, icon.Tone, want.tone)
		}
	}
}
