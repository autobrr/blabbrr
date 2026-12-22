package api

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/s0up4200/blabbrr/internal/oidc"
)

func TestContractRoutes(t *testing.T) {
	base, err := ParseBase("/")
	if err != nil {
		t.Fatal(err)
	}
	p := localProvider(t, "http://127.0.0.1/api/auth/oidc/callback")
	provider, err := oidc.New(oidc.Config{Issuer: p.issuer, ClientID: "chat", ClientSecret: "fixture", RedirectURL: p.callback}, base.OIDCCallback())
	if err != nil {
		t.Fatal(err)
	}
	parts := startRig(t, Config{Base: base}).parts
	parts.OIDC = provider
	handler, ok := parts.serve(Config{Base: base}).(chi.Routes)
	if !ok {
		t.Fatal("the handler does not list its routes, so nothing can compare them with a release")
	}
	var routes []string
	if err := chi.Walk(handler, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes = append(routes, method+" "+route)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(routes)
	parameter := regexp.MustCompile(`\{[^{}:]+\}`)
	for _, want := range []string{"GET /api/events", "GET /api/version", "POST /api/auth/oidc/rune/redeem", "POST /api/uploads", "POST /api/upload-destinations", "GET /uploads/{}/{}"} {
		if !slices.ContainsFunc(routes, func(route string) bool { return parameter.ReplaceAllString(route, "{}") == want }) {
			t.Errorf("the contract lacks %s", want)
		}
	}
	directory := os.Getenv("BLABBRR__CONTRACT")
	if directory == "" {
		return
	}
	contract, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("routes.json", contract, 0o600); err != nil {
		t.Fatal(err)
	}
}
