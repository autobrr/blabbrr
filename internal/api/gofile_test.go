package api

import (
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestGofileGuestTokenOnlyInGrant(t *testing.T) {
	r := startRig(t, Config{})
	parts := newParts(t, r.store, r.chat, nil)
	parts.Destinations = bouncer.NewUploadDestinations(r.store, parts.Accounts, history.UploadPolicy{"gofile": {MaxBytes: 12}})
	h := signedIn{New(parts, Config{}), r.handler.(signedIn).cookie}
	request := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "/api/upload-destinations"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: got %d, want %d without caching", method, path, w.Code, want)
		}
		if (want != 200 || !strings.HasSuffix(path, "/grant")) && strings.Contains(w.Body.String(), "marker") {
			t.Fatal("exposed guest token")
		}
		return w.Body.String()
	}
	const fields = `"service":"gofile","uploadBase":"https://upload.gofile.io/","readBase":"https://gofile.io/d/"`
	const add = `{"name":"Shares",` + fields + `}`
	request("POST", "", strings.Replace(add, "upload.gofile.io", "wrong.test", 1), 409)
	var d destination
	if err := json.Unmarshal([]byte(request("POST", "", add, 200)), &d); err != nil || d.Credential != "none" {
		t.Fatal("missing guest destination")
	}
	request("POST", "", add, 409)
	path := "/" + d.Version.ID
	v, _ := json.Marshal(d.Version)
	prefix := `{"version":` + string(v) + `,`
	grant := prefix + `"size":12,"mediaType":"text/plain"}`
	request("POST", path+"/grant", strings.Replace(grant, "12,", "13,", 1), 409)
	if strings.Contains(request("POST", path+"/grant", grant, 200), "token") {
		t.Fatal("first grant had a token")
	}
	guest := prefix + `"token":"first-marker"}`
	request("POST", path+"/guest", guest, 204)
	request("POST", path+"/guest", strings.Replace(guest, "first", "second", 1), 204)
	if !strings.Contains(request("GET", "", "", 200), `"credential":"saved"`) || !strings.Contains(request("POST", path+"/grant", grant, 200), `"token":"first-marker"`) {
		t.Fatal("missing winning token")
	}
	request("PUT", path, prefix+fields+`,"apiKey":""}`, 200)
	request("POST", path+"/guest", guest, 409)
	request("POST", path+"/grant", grant, 409)
}
