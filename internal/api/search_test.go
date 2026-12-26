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
	local := func(day int) time.Time { return time.Date(2026, 7, day, 0, 0, 0, 0, time.Local) }
	utc := func(month time.Month, day, hour int) time.Time {
		return time.Date(2026, month, day, hour, 0, 0, 0, time.UTC)
	}
	for _, check := range []struct {
		zone, day     string
		after, before time.Time
	}{
		{"", "2026-07-04", local(4), local(5)},
		{"Moon/Tranquility", "2026-07-04", local(4), local(5)},
		{"Asia/Tokyo", "2026-07-04", utc(7, 3, 15), utc(7, 4, 15)},
		{"America/Los_Angeles", "2026-07-04", utc(7, 4, 7), utc(7, 5, 7)},
		{"America/Los_Angeles", "2026-03-08", utc(3, 8, 8), utc(3, 9, 7)},
		{"Europe/Oslo", "2026-10-25", utc(10, 24, 22), utc(10, 25, 23)},
		{"America/Santiago", "2026-09-05", utc(9, 5, 4), utc(9, 6, 4)},
		{"America/Santiago", "2026-09-06", utc(9, 6, 4), utc(9, 7, 3)},
		{"Africa/Cairo", "2026-04-23", utc(4, 22, 22), utc(4, 23, 22)},
		{"Africa/Cairo", "2026-04-24", utc(4, 23, 22), utc(4, 24, 21)},
	} {
		path := "/api/search?" + url.Values{"q": {"after:" + check.day + " before:" + check.day}, "zone": {check.zone}}.Encode()
		response := httptest.NewRecorder()
		started.handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		var found history.SearchResult
		if err := json.Unmarshal(response.Body.Bytes(), &found); err != nil {
			t.Fatal(err)
		}
		got := [2]domain.UnixMilli{found.Query.After, found.Query.Before}
		if want := [2]domain.UnixMilli{domain.UnixMilli(check.after.UnixMilli()), domain.UnixMilli(check.before.UnixMilli())}; got != want {
			t.Errorf("%s in %q runs from %v to %v, want %v to %v", check.day, check.zone, time.UnixMilli(int64(got[0])).UTC(), time.UnixMilli(int64(got[1])).UTC(), check.after.UTC(), check.before.UTC())
		}
	}
}
