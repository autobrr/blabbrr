package api

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestAShortSearchReachesOldMessagesInOneRequest(t *testing.T) {
	started := startRig(t, Config{})
	network, err := started.store.SaveNetwork(t.Context(), domain.NetworkConfig{Name: "archive"})
	if err != nil {
		t.Fatal(err)
	}
	room, _, err := started.store.EnsureBuffer(t.Context(), network.ID, "#archive", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	drafts := make([]history.Draft, 34_000)
	for i := range drafts {
		drafts[i] = history.Draft{Buffer: room.ID, Time: domain.UnixMilli(i + 1), Kind: domain.KindMessage, Nick: "ivy", Text: "ocean"}
	}
	drafts[0].Text = "gg"
	if _, err := started.store.Append(t.Context(), drafts...); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/search?q=gg", nil))
	var found history.SearchResult
	if err := json.Unmarshal(response.Body.Bytes(), &found); err != nil {
		t.Fatal(err)
	}
	if len(found.Hits) != 1 || found.Hits[0].Text != "gg" {
		t.Errorf("found %d messages and more from %d, want the oldest one", len(found.Hits), found.Next)
	}
}
