package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

func TestAutobrrCommandsRotateAndRevokeWhileRunning(t *testing.T) {
	data := t.TempDir()
	if _, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", "ivy", "--password", "fixture-only"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store, err := history.Open(ctx, userDatabase(t, data, "ivy"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()
	chat := bouncer.New(store, hub.New(), zerolog.Nop(), bouncer.Options{})
	done := make(chan error, 1)
	go func() {
		err := chat.Run(ctx)
		select {
		case done <- err:
		default:
		}
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	if _, err := chat.AddNetwork(ctx, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:1", Nick: "ivy", Disabled: true, Channels: []domain.ChannelConfig{{Name: "#a"}, {Name: "#b"}}}); err != nil {
		t.Fatal(err)
	}
	cli := func(args ...string) string {
		t.Helper()
		out, err := runBlabbrr(t, "", append([]string{"autobrr", "--data-dir", data}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	valid := func(password string, on bool) {
		t.Helper()
		got, err := store.AutobrrActive(ctx, sha256.Sum256([]byte(password)))
		if err != nil || got != on {
			t.Fatalf("expected grant active=%v, got %v (%v)", on, got, err)
		}
	}
	first := cli("grant", "local", "#a", "#b")
	valid(first, true)
	second := cli("grant", "local", "#a")
	valid(second, true)
	valid(first, false)
	if out := cli("revoke", "local"); out != "" {
		t.Fatal("unexpected output after revocation")
	}
	valid(second, false)

	grant := cli("grant", "local", "#a")
	id := domain.SignInIdentity{Issuer: "https://login.example.test", Subject: "Ada"}
	policy, err := auth.NewOIDCPolicy(id.Issuer, "", "")
	if err != nil {
		t.Fatal(err)
	}
	accounts := openAccounts(t, data, auth.Options{OIDC: policy, DisableBuiltInLogin: true})
	if err := accounts.ApplyPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	valid(grant, true)
	holder, pass, err := accounts.SignInOIDC(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"phone", "laptop"} {
		if err := accounts.StartOIDCSession(ctx, token, holder.UserID, pass, id, []byte("device"), accounts.SessionDeadline(false)); err != nil {
			t.Fatal(err)
		}
		device := domain.PushDevice{SessionID: auth.SessionID(token), Endpoint: "https://push.test/" + token, P256dh: "key", Auth: "secret"}
		if err := store.SavePushDevice(ctx, device, 1, 16); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runBlabbrr(t, "", "change-password", "--data-dir", data, "--new-password", "new local password"); err != nil {
		t.Fatal(err)
	}
	valid(grant, false)
	if devices, err := store.PushDevices(ctx); err != nil || len(devices) != 0 {
		t.Fatalf("the CLI reset left the ended sign-ins' devices %+v %v", devices, err)
	}
	for _, token := range []string{"phone", "laptop"} {
		if _, err := accounts.Resume(ctx, token, pass); !errors.Is(err, auth.ErrRefused) {
			t.Fatalf("%s after CLI reset: %v", token, err)
		}
	}
	credentials := auth.Credentials{Username: "ivy", Password: "new local password"}
	if _, _, err := accounts.SignIn(ctx, credentials); !errors.Is(err, auth.ErrRefused) {
		t.Fatalf("CLI reset bypassed the password ban: %v", err)
	}
	if _, _, err := openAccounts(t, data, auth.Options{}).SignIn(ctx, credentials); err != nil {
		t.Fatalf("password after lifting the ban: %v", err)
	}
}

func TestAutobrrListenerRejectsIncompleteSettings(t *testing.T) {
	t.Setenv("BLABBRR__AUTOBRR_LISTEN", "127.0.0.1:0")
	t.Setenv("BLABBRR__AUTOBRR_CERT", "")
	t.Setenv("BLABBRR__AUTOBRR_KEY", "")
	_, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0")
	if err == nil || !strings.Contains(err.Error(), "autobrr-cert") {
		t.Fatalf("missing certificate accepted: %v", err)
	}
}
