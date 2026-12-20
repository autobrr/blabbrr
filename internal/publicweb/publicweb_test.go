package publicweb

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"code.dny.dev/ssrf"
)

func TestTheSiteIsTheRegistrableDomainOfTheServer(t *testing.T) {
	for host, want := range map[string]string{
		"irc.example.org:6697":      "example.org",
		"IRC.Example.ORG.":          "example.org",
		"irc.eu.example.co.uk:6697": "example.co.uk",
		"127.0.0.1:6667":            "",
		"[::1]:6697":                "",
		"8.8.8.8":                   "",
		"https://HDBits.org/login":  "hdbits.org",
		"redacted.sh/":              "redacted.sh",
		"soju.example.ts.net:6667":  "",
		"[::ffff:8.8.8.8]:6697":     "",
		"localhost:6667":            "",
		"soju":                      "",
		"box.lan:6667":              "",
		"irc.home.arpa":             "",
		"chat.example.onion":        "",
		"":                          "",
	} {
		site, ok := Site(host)
		if site != want || ok != (want != "") {
			t.Errorf("Site(%q) = %q, %v; want %q", host, site, ok, want)
		}
	}
}

func TestThePublicClientNeverReachesAPrivateAddress(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte("private"))
	}))
	t.Cleanup(local.Close)
	_, err := New("blabbrr-test").Get(t.Context(), Ask{URL: local.URL, Accept: "text/html", Limit: 1024})
	if !errors.Is(err, ssrf.ErrProhibitedIP) {
		t.Fatalf("got %v, want the loopback address refused", err)
	}
}

func TestAnAnswerFromTheSiteComesBackUnlessItFailedOrRedirectedTooOften(t *testing.T) {
	var agent, accept string
	site := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/page":
			if _, ok := request.Header["Accept-Language"]; ok {
				t.Error("the site received a language preference when none was set")
			}
			agent, accept = request.UserAgent(), request.Header.Get("Accept")
			_, _ = response.Write([]byte("hello"))
		case request.URL.Path == "/gone":
			http.NotFound(response, request)
		case strings.HasPrefix(request.URL.Path, "/hop/"):
			hop, _ := strconv.Atoi(strings.TrimPrefix(request.URL.Path, "/hop/"))
			http.Redirect(response, request, "/hop/"+strconv.Itoa(hop+1), http.StatusFound)
		}
	}))
	t.Cleanup(site.Close)
	client := Unguarded(site.Client(), "blabbrr-test")

	answer, err := client.Get(t.Context(), Ask{URL: site.URL + "/page", Accept: "text/html", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if string(answer.Body) != "hello" || answer.Cut || answer.URL.Path != "/page" {
		t.Errorf("got %+v, want the whole page", answer)
	}
	if agent != "blabbrr-test" || accept != "text/html" {
		t.Errorf("the site saw agent %q and accept %q", agent, accept)
	}
	if answer, err := client.Get(t.Context(), Ask{URL: site.URL + "/page", Accept: "text/html", Limit: 4}); err != nil || string(answer.Body) != "hell" || !answer.Cut {
		t.Errorf("got %+v, %v, want the page cut at the limit", answer, err)
	}
	if _, err := client.Get(t.Context(), Ask{URL: site.URL + "/gone", Limit: 1024}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("got %v, want the 404 as an error", err)
	}
	if _, err := client.Get(t.Context(), Ask{URL: site.URL + "/hop/0", Limit: 1024}); err == nil || !strings.Contains(err.Error(), "redirected more than 5 times") {
		t.Errorf("got %v, want the redirect loop cut off", err)
	}
	var hops []string
	stop := errors.New("not there")
	_, err = client.Get(t.Context(), Ask{URL: site.URL + "/hop/0", Limit: 1024, Follow: func(next *url.URL) error {
		hops = append(hops, next.Path)
		if next.Path == "/hop/2" {
			return stop
		}
		return nil
	}})
	if !errors.Is(err, stop) || !slices.Equal(hops, []string{"/hop/1", "/hop/2"}) {
		t.Errorf("got %v after %v, want the walk stopped before /hop/2", err, hops)
	}
}
