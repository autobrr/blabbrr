package api

import (
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

func TestUploadGrantsFollowCurrentPolicyAndDestination(t *testing.T) {
	r := startRig(t, Config{})
	const collection = "/api/upload-destinations"
	const fields = `"service":"chibisafe","name":"Pictures","uploadBase":"https://put.test","readBase":"https://read.test/files/"`
	const add = `{` + fields + `,"apiKey":"disposable-marker"}`
	request := func(policy history.UploadPolicy, local bool) func(string, string, string, int) string {
		parts := newParts(t, r.store, r.chat, nil)
		if !local {
			parts.Uploads = &uploads.Store{}
		}
		parts.Destinations = bouncer.NewUploadDestinations(r.store, parts.Accounts, policy)
		h := signedIn{New(parts, Config{}), r.handler.(signedIn).cookie}
		return func(method, path, body string, want int) string {
			t.Helper()
			req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
			}
			if want == 200 && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("cacheable destination reply")
			}
			if (!strings.HasSuffix(path, "/grant") || want != 200) && strings.Contains(w.Body.String(), "marker") {
				t.Fatal("ordinary response leaked key")
			}
			return w.Body.String()
		}
	}
	allowed := history.UploadPolicy{"chibisafe": {}}
	const preference = "/api/upload-default"
	if !strings.Contains(request(nil, false)("GET", collection, "", 200), `"default":""`) {
		t.Fatal("new account has no explicit never-selected state")
	}
	for _, local := range []bool{false, true} {
		on, off := request(allowed, local), request(nil, local)
		off("POST", collection, add, 409)
		for _, base := range []string{"http://put.test", "https://user@put.test", "https://put.test:99999", "https://put.test/?", "https://put.test/../upload", "https://put.test/%2f"} {
			on("POST", collection, strings.Replace(add, "https://put.test", base, 1), 400)
		}
		saved := on("POST", collection, add, 200)
		var d destination
		if err := json.Unmarshal([]byte(saved), &d); err != nil || d.Version.ID == "" || d.Credential != "saved" || !d.Allowed {
			t.Fatal("missing destination")
		}
		if !strings.Contains(off("GET", collection, "", 200), `"allowed":false`) {
			t.Fatal("excluded destination disappeared")
		}
		path := collection + "/" + d.Version.ID
		version, _ := json.Marshal(d.Version)
		on("PUT", preference, string(version), 204)
		off("PUT", preference, string(version), 409)
		grant := `{"version":` + string(version) + `,"size":12,"mediaType":"text/plain"}`
		off("POST", path+"/grant", grant, 409)
		on("POST", path+"/grant", strings.Replace(grant, "12,", "0,", 1), 409)
		if !strings.Contains(on("POST", path+"/grant", grant, 200), "disposable-marker") {
			t.Fatal("grant missing key")
		}
		rename := `{"version":` + string(version) + `,` + strings.Replace(fields, "Pictures", "Holiday", 1) + `}`
		on("PUT", path, rename, 200)
		edit := `{"version":` + string(version) + `,` + strings.Replace(fields, `"name":"Pictures",`, "", 1) + `,"apiKey":"replacement-marker"}`
		off("PUT", path, edit, 409)
		if err := json.Unmarshal([]byte(on("PUT", path, edit, 200)), &d); err != nil {
			t.Fatal(err)
		}
		if d.Name != "Holiday" {
			t.Fatal("key replacement undid another device’s rename")
		}
		on("POST", path+"/grant", grant, 409)
		on("PUT", preference, string(version), 409)
		version, _ = json.Marshal(d.Version)
		off("DELETE", path, string(version), 204)
		if strings.Contains(on("GET", collection, "", 200), "Holiday") {
			t.Fatal("removed destination returned")
		}
		if !strings.Contains(request(nil, local)("GET", collection, "", 200), `"default":"`+d.Version.ID+`"`) {
			t.Fatal("lost default forgotten after deletion")
		}
		builtIn := `{"id":"built-in","configuration":"` + (&Server{}).uploadDestination().Configuration + `","credential":""}`
		on("PUT", preference, `{"id":"built-in","configuration":"old"}`, 409)
		request(nil, false)("PUT", preference, builtIn, 409)
		request(nil, true)("PUT", preference, builtIn, 204)
		if !strings.Contains(request(nil, false)("GET", collection, "", 200), `"default":"built-in"`) {
			t.Fatal("lost built-in default forgotten after disablement")
		}
	}
}

func TestZiplineGrantUsesApprovedOriginAndPreparedSize(t *testing.T) {
	r := startRig(t, Config{})
	parts := newParts(t, r.store, r.chat, nil)
	parts.Destinations = bouncer.NewUploadDestinations(r.store, parts.Accounts, history.UploadPolicy{"chibisafe": {}, "zipline": {MaxBytes: 12}})
	h := signedIn{New(parts, Config{}), r.handler.(signedIn).cookie}
	const collection = "/api/upload-destinations"
	request := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, collection+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("destination %s returned %d, want %d without caching", path, w.Code, want)
		}
		if (path == "" || want != 200) && strings.Contains(w.Body.String(), "marker") {
			t.Fatal("token in ordinary response")
		}
		return w.Body.String()
	}
	const add = `{"service":"zipline","name":"Travel","uploadBase":"https://put.test/zip","apiKey":"test-marker"}`
	request("POST", "", strings.Replace(add, "zipline", "chibisafe", 1), 400)
	request("POST", "", strings.Replace(add, `"apiKey"`, `"readBase":"http://get.test","apiKey"`, 1), 400)
	var d destination
	if err := json.Unmarshal([]byte(request("POST", "", add, 200)), &d); err != nil || d.ReadBase != "https://put.test/" || d.Credential != "saved" {
		t.Fatal("missing default read address or credential")
	}
	v, _ := json.Marshal(d.Version)
	request("PUT", "/"+d.Version.ID, `{"version":`+string(v)+`,"name":"Other","service":"chibisafe","uploadBase":"https://put.test/zip/","readBase":"https://put.test/"}`, 409)
	path := "/" + d.Version.ID + "/grant"
	body := `{"version":` + string(v) + `,"size":12,"mediaType":"text/plain"}`
	request("POST", path, strings.Replace(body, "12,", "13,", 1), 409)
	for _, size := range []string{"11,", "12,"} {
		var grant map[string]any
		if err := json.Unmarshal([]byte(request("POST", path, strings.Replace(body, "12,", size, 1), 200)), &grant); err != nil || grant["service"] != "zipline" || grant["token"] != "test-marker" || grant["apiKey"] != nil || grant["uploadBase"] != d.UploadBase || grant["readBase"] != d.ReadBase {
			t.Fatal("wrong Zipline grant")
		}
	}
}
