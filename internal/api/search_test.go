package api

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestSearchDatesFollowTheTimeZoneOfTheClient(t *testing.T) {
	started := startRig(t, Config{})
	local := time.Date(2026, 7, 4, 0, 0, 0, 0, time.Local)
	for zone, want := range map[string]time.Time{
		"America/Los_Angeles": time.Date(2026, 7, 4, 7, 0, 0, 0, time.UTC),
		"Europe/Oslo":         time.Date(2026, 7, 3, 22, 0, 0, 0, time.UTC),
		"":                    local,
		"Moon/Tranquility":    local,
	} {
		path := "/api/search?" + url.Values{"q": {"after:2026-07-04 before:2026-07-04"}, "zone": {zone}}.Encode()
		response := httptest.NewRecorder()
		started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		var found history.SearchResult
		if err := json.Unmarshal(response.Body.Bytes(), &found); err != nil {
			t.Fatal(err)
		}
		got := [2]domain.UnixMilli{found.Query.After, found.Query.Before}
		if day := [2]domain.UnixMilli{domain.UnixMilli(want.UnixMilli()), domain.UnixMilli(want.AddDate(0, 0, 1).UnixMilli())}; got != day {
			t.Errorf("in %q the day runs from %v to %v, want it to start at %v", zone, time.UnixMilli(int64(got[0])).UTC(), time.UnixMilli(int64(got[1])).UTC(), want.UTC())
		}
	}
}
