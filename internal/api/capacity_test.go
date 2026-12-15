package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

func TestBudgetRejectsAnUploadWithoutReadingOrDeletingHistory(t *testing.T) {
	b, err := capacity.Open(t.Context(), t.TempDir(), capacity.Limits{Uploads: 7})
	if err != nil {
		t.Fatal(err)
	}
	member, _ := uploadServer(t, 12, Config{Storage: b})
	put(t, member, "/api/uploads?name=first", "12345")
	url := "/api/uploads?name=second"
	response := send(t, member, http.MethodPost, url, strings.NewReader("too long"))
	if response.Code != http.StatusInsufficientStorage {
		t.Fatalf("expected 507, got %d", response.Code)
	}
	if _, err := b.Reserve(3); !errors.Is(err, capacity.ErrSpace) {
		t.Fatal(err)
	}
	response = send(t, member, http.MethodPost, url, unsized{strings.NewReader("x")})
	if response.Code != http.StatusInsufficientStorage {
		t.Fatalf("unbounded body escaped reservation: %d", response.Code)
	}
	put(t, member, url, "xy")
	data := send(t, member, http.MethodGet, "/api/storage", nil)
	if data.Code != 200 || !strings.Contains(data.Body.String(), `"files":7`) || !strings.Contains(data.Body.String(), `"pressure":"full"`) {
		t.Fatalf("storage %d %v", data.Code, data.Body.String())
	}
}

func TestUnavailableUploadCountBlocksUploadsAndKeepsSettingsUsable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "uploads")
	b, err := capacity.Open(t.Context(), dir, capacity.Limits{Uploads: 64})
	if err != nil {
		t.Fatal(err)
	}
	member, _ := uploadServer(t, 12, Config{Storage: b})
	if err := os.WriteFile(path, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Refresh(t.Context()); err == nil {
		t.Fatal("accepted unreadable file count")
	}
	if response := send(t, member, http.MethodPost, "/api/uploads?name=busy", strings.NewReader("test")); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable count allowed upload, status %d", response.Code)
	}
	data := send(t, member, http.MethodGet, "/api/storage", nil)
	if data.Code != 200 || !strings.Contains(data.Body.String(), `"pressure":"unknown"`) {
		t.Fatalf("storage status %d, body %s", data.Code, data.Body.String())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := b.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	put(t, member, "/api/uploads?name=resumed", "upload")
}

func TestUnavailableUploadStoreKeepsTheAccountAndStorageOpen(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(context.WithoutCancel(t.Context()))
	parts := newParts(t, store, bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{Timing: fastTiming}), fstest.MapFS{})
	parts.Uploads = nil
	raw := New(parts, Config{})
	member := signedIn{next: raw, cookie: setUp(t, raw, "/")}
	for _, item := range []struct {
		method, path string
		want         int
		text         string
	}{
		{http.MethodGet, "/api/storage", http.StatusOK, `"pressure":"unavailable"`},
		{http.MethodPost, "/api/uploads?name=busy", http.StatusServiceUnavailable, "unavailable"},
		{http.MethodGet, "/uploads/invalid/missing", http.StatusServiceUnavailable, "unavailable"},
	} {
		response := send(t, member, item.method, item.path, strings.NewReader("test"))
		if response.Code != item.want || !strings.Contains(response.Body.String(), item.text) {
			t.Errorf("%s %d: %s", item.path, response.Code, response.Body.String())
		}
	}
}
