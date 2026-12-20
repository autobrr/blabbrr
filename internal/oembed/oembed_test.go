package oembed_test

import (
	"errors"
	"net/url"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/oembed"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestLookupMatchesCuratedProvidersAndRejectsNonResources(t *testing.T) {
	cases := []struct {
		link      string
		wantHost  string
		wantPath  string
		wantOrder oembed.Order
		wantParam map[string]string
	}{
		{
			link:      "https://www.youtube.com/watch?v=jNQXAC9IVRw",
			wantHost:  "www.youtube.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
			wantParam: map[string]string{"format": "json"},
		},
		{
			link:      "https://youtu.be/dQw4w9WgXcQ",
			wantHost:  "www.youtube.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
			wantParam: map[string]string{"format": "json"},
		},
		{
			link:      "https://www.youtube.com/shorts/SXHMnicI6Pg",
			wantHost:  "www.youtube.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
		},
		{
			link:      "https://www.youtube.com/live/jfKfPfyJRdk",
			wantHost:  "www.youtube.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
		},
		{
			link:      "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
			wantHost:  "www.youtube.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
		},
		{
			link:      "https://www.youtube.com/playlist?list=PL4fGSI1pDJn6puJdseH2Rt9sMvt9E2M4i",
			wantHost:  "www.youtube.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
		},
		{
			link:      "https://x.com/Interior/status/463440424141459456",
			wantHost:  "publish.x.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
			wantParam: map[string]string{"omit_script": "1"},
		},
		{
			link:      "https://twitter.com/Interior/status/463440424141459456",
			wantHost:  "publish.twitter.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
			wantParam: map[string]string{"omit_script": "1"},
		},
		{
			link:      "https://old.reddit.com/r/pics/comments/92dd8/test_post/",
			wantHost:  "www.reddit.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Prefer,
		},
		{
			link:      "https://www.pinterest.com/pin/99360735500167749/",
			wantHost:  "www.pinterest.com",
			wantPath:  "/oembed.json",
			wantOrder: oembed.Prefer,
		},
		{
			link:      "https://vimeo.com/76979871",
			wantHost:  "vimeo.com",
			wantPath:  "/api/oembed.json",
			wantOrder: oembed.Fallback,
			wantParam: map[string]string{"width": "640"},
		},
		{
			link:      "https://open.spotify.com/intl-de/track/4PTG3Z6ehGkBFwjybzWkR8",
			wantHost:  "open.spotify.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://soundcloud.com/forss/flickermood",
			wantHost:  "soundcloud.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Fallback,
			wantParam: map[string]string{"format": "json"},
		},
		{
			link:      "https://music.apple.com/us/album/discovery/697194953",
			wantHost:  "music.apple.com",
			wantPath:  "/api/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://podcasts.apple.com/us/podcast/hardcore-history/id173001861",
			wantHost:  "podcasts.apple.com",
			wantPath:  "/api/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://www.deezer.com/en/track/3135556",
			wantHost:  "api.deezer.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://bsky.app/profile/bsky.app/post/3l6oveex3ii2l",
			wantHost:  "embed.bsky.app",
			wantPath:  "/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://www.dailymotion.com/video/x8abcde",
			wantHost:  "www.dailymotion.com",
			wantPath:  "/services/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://streamable.com/abc123",
			wantHost:  "api.streamable.com",
			wantPath:  "/oembed.json",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://www.ted.com/talks/sir_ken_robinson_do_schools_kill_creativity",
			wantHost:  "www.ted.com",
			wantPath:  "/services/v1/oembed.json",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://www.loom.com/share/1234567890abcdef",
			wantHost:  "www.loom.com",
			wantPath:  "/v1/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://www.mixcloud.com/artist/show-name/",
			wantHost:  "www.mixcloud.com",
			wantPath:  "/oembed/",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://sketchfab.com/3d-models/test-1234",
			wantHost:  "sketchfab.com",
			wantPath:  "/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://flic.kr/p/2pA1bC",
			wantHost:  "www.flickr.com",
			wantPath:  "/services/oembed/",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://giphy.com/gifs/cat-12345",
			wantHost:  "giphy.com",
			wantPath:  "/services/oembed",
			wantOrder: oembed.Fallback,
		},
		{
			link:      "https://speakerdeck.com/alice/my-talk",
			wantHost:  "speakerdeck.com",
			wantPath:  "/oembed.json",
			wantOrder: oembed.Fallback,
		},
	}

	for _, tc := range cases {
		got, ok := oembed.Lookup(mustURL(t, tc.link))
		if !ok {
			t.Errorf("Lookup(%q) did not match", tc.link)
			continue
		}
		if got.Endpoint.Scheme != "https" || got.Endpoint.Host != tc.wantHost || got.Endpoint.Path != tc.wantPath {
			t.Errorf("Lookup(%q) endpoint = %s, want https://%s%s", tc.link, got.Endpoint, tc.wantHost, tc.wantPath)
		}
		if got.Order != tc.wantOrder {
			t.Errorf("Lookup(%q) order = %v, want %v", tc.link, got.Order, tc.wantOrder)
		}
		if got.Endpoint.Query().Get("url") != tc.link {
			t.Errorf("Lookup(%q) url param = %q", tc.link, got.Endpoint.Query().Get("url"))
		}
		for key, want := range tc.wantParam {
			if gotVal := got.Endpoint.Query().Get(key); gotVal != want {
				t.Errorf("Lookup(%q) param %s = %q, want %q", tc.link, key, gotVal, want)
			}
		}
	}

	nonMatches := []string{
		"https://www.youtube.com/",
		"https://www.youtube.com/watch",
		"https://www.youtube.com/playlist",
		"https://x.com/Interior",
		"https://www.reddit.com/r/golang/",
		"https://soundcloud.com/discover/sets",
		"https://streamable.com/pricing",
		"https://www.tiktok.com/@user/video/123",
		"https://www.instagram.com/p/abc/",
		"https://example.com/article",
		"ftp://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}
	for _, link := range nonMatches {
		if got, ok := oembed.Lookup(mustURL(t, link)); ok {
			t.Errorf("Lookup(%q) unexpectedly matched %s", link, got.Endpoint)
		}
	}
}

func TestParseHandlesProviderQuirksAndExtractsCleanDocuments(t *testing.T) {
	t.Run("YouTube video", func(t *testing.T) {
		doc, err := oembed.Parse(mustURL(t, "https://www.youtube.com/oembed"), []byte(`{
			"type": "video",
			"version": "1.0",
			"title": "Me at the zoo",
			"author_name": "jawed",
			"provider_name": "YouTube",
			"thumbnail_url": "https://i.ytimg.com/vi/jNQXAC9IVRw/hqdefault.jpg",
			"width": 200,
			"height": 113
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Name != "YouTube" || doc.Title != "Me at the zoo" || doc.Description != "jawed" || doc.AsImage {
			t.Errorf("got %+v", doc)
		}
		if !slices.Equal(doc.Pictures, []string{"https://i.ytimg.com/vi/jNQXAC9IVRw/hqdefault.jpg"}) {
			t.Errorf("pictures = %v", doc.Pictures)
		}
	})

	t.Run("X tweet extracts blockquote paragraph and tolerates string cache_age and null height", func(t *testing.T) {
		doc, err := oembed.Parse(mustURL(t, "https://publish.x.com/oembed"), []byte(`{
			"type": "rich",
			"version": "1.0",
			"author_name": "U.S. Department of the Interior",
			"provider_name": "X",
			"cache_age": "3153600000",
			"width": 550,
			"height": null,
			"html": "<blockquote class=\"twitter-tweet\"><p lang=\"en\">Sunsets don&#39;t get better<br>over <a href=\"https://x.com/nps\">@nps</a> &amp; friends.</p>&mdash; Interior (@Interior)</blockquote><script src=\"https://platform.twitter.com/widgets.js\"></script>"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Name != "X" || doc.Title != "U.S. Department of the Interior" {
			t.Errorf("got %+v", doc)
		}
		wantDesc := "Sunsets don't get better over @nps & friends."
		if doc.Description != wantDesc {
			t.Errorf("description = %q, want %q", doc.Description, wantDesc)
		}
	})

	t.Run("SoundCloud string width, HTML description, and redundant author suffix", func(t *testing.T) {
		doc, err := oembed.Parse(mustURL(t, "https://soundcloud.com/oembed"), []byte(`{
			"type": "rich",
			"version": 1.0,
			"title": "Flickermood by Forss",
			"author_name": "Forss",
			"provider_name": "SoundCloud",
			"width": "100%",
			"description": "Listen on <a href=\"https://soundcloud.com\">SoundCloud</a>&nbsp;now!<script>alert(1)</script>",
			"thumbnail_url": "https://i1.sndcdn.com/artworks-0001.jpg"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Title != "Flickermood by Forss" || doc.Description != "Listen on SoundCloud\u00a0now!" {
			t.Errorf("got %+v", doc)
		}

		noDesc, err := oembed.Parse(mustURL(t, "https://soundcloud.com/oembed"), []byte(`{
			"type": "rich",
			"title": "Flickermood by Forss",
			"author_name": "Forss",
			"provider_name": "SoundCloud"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if noDesc.Description != "" {
			t.Errorf("expected redundant author suffix omitted, got %q", noDesc.Description)
		}
	})

	t.Run("Streamable protocol-relative thumbnail and Speaker Deck float version", func(t *testing.T) {
		doc, err := oembed.Parse(mustURL(t, "https://api.streamable.com/oembed.json"), []byte(`{
			"type": "video",
			"version": 1.0,
			"title": "Quick clip",
			"provider_name": "Streamable",
			"thumbnail_url": "//cdn-cf-west.streamable.com/image/abc.jpg"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(doc.Pictures, []string{"https://cdn-cf-west.streamable.com/image/abc.jpg"}) {
			t.Errorf("pictures = %v", doc.Pictures)
		}
	})

	t.Run("WordPress HTML-escaped entities in JSON title", func(t *testing.T) {
		doc, err := oembed.Parse(mustURL(t, "https://wordpress.org/news/wp-json/oembed/1.0/embed"), []byte(`{
			"type": "rich",
			"title": "WordPress 7.2 &#8220;Vince&#8221;",
			"author_name": "Jane &amp; Co",
			"provider_name": "WordPress News"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Title != "WordPress 7.2 “Vince”" || doc.Description != "Jane & Co" {
			t.Errorf("got %+v", doc)
		}
	})

	t.Run("Photo embeds distinguish animated GIFs from titled photos", func(t *testing.T) {
		giphy, err := oembed.Parse(mustURL(t, "https://giphy.com/services/oembed"), []byte(`{
			"type": "photo",
			"title": "Cat GIF",
			"provider_name": "GIPHY",
			"url": "https://media2.giphy.com/media/123/giphy.gif"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if !giphy.AsImage || !slices.Equal(giphy.Pictures, []string{"https://media2.giphy.com/media/123/giphy.gif"}) {
			t.Errorf("giphy = %+v", giphy)
		}

		flickr, err := oembed.Parse(mustURL(t, "https://www.flickr.com/services/oembed/"), []byte(`{
			"type": "photo",
			"title": "Golden Gate",
			"author_name": "Alice",
			"provider_name": "Flickr",
			"url": "https://live.staticflickr.com/1/2_b.jpg",
			"thumbnail_url": "https://live.staticflickr.com/1/2_q.jpg"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		if flickr.AsImage || flickr.Title != "Golden Gate" || flickr.Description != "Alice" {
			t.Errorf("flickr = %+v", flickr)
		}
		wantPics := []string{"https://live.staticflickr.com/1/2_b.jpg", "https://live.staticflickr.com/1/2_q.jpg"}
		if !slices.Equal(flickr.Pictures, wantPics) {
			t.Errorf("flickr pictures = %v, want %v", flickr.Pictures, wantPics)
		}
	})

	t.Run("Empty live stream or stub responses return ErrEmpty", func(t *testing.T) {
		stubs := [][]byte{
			[]byte(`{"type":"video","version":"1.0","provider_name":"YouTube","html":"<iframe src=\"https://www.youtube.com/embed/jfKfPfyJRdk\"></iframe>"}`),
			[]byte(`{"type":"rich","version":"1.0","author_name":"alice","provider_name":"Tumblr","html":"<div class=\"tumblr-post\"></div>"}`),
			[]byte(`{"type":"rich","version":"1.0","provider_name":"Instagram","html":"<blockquote class=\"instagram-media\"><a href=\"https://instagram.com\">View</a></blockquote>"}`),
		}
		for _, body := range stubs {
			if doc, err := oembed.Parse(mustURL(t, "https://example.com/oembed"), body); !errors.Is(err, oembed.ErrEmpty) {
				t.Errorf("Parse(%s) = %+v, %v; want ErrEmpty", body, doc, err)
			}
		}
	})
}
