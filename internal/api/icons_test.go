package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/icons"
)

type oneIcon struct{ icon icons.Icon }

func (o oneIcon) Fetch(context.Context, string) (icons.Icon, error) { return o.icon, nil }

func TestANetworkIconIsAPictureTheBrowserKeepsUntilItChanges(t *testing.T) {
	ctx := t.Context()
	store, err := history.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
	mark := icons.Icon{PNG: []byte("\x89PNG not really"), Hash: "a1b2c3d4e5f6", Tone: icons.Light}
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming, Icons: oneIcon{icon: mark}})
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

	_, watching, err := chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watching.Close()
	tracker, err := chat.AddNetwork(ctx, domain.NetworkConfig{Name: "tracker", Address: "127.0.0.1:1", Nick: "me", Upstream: "irc.example.org", Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	local, err := chat.AddNetwork(ctx, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:2", Nick: "me", Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for worn := false; !worn; {
		select {
		case event := <-watching.Events():
			changed, ok := event.(domain.NetworkChanged)
			worn = ok && changed.Status.ID == tracker.ID && changed.Status.Icon == mark.Hash
		case <-deadline.C:
			t.Fatal("the network never wore its icon")
		}
	}

	get := func(path string, headers ...string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		for index := 0; index+1 < len(headers); index += 2 {
			request.Header.Set(headers[index], headers[index+1])
		}
		handler.ServeHTTP(response, request)
		return response
	}
	icon := "/api/networks/" + strconv.FormatInt(int64(tracker.ID), 10) + "/icon"
	kept := get(icon + "?v=" + mark.Hash)
	if kept.Code != http.StatusOK || kept.Body.String() != string(mark.PNG) {
		t.Fatalf("the icon answered %d %q", kept.Code, kept.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'",
		"Cache-Control":           "private, max-age=31536000, immutable",
		"ETag":                    `"a1b2c3d4e5f6"`,
	} {
		if got := kept.Header().Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if stale := get(icon + "?v=000000000000"); stale.Header().Get("Cache-Control") != "private, no-cache" {
		t.Errorf("an icon asked for under an old version is kept with %q, want it checked again", stale.Header().Get("Cache-Control"))
	}
	if same := get(icon, "If-None-Match", `"a1b2c3d4e5f6"`); same.Code != http.StatusNotModified || same.Body.Len() != 0 {
		t.Errorf("asking with the current tag answered %d with %d bytes, want 304 and no body", same.Code, same.Body.Len())
	}
	if none := get("/api/networks/" + strconv.FormatInt(int64(local.ID), 10) + "/icon"); none.Code != http.StatusNotFound {
		t.Errorf("a network with no website answered %d, want 404", none.Code)
	}
}
