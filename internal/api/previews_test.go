package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/previews"
)

type cannedPreviews struct{}

func (cannedPreviews) Preview(_ context.Context, link string, allow func(string) error) (previews.Preview, error) {
	if err := allow("example.com"); err != nil {
		return previews.Preview{}, fmt.Errorf("%w: %w", previews.ErrRefused, err)
	}
	switch link {
	case "https://example.com/ok":
		return previews.Preview{Link: link, Site: "example.com", Kind: previews.Page, Title: "A page", Picture: previews.Picture{Token: "tok", Width: 2, Height: 1, Type: "image/png", Bytes: 15}}, nil
	case "https://example.com/empty":
		return previews.Preview{}, fmt.Errorf("%w: the page has no title", previews.ErrNothing)
	}
	return previews.Preview{}, errors.New("dial tcp: connection refused")
}

func (cannedPreviews) Picture(_ context.Context, token string) (previews.PictureData, error) {
	if token != "tok" {
		return previews.PictureData{}, previews.ErrNoPicture
	}
	return previews.PictureData{Type: "image/png", Data: []byte("\x89PNG not really")}, nil
}

func TestALinkPreviewAndItsPictureComeThroughTheChatTheyWerePostedIn(t *testing.T) {
	ctx := t.Context()
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming, Previews: cannedPreviews{}})
	runCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := chat.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})
	raw := newParts(t, store, chat, fstest.MapFS{}).serve(Config{})
	handler := signedIn{next: raw, cookie: setUp(t, raw, "/")}
	network, err := chat.AddNetwork(ctx, domain.NetworkConfig{Name: "net", Address: "127.0.0.1:1", Nick: "me", Disabled: true, Channels: []domain.ChannelConfig{{Name: "#news"}}})
	if err != nil {
		t.Fatal(err)
	}
	buffers, err := store.Reader().Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	news := buffers[slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.Network == network.ID && buffer.Name == "#news" })].ID
	call := func(method, path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		request.Header.Set("X-Requested-With", "blabbrr-test")
		request.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(response, request)
		return response
	}
	preview := func(link string) *httptest.ResponseRecorder {
		return call(http.MethodGet, "/api/buffers/"+strconv.FormatInt(int64(news), 10)+"/preview?link="+url.QueryEscape(link), "")
	}

	if off := preview("https://example.com/ok"); off.Code != http.StatusForbidden || !strings.Contains(off.Body.String(), "link previews are off in #news") {
		t.Errorf("with previews off a link answered %d %s", off.Code, off.Body.String())
	}
	if turned := call(http.MethodPatch, "/api/preferences", `{"linkPreviews":true}`); turned.Code != http.StatusOK || !strings.Contains(turned.Body.String(), `"linkPreviews":true`) {
		t.Fatalf("turning previews on answered %d %s", turned.Code, turned.Body.String())
	}
	shown := preview("https://example.com/ok")
	if shown.Code != http.StatusOK || !strings.Contains(shown.Body.String(), `"title":"A page"`) || !strings.Contains(shown.Body.String(), `"picture":{"token":"tok","width":2,"height":1,"type":"image/png","bytes":15,"animated":false}`) {
		t.Fatalf("the preview answered %d %s", shown.Code, shown.Body.String())
	}
	if cache := shown.Header().Get("Cache-Control"); cache != "no-store" {
		t.Errorf("a preview is cached with %q, want no-store so another account on the browser asks again", cache)
	}
	if empty := preview("https://example.com/empty"); empty.Code != http.StatusNotFound || !strings.Contains(empty.Body.String(), "the page has no title") {
		t.Errorf("a page with nothing to show answered %d %s", empty.Code, empty.Body.String())
	}
	if down := preview("https://example.com/down"); down.Code != http.StatusBadGateway || strings.Contains(down.Body.String(), "dial tcp") {
		t.Errorf("a site that did not answer gave %d %s, want 502 without the dial error", down.Code, down.Body.String())
	}
	picture := call(http.MethodGet, "/api/previews/tok", "")
	if picture.Code != http.StatusOK || picture.Body.String() != "\x89PNG not really" {
		t.Fatalf("the picture answered %d %q", picture.Code, picture.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private, max-age=86400",
	} {
		if got := picture.Header().Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if unknown := call(http.MethodGet, "/api/previews/other", ""); unknown.Code != http.StatusNotFound {
		t.Errorf("a picture blabbrr never gave out answered %d", unknown.Code)
	}
	chosen := call(http.MethodPut, "/api/buffers/"+strconv.FormatInt(int64(news), 10)+"/previews", `{"previews":"off"}`)
	if chosen.Code != http.StatusOK || !strings.Contains(chosen.Body.String(), `"previews":"off"`) {
		t.Fatalf("turning previews off in #news answered %d %s", chosen.Code, chosen.Body.String())
	}
	if off := preview("https://example.com/ok"); off.Code != http.StatusForbidden {
		t.Errorf("after #news turned them off a link answered %d", off.Code)
	}
	if odd := call(http.MethodPut, "/api/buffers/"+strconv.FormatInt(int64(news), 10)+"/previews", `{"previews":"loud"}`); odd.Code != http.StatusBadRequest {
		t.Errorf("an unknown choice answered %d", odd.Code)
	}
}
