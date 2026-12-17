package oidc_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/oidc"
)

func TestCancellingOneDeviceLeavesDiscoveryRunningForOthers(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, map[string]string{
			"issuer": server.URL, "authorization_endpoint": server.URL + "/login",
			"token_endpoint": server.URL + "/token", "jwks_uri": server.URL + "/keys",
		})
	})
	server.Start()
	defer server.Close()
	provider, err := oidc.New(oidc.Config{
		Issuer: server.URL, ClientID: "chat", ClientSecret: "fixture",
		RedirectURL: "http://localhost/callback",
	}, "/callback")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		provider.Retry(ctx)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("discovery did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("the cancelled device waited for the provider")
	}
	close(release)
	provider.Retry(t.Context())
	if !provider.Available() || calls.Load() != 1 {
		t.Fatal("the other device lost the original discovery")
	}
}
