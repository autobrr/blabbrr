package previews

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"net/http"
	"os"
	"slices"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPicturesReportAnimationFromTheirContents(t *testing.T) {
	var still bytes.Buffer
	if err := gif.Encode(&still, image.NewPaletted(image.Rect(0, 0, 20, 10), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	gifWithComment := append(bytes.Clone(still.Bytes()[:still.Len()-1]), []byte("\x21\xfe\x04,,,,\x00\x3b")...)
	png := picture(t, 12, 12)
	for _, tc := range []struct {
		name     string
		data     []byte
		animated bool
	}{
		{"GIF", fixture(t, "circle.gif"), true},
		{"GIF with just one image and a comment", gifWithComment, false},
		{"truncated GIF", gifWithComment[:len(gifWithComment)-3], false},
		{"animated WebP", fixture(t, "circle.webp"), true},
		{"still WebP", fixture(t, "still.webp"), false},
		{"APNG", fixture(t, "circle.apng"), true},
		{"PNG", png, false},
		{"PNG with a late animation marker", append(bytes.Clone(png), []byte("\x00\x00\x00\x08acTL0123456789ab")...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previewer, _ := newFakeWeb(t, map[string]http.HandlerFunc{
				"example.com/post":    page(`<meta property="og:image" content="/picture">`),
				"example.com/picture": serve("image/gif", tc.data),
			})
			for _, path := range []string{"post", "picture"} {
				got, err := previewer.Preview(t.Context(), "https://example.com/"+path, allowAll)
				if err != nil || got.Picture.Token == "" || got.Picture.Animated != tc.animated {
					t.Fatalf("%s: got %+v, %v, want animated=%t", path, got.Picture, err, tc.animated)
				}
			}
		})
	}
}

func TestDirectPictureLinksCanAskForTheImageAfterHTML(t *testing.T) {
	gif := fixture(t, "circle.gif")
	negotiate := func(head string, image http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept") == "image/*" {
				image(w, r)
				return
			}
			page(head)(w, r)
		}
	}
	const title = "<title>Gallery</title>"
	picture := serve("image/gif", gif)
	previewer, web := newFakeWeb(t, map[string]http.HandlerFunc{
		"example.com/circle.GIF?v=2": negotiate(title, picture),
		"example.com/no-title.png":   negotiate("", picture),
		"example.com/missing.webp":   negotiate(title+`<meta property="og:image" content="/missing.jpg">`, picture),
		"example.com/circle.apng":    negotiate(title, picture),
		"example.com/chapter":        negotiate(title, picture),
		"example.com/chapter.jpg":    negotiate(title, picture),
		"example.com/with.gif":       negotiate(title+`<meta property="og:image" content="/image">`, picture),
		"example.com/image":          picture,
		"example.com/large.gif":      negotiate(title, serve("image/gif", append(bytes.Clone(gif), make([]byte, maxPictureBytes+1-len(gif))...))),
		"example.com/redirect.gif":   negotiate(title, redirect("https://cdn.example.org/image")),
		"cdn.example.org/image":      picture,
	})
	for _, path := range []string{"circle.GIF?v=2", "no-title.png", "missing.webp", "circle.apng"} {
		url := "https://example.com/" + path
		got, err := previewer.Preview(t.Context(), url, allowAll)
		if err != nil || got.Link != url || got.Kind != Image || !got.Picture.Animated || got.Picture.Type != "image/gif" || got.Picture.Bytes != len(gif) {
			t.Errorf("%s: got %+v, %v, want the negotiated picture", path, got, err)
		}
	}
	before := len(web.requests())
	for _, path := range []string{"chapter", "chapter.jpg", "with.gif", "large.gif", "redirect.gif"} {
		got, err := previewer.Preview(t.Context(), "https://example.com/"+path, func(site string) error {
			if site == "example.org" {
				return errors.New("hidden site")
			}
			return nil
		})
		if err != nil || got.Kind != Page || got.Title != "Gallery" || (got.Picture.Token != "") != (path == "with.gif") {
			t.Errorf("%s: got %+v, %v, want the original page", path, got, err)
		}
	}
	want := []string{
		"example.com/chapter", "example.com/chapter.jpg", "example.com/with.gif", "example.com/image",
		"example.com/large.gif", "example.com/large.gif", "example.com/redirect.gif", "example.com/redirect.gif",
	}
	if asked := web.requests()[before:]; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
}
