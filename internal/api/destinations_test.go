package api

import (
	"encoding/json/v2"
	"net/http/httptest"
	"net/url"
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
		parts.Destinations = bouncer.NewUploadDestinations(r.store, parts.check, policy)
		h := signedIn{parts.serve(Config{}), r.handler.(signedIn).cookie}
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
		builtIn := `{"id":"built-in","configuration":"` + (&Server{site: &site{}}).uploadDestination().Configuration + `","credential":""}`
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
	parts.Destinations = bouncer.NewUploadDestinations(r.store, parts.check, history.UploadPolicy{"chibisafe": {}, "zipline": {MaxBytes: 12}})
	h := signedIn{parts.serve(Config{}), r.handler.(signedIn).cookie}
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

func TestS3GrantBindsOnePreparedObject(t *testing.T) {
	r := startRig(t, Config{})
	parts := newParts(t, r.store, r.chat, nil)
	parts.Destinations = bouncer.NewUploadDestinations(r.store, parts.check, history.SupportedUploads())
	h := signedIn{parts.serve(Config{}), r.handler.(signedIn).cookie}
	request := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "/api/upload-destinations"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if strings.HasSuffix(path, "/grant") {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		out := w.Body.String()
		if encoding := w.Header().Get("Content-Encoding"); encoding != "" {
			t.Fatalf("%s %s answered with encoding %q", method, path, encoding)
		}
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(out, "secret-marker") || (!strings.HasSuffix(path, "/grant") && strings.Contains(out, "marker")) {
			t.Fatalf("unsafe or unexpected %s response (%d)", method, w.Code)
		}
		return out
	}
	const fields = `"service":"s3","uploadBase":"https://put.test/","readBase":"https://read.test/files/","bucket":"travel","region":"auto","addressing":"path"`
	session := "session-marker" + strings.Repeat("0", 2048)
	keys := `"accessKeyId":"id-marker","apiKey":"secret-marker","sessionToken":"` + session + `"`
	add := `{"name":"Photos",` + fields + `,` + keys + `}`
	var d destination
	if err := json.Unmarshal([]byte(request("POST", "", add, 200)), &d); err != nil || d.Credential != "saved" {
		t.Fatal("missing credential")
	}
	request("GET", "", "", 200)
	v, _ := json.Marshal(d.Version)
	path := "/" + d.Version.ID
	prefix := `{"version":` + string(v) + `,`
	file := prefix + `"size":12,"mediaType":"image/jpeg","name":"clean.jpg"}`
	grant := func(body string) string {
		var g struct {
			PutURL      string `json:"putUrl"`
			Disposition string `json:"disposition"`
		}
		if json.Unmarshal([]byte(request("POST", path+"/grant", body, 200)), &g) != nil {
			t.Fatal("invalid response")
		}
		u, err := url.Parse(g.PutURL)
		if err != nil || u.Host != "put.test" || !strings.HasPrefix(u.Path, "/travel/") || strings.Contains(u.Path, "clean") || u.Query().Get("X-Amz-SignedHeaders") != "content-disposition;content-length;content-type;host" || u.Query().Get("X-Amz-Expires") != "300" || u.Query().Get("X-Amz-Security-Token") != session {
			t.Fatal("wrong signed request")
		}
		if strings.HasPrefix(g.Disposition, "inline") != (body == file) {
			t.Fatal("wrong display policy")
		}
		return u.Path
	}
	if first := grant(file); first == grant(file) {
		t.Fatal("reused object")
	}
	grant(strings.Replace(file, ".jpg", ".html", 1))
	grant(strings.Replace(file, "image/jpeg", "text/html", 1))
	request("POST", path+"/grant", strings.Replace(file, "12,", "5368709121,", 1), 409)
	request("PUT", path, prefix+strings.Replace(fields, "travel", "archive", 1)+"}", 200)
	request("POST", path+"/grant", file, 409)
	if !strings.Contains(request("GET", "", "", 200), `"credential":"none"`) {
		t.Fatal("credentials survived a bucket change")
	}
	virtual := strings.Replace(add, `"path"`, `"virtual"`, 1)
	if err := json.Unmarshal([]byte(request("POST", "", virtual, 200)), &d); err != nil {
		t.Fatal(err)
	}
	v, _ = json.Marshal(d.Version)
	response := request("POST", "/"+d.Version.ID+"/grant", `{"version":`+string(v)+`,"size":1,"name":"map.png","mediaType":"image/png"}`, 200)
	if !strings.Contains(response, "https://travel.put.test/") || !strings.Contains(response, "%2Fauto%2Fs3%2Faws4_request") || !strings.Contains(response, ".png?") {
		t.Fatal("wrong virtual host or region")
	}
}
