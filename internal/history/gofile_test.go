package history

import (
	"errors"
	"strconv"
	"sync"
	"testing"
)

var guestHost = UploadEndpoint{Service: "gofile", UploadBase: "https://upload.gofile.io/", ReadBase: "https://gofile.io/d/"}

func TestGofileKeylessGrant(t *testing.T) {
	ctx := t.Context()
	store, _, ivy, ash := uploadFixture(t)
	d := store.UploadDestinations(uploadAccounts(t, store).AllowsSession, SupportedUploads())
	saved, err := d.Add(ctx, ivy, "Temporary", guestHost, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetDefault(ctx, ivy, saved.Version); err != nil {
		t.Fatalf("set default before first upload: %v", err)
	}
	list, err := d.List(ctx, ash)
	if err != nil || list.Default != saved.Version.ID {
		t.Fatalf("default missing on other device: %v", err)
	}
	grant, err := d.Grant(ctx, ash, saved.Version, prepared)
	if err != nil || grant != (UploadGrant{Endpoint: guestHost}) {
		t.Fatalf("first grant: %v", err)
	}
	for _, forged := range []UploadEndpoint{
		{Service: "gofile", UploadBase: chibi.UploadBase, ReadBase: guestHost.ReadBase},
		{Service: "gofile", UploadBase: guestHost.UploadBase, ReadBase: chibi.ReadBase},
	} {
		if _, err := d.Add(ctx, ivy, "Other", forged, ""); !errors.Is(err, ErrUploadRefused) {
			t.Fatalf("accepted forged endpoint: %v", err)
		}
	}
	if _, err := d.Add(ctx, ivy, "Other", guestHost, uploadMarker); !errors.Is(err, ErrUploadRefused) {
		t.Fatal("accepted supplied token")
	}
	if _, _, err := d.Edit(ctx, ivy, saved.Version, UploadEdit{APIKey: new(uploadMarker)}); !errors.Is(err, ErrUploadRefused) {
		t.Fatal("accepted replacement token")
	}
	refuseUpload(t, d, ivy, saved.Version, PreparedUpload{})
}

func TestGofileGuestWinnerAndReset(t *testing.T) {
	ctx := t.Context()
	store, _, ivy, ash := uploadFixture(t)
	accounts := uploadAccounts(t, store)
	d := store.UploadDestinations(accounts.AllowsSession, SupportedUploads())
	saved, err := d.Add(ctx, ivy, "Temporary", guestHost, "")
	if err != nil {
		t.Fatal(err)
	}
	v := saved.Version
	excluded := store.UploadDestinations(accounts.AllowsSession, UploadPolicy{"zipline": {}})
	if err := excluded.SetDefault(ctx, ivy, v); !errors.Is(err, ErrUploadRefused) {
		t.Fatalf("disabled Gofile default: %v", err)
	}
	if _, err := excluded.SaveGuest(ctx, ivy, v, uploadMarker); !errors.Is(err, ErrUploadRefused) {
		t.Fatalf("policy changed: %v", err)
	}
	if _, err := d.SaveGuest(ctx, ivy, v, "bad\ntoken"); !errors.Is(err, ErrUploadRefused) {
		t.Fatalf("bad token: %v", err)
	}
	if _, err := store.writer.ExecContext(ctx, "CREATE TRIGGER refuse_guest BEFORE UPDATE ON upload_destinations BEGIN SELECT RAISE(ABORT, 'disk error'); END"); err != nil {
		t.Fatal(err)
	}
	if saved, err := d.SaveGuest(ctx, ivy, v, uploadMarker); saved || err == nil || errors.Is(err, ErrUploadRefused) {
		t.Fatalf("save failure: %v", err)
	}
	if _, err := store.writer.ExecContext(ctx, "DROP TRIGGER refuse_guest"); err != nil {
		t.Fatal(err)
	}
	const n = 8
	start := make(chan struct{})
	var winners [n]string
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			token := uploadMarker + strconv.Itoa(i)
			<-start
			won, err := d.SaveGuest(ctx, []string{ivy, ash}[i%2], v, token)
			if err != nil {
				t.Errorf("concurrent save: %v", err)
			}
			if won {
				winners[i] = token
			}
		})
	}
	close(start)
	wg.Wait()
	var winner string
	for _, token := range winners {
		if token != "" {
			if winner != "" {
				t.Fatal("more than one token won")
			}
			winner = token
		}
	}
	if winner == "" {
		t.Fatal("no winning token")
	}
	for _, session := range []string{ivy, ash} {
		grant, err := d.Grant(ctx, session, v, prepared)
		if err != nil || grant.Token != winner || grant.APIKey != "" {
			t.Fatal("winning token unavailable")
		}
	}
	if len(leaked(t, store.path)) != 0 {
		t.Fatal("plaintext guest token")
	}
	reset, changed, err := d.Edit(ctx, ash, v, UploadEdit{APIKey: new("")})
	if err != nil || !changed || reset.Version.Configuration != v.Configuration || reset.Version.Credential == v.Credential {
		t.Fatalf("reset: %v", err)
	}
	refuseUpload(t, d, ivy, v, prepared)
	if err := accounts.RevokeSession(ctx, ash); err != nil {
		t.Fatal(err)
	}
	for _, stale := range []struct {
		session string
		v       UploadVersion
	}{{ivy, v}, {ash, reset.Version}, {ivy, UploadVersion{ID: v.ID, Credential: reset.Version.Credential, Configuration: "old"}}} {
		if _, err := d.SaveGuest(ctx, stale.session, stale.v, uploadMarker); !errors.Is(err, ErrUploadRefused) {
			t.Fatalf("late save: %v", err)
		}
	}
	if grant, err := d.Grant(ctx, ivy, reset.Version, prepared); err != nil || grant.Token != "" {
		t.Fatal("reset guest slot was filled")
	}
}
