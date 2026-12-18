package history

import (
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/domain"
)

const uploadMarker = disposable + "chibisafe"

var chibi = UploadEndpoint{Service: "chibisafe", UploadBase: "https://send.test", ReadBase: "https://files.test/public/"}
var prepared = PreparedUpload{Size: 100, MediaType: "image/png"}

func uploadAccounts(t *testing.T, store *Store) *auth.Accounts {
	t.Helper()
	policy, err := auth.NewOIDCPolicy("https://id.test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	accounts := auth.New(store, auth.Options{OIDC: policy})
	if err := accounts.ApplyPolicy(t.Context()); err != nil {
		t.Fatal(err)
	}
	return accounts
}

func signInForUpload(t *testing.T, accounts *auth.Accounts, token string) string {
	t.Helper()
	ctx := t.Context()
	id := domain.SignInIdentity{Issuer: "https://id.test", Subject: token}
	_, pass, err := accounts.SignInOIDC(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.StartOIDCSession(ctx, token, pass, id, []byte("session"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return auth.SessionID(token)
}

func uploadFixture(t *testing.T) (*Store, *UploadDestinations, string, string) {
	t.Helper()
	store := openStore(t, filepath.Join(t.TempDir(), "blabbrr.db"), Options{})
	accounts := uploadAccounts(t, store)
	service := store.UploadDestinations(accounts.AllowsSession, UploadPolicy{"chibisafe": {MaxBytes: 100, MediaTypes: []string{"image/PNG"}}})
	return store, service, signInForUpload(t, accounts, "ivy"), signInForUpload(t, accounts, "ash")
}

func TestUploadDestinationSharedAcrossSignIns(t *testing.T) {
	ctx := t.Context()
	store, service, ivy, ash := uploadFixture(t)
	saved, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	list, err := service.List(ctx, ash)
	if err != nil || len(list.Destinations) != 1 || list.Destinations[0] != saved || saved.Credential != domain.SecretSaved || saved.Endpoint != chibi || saved.Name != "Photos" || !saved.Allowed {
		t.Fatalf("shared destination: %+v, %v", list, err)
	}
	data, err := json.Marshal(list)
	if err != nil || strings.Contains(string(data), uploadMarker) || len(leaked(t, store.path)) != 0 {
		t.Fatal("credential in ordinary settings or SQLite")
	}
	grant, err := service.Grant(ctx, ash, saved.Version, prepared)
	if err != nil || grant.APIKey != uploadMarker || grant.Endpoint != chibi {
		t.Fatalf("grant failed: %v", err)
	}
}

func TestUploadDestinationKeysAndRestore(t *testing.T) {
	ctx := t.Context()
	store, service, ivy, _ := uploadFixture(t)
	saved, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)
	path, key := store.path, store.KeyFilePath()
	backup := filepath.Join(t.TempDir(), "blabbrr.db")
	if err := Backup(ctx, path, backup, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(leaked(t, backup)) != 0 {
		t.Fatal("secret in backup")
	}
	before, err := CheckKeys(ctx, backup, key)
	if err != nil || len(before.Keys) != 1 || before.Keys[0].Values != 1 || !before.Keys[0].Held || len(before.Unreadable) != 0 {
		t.Fatalf("backup check: %+v %v", before, err)
	}
	after, err := RotateKeys(ctx, path, key)
	if err != nil || after.Resealed != 1 || len(after.Unreadable) != 0 || before.Current == after.Current || len(leaked(t, path)) != 0 {
		t.Fatalf("rotation: %+v %v", after, err)
	}
	if _, err := Open(ctx, backup); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("backup without key: %v", err)
	}
	for _, db := range []string{backup, path} {
		restored := openStore(t, db, Options{KeyFile: key})
		accounts := uploadAccounts(t, restored)
		restricted := restored.UploadDestinations(accounts.AllowsSession, nil)
		list, err := restricted.List(ctx, ivy)
		if err != nil || len(list.Destinations) != 1 || list.Destinations[0].Allowed || list.Destinations[0].Credential != domain.SecretSaved {
			t.Fatalf("restricted restore: %+v %v", list, err)
		}
		refuseUpload(t, restricted, ivy, saved.Version, prepared)
		allowed := restored.UploadDestinations(accounts.AllowsSession, UploadPolicy{"chibisafe": {}})
		grant, err := allowed.Grant(ctx, ivy, saved.Version, prepared)
		if err != nil || grant.APIKey != uploadMarker {
			t.Fatalf("grant after restore or rotation: %v", err)
		}
		closeStore(t, restored)
	}
}

func refuseUpload(t *testing.T, service *UploadDestinations, session string, v UploadVersion, file PreparedUpload) {
	t.Helper()
	got, err := service.Grant(t.Context(), session, v, file)
	if !errors.Is(err, ErrUploadRefused) || got != (UploadGrant{}) {
		t.Fatalf("expected refusal with empty grant, got error %v", err)
	}
}

func TestUploadDestinationEdits(t *testing.T) {
	ctx := t.Context()
	_, service, ivy, ash := uploadFixture(t)
	saved, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	renamed, _, err := service.Edit(ctx, ash, saved.Version, UploadEdit{Name: new("Images")})
	if err != nil || renamed.Version != saved.Version || renamed.Name != "Images" {
		t.Fatalf("rename: %+v %v", renamed, err)
	}
	grant, err := service.Grant(ctx, ivy, saved.Version, prepared)
	if err != nil || grant.APIKey != uploadMarker {
		t.Fatal("rename lost the credential")
	}
	replaced, _, err := service.Edit(ctx, ivy, saved.Version, UploadEdit{APIKey: new(uploadMarker + "-next")})
	if err != nil || replaced.Version.Configuration != saved.Version.Configuration || replaced.Version.Credential == saved.Version.Credential || replaced.Name != "Images" {
		t.Fatalf("replacement: %+v %v", replaced, err)
	}
	refuseUpload(t, service, ash, saved.Version, prepared)
	grant, err = service.Grant(ctx, ash, replaced.Version, prepared)
	if err != nil || grant.APIKey != uploadMarker+"-next" {
		t.Fatal("replacement unavailable")
	}
	cleared, _, err := service.Edit(ctx, ivy, replaced.Version, UploadEdit{APIKey: new("")})
	if err != nil || cleared.Credential != domain.SecretNone || cleared.Version.Configuration != replaced.Version.Configuration || cleared.Version.Credential == replaced.Version.Credential {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
	refuseUpload(t, service, ash, replaced.Version, prepared)
	refuseUpload(t, service, ash, cleared.Version, prepared)
	if err := service.Remove(ctx, ivy, cleared.Version); err != nil {
		t.Fatal(err)
	}
	again, err := service.Add(ctx, ivy, "Images", chibi, uploadMarker)
	if err != nil || again.Version.ID == saved.Version.ID {
		t.Fatalf("new identity: %v", err)
	}
	refuseUpload(t, service, ash, cleared.Version, prepared)
}

func TestUploadDestinationEndpointInvalidatesSetup(t *testing.T) {
	ctx := t.Context()
	store, _, ivy, ash := uploadFixture(t)
	service := store.UploadDestinations(uploadAccounts(t, store).AllowsSession, UploadPolicy{"chibisafe": {}, "gofile": {}})
	for field, change := range map[string]func(*UploadEndpoint){
		"service":    func(e *UploadEndpoint) { e.Service = "gofile" },
		"upload":     func(e *UploadEndpoint) { e.UploadBase += "/v2" },
		"read":       func(e *UploadEndpoint) { e.ReadBase += "v2" },
		"bucket":     func(e *UploadEndpoint) { e.Bucket = "bucket" },
		"region":     func(e *UploadEndpoint) { e.Region = "eu" },
		"addressing": func(e *UploadEndpoint) { e.Addressing = "path" },
	} {
		t.Run(field, func(t *testing.T) {
			saved, err := service.Add(ctx, ivy, field, chibi, uploadMarker)
			if err != nil {
				t.Fatal(err)
			}
			endpoint := chibi
			change(&endpoint)
			changed, _, err := service.Edit(ctx, ivy, saved.Version, UploadEdit{Endpoint: &endpoint})
			if err != nil || changed.Version.Configuration == saved.Version.Configuration || changed.Version.Credential != saved.Version.Credential || changed.Endpoint != endpoint || changed.Credential != domain.SecretNone {
				t.Fatalf("recipient edit: %+v %v", changed, err)
			}
			refuseUpload(t, service, ash, saved.Version, prepared)
			refuseUpload(t, service, ash, changed.Version, prepared)
			if _, _, err := service.Edit(ctx, ash, saved.Version, UploadEdit{APIKey: new(uploadMarker)}); !errors.Is(err, ErrUploadRefused) {
				t.Fatalf("stale setup: %v", err)
			}
			if field == "service" {
				reset, _, err := service.Edit(ctx, ash, changed.Version, UploadEdit{APIKey: new("")})
				if err != nil || reset.Version.Configuration != changed.Version.Configuration || reset.Version.Credential == changed.Version.Credential {
					t.Fatalf("guest reset: %+v %v", reset, err)
				}
			}
		})
	}
}

func TestUploadDestinationRefusals(t *testing.T) {
	ctx := t.Context()
	store, service, ivy, ash := uploadFixture(t)
	saved, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []PreparedUpload{{Size: 0, MediaType: "image/png"}, {Size: -1, MediaType: "image/png"}, {Size: 101, MediaType: "image/png"}, {Size: 1, MediaType: "image/jpeg"}, {Size: 1, MediaType: "image/*"}, {Size: 1, MediaType: "image/png\r\n"}, {Size: 1, MediaType: ""}, {Size: 1, MediaType: "image/png; a=b"}} {
		refuseUpload(t, service, ivy, saved.Version, file)
	}
	if err := uploadAccounts(t, store).RevokeSession(ctx, ash); err != nil {
		t.Fatal(err)
	}
	refuseUpload(t, service, ash, saved.Version, prepared)
	refuseUpload(t, service, "", saved.Version, prepared)
	for _, base := range []string{"http://send.test", "https://user:pass@send.test", "https://send.test/?token=key", "https://send.test/#fragment"} {
		endpoint := chibi
		endpoint.UploadBase = base
		if _, _, err := service.Edit(ctx, ivy, saved.Version, UploadEdit{Endpoint: &endpoint}); !errors.Is(err, ErrUploadRefused) {
			t.Fatalf("invalid base accepted: %v", err)
		}
	}
	grant, err := service.Grant(ctx, ivy, saved.Version, prepared)
	if err != nil || grant.APIKey != uploadMarker {
		t.Fatal("valid session and file were refused")
	}
	excluded := store.UploadDestinations(uploadAccounts(t, store).AllowsSession, UploadPolicy{"gofile": {}})
	if _, err := excluded.Add(ctx, ivy, "More", chibi, uploadMarker); !errors.Is(err, ErrUploadRefused) {
		t.Fatal("added an excluded destination")
	}
	if _, _, err := excluded.Edit(ctx, ivy, saved.Version, UploadEdit{Name: new("Other")}); !errors.Is(err, ErrUploadRefused) {
		t.Fatal("edited an excluded destination")
	}
	if err := excluded.Remove(ctx, ivy, saved.Version); err != nil {
		t.Fatal(err)
	}
	refuseUpload(t, service, ivy, saved.Version, prepared)
}

func TestUploadDestinationConcurrentInvalidation(t *testing.T) {
	ctx := t.Context()
	_, service, ivy, ash := uploadFixture(t)
	saved, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	other, err := service.Add(ctx, ash, "Other", chibi, uploadMarker+"-other")
	if err != nil {
		t.Fatal(err)
	}
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	var results [16]error
	ready.Add(len(results))
	for i := range results {
		done.Go(func() {
			ready.Done()
			<-start
			if i%2 == 0 {
				endpoint := chibi
				endpoint.ReadBase += "new"
				_, _, results[i] = service.Edit(ctx, ivy, saved.Version, UploadEdit{Endpoint: &endpoint})
			} else {
				_, _, results[i] = service.Edit(ctx, ash, saved.Version, UploadEdit{APIKey: new(uploadMarker + "-replacement")})
			}
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	wins := 0
	for _, err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrUploadRefused) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d edits won", wins)
	}
	refuseUpload(t, service, ivy, saved.Version, prepared)
	list, err := service.List(ctx, ash)
	if err != nil || len(list.Destinations) != 2 || list.Destinations[1] != other {
		t.Fatalf("unrelated edits: %+v %v", list, err)
	}
	if list.Destinations[0].Endpoint != chibi {
		refuseUpload(t, service, ivy, list.Destinations[0].Version, prepared)
	} else if g, err := service.Grant(ctx, ivy, list.Destinations[0].Version, prepared); err != nil || g.APIKey != uploadMarker+"-replacement" {
		t.Fatal("lost the replacement")
	}
}

func TestUploadDestinationRejectsMovedCiphertext(t *testing.T) {
	ctx := t.Context()
	store, service, ivy, _ := uploadFixture(t)
	first, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Add(ctx, ivy, "Other", chibi, uploadMarker+"-other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, "UPDATE upload_destinations SET api_key=(SELECT api_key FROM upload_destinations WHERE id=?) WHERE id=?", first.Version.ID, second.Version.ID); err != nil {
		t.Fatal(err)
	}
	refuseUpload(t, service, ivy, second.Version, prepared)
	if _, err := store.writer.ExecContext(ctx, "UPDATE upload_destinations SET endpoint=replace(endpoint,'send.test','other.test') WHERE id=?", first.Version.ID); err != nil {
		t.Fatal(err)
	}
	refuseUpload(t, service, ivy, first.Version, prepared)
}

func TestUploadDestinationUpgradeFromBackupWithoutDestinations(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "blabbrr.db")
	store := openStore(t, path, Options{})
	if _, err := store.KeepPushKeys(ctx, domain.PushKeys{Public: "public", Private: disposable + "signing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, "DROP TABLE upload_destinations; DROP TABLE upload_default; DELETE FROM migrations WHERE script='034_upload_destinations.sql'"); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)
	if report, err := CheckKeys(ctx, path, ""); err != nil || len(report.Keys) != 1 || len(report.Unreadable) != 0 {
		t.Fatalf("pre-upgrade check: %+v %v", report, err)
	}
	if report, err := RotateKeys(ctx, path, ""); err != nil || report.Resealed != 1 {
		t.Fatalf("pre-upgrade rotation: %+v %v", report, err)
	}
	upgraded := openStore(t, path, Options{})
	accounts := uploadAccounts(t, upgraded)
	service := upgraded.UploadDestinations(accounts.AllowsSession, UploadPolicy{"chibisafe": {}})
	if _, err := service.Add(ctx, signInForUpload(t, accounts, "ivy"), "Photos", chibi, uploadMarker); err != nil {
		t.Fatal(err)
	}
}

func TestUploadDestinationDefaultKeepsBothVersions(t *testing.T) {
	ctx := t.Context()
	_, service, ivy, ash := uploadFixture(t)
	first, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Add(ctx, ivy, "Screenshots", chibi, uploadMarker+"-other")
	if err != nil {
		t.Fatal(err)
	}
	for _, dest := range []UploadDestination{first, second} {
		if err := service.SetDefault(ctx, ivy, dest.Version); err != nil {
			t.Fatal(err)
		}
		list, err := service.List(ctx, ash)
		if err != nil || list.Default != dest.Version.ID || len(list.Destinations) != 2 || list.Destinations[0] != first || list.Destinations[1] != second {
			t.Fatalf("shared default: %+v %v", list, err)
		}
		grant, err := service.Grant(ctx, ash, first.Version, prepared)
		if err != nil || grant.APIKey != uploadMarker {
			t.Fatal("default change invalidated or redirected prepared upload")
		}
	}
}

func TestDamagedUploadEndpointRemainsRemovable(t *testing.T) {
	ctx := t.Context()
	store, service, ivy, _ := uploadFixture(t)
	saved, err := service.Add(ctx, ivy, "Photos", chibi, uploadMarker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, "UPDATE upload_destinations SET endpoint='[]' WHERE id=?", saved.Version.ID); err != nil {
		t.Fatal(err)
	}
	list, err := service.List(ctx, ivy)
	if err != nil || len(list.Destinations) != 1 || list.Destinations[0].Allowed {
		t.Fatalf("unavailable destination missing from snapshot: %v", err)
	}
	refuseUpload(t, service, ivy, saved.Version, prepared)
	if err := service.Remove(ctx, ivy, saved.Version); err != nil {
		t.Fatal(err)
	}
}

func TestS3VirtualHostAndEncryptedSessionCredentials(t *testing.T) {
	ctx := t.Context()
	store, _, ivy, ash := uploadFixture(t)
	service := store.UploadDestinations(uploadAccounts(t, store).AllowsSession, SupportedUploads())
	endpoint := UploadEndpoint{Service: "s3", UploadBase: "https://objects.test:8443/", ReadBase: "https://files.test/photos/", Bucket: "travel", Region: "eu-west-1", Addressing: "virtual"}
	credentials, err := json.Marshal(S3Credentials{ID: disposable + "id", Secret: disposable + "secret", Token: disposable + "token"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bucket := range []string{"../bad", "a.b", "bad/name", "a?b", "user@host", "UPPER", ""} {
		invalid := endpoint
		invalid.Bucket = bucket
		if _, err := service.Add(ctx, ivy, "Photos", invalid, string(credentials)); !errors.Is(err, ErrUploadRefused) {
			t.Fatal("accepted invalid virtual host")
		}
	}
	saved, err := service.Add(ctx, ivy, "Photos", endpoint, string(credentials))
	if err != nil {
		t.Fatal(err)
	}
	if len(leaked(t, store.path)) != 0 {
		t.Fatal("bucket credential stored in plaintext")
	}
	file := PreparedUpload{Name: "map.png", MediaType: "image/png", Size: 5 << 30}
	grant, err := service.Grant(ctx, ash, saved.Version, file)
	if err != nil || grant.S3 == nil || grant.S3.Token != disposable+"token" || grant.APIKey != "" || grant.Token != "" {
		t.Fatal("wrong S3 credential")
	}
	if data, err := json.Marshal(grant); err != nil || strings.Contains(string(data), disposable) {
		t.Fatal("serialized bucket keys")
	}
	file.Size++
	refuseUpload(t, service, ash, saved.Version, file)
	unreadable, err := service.Add(ctx, ivy, "Older format", endpoint, `{"Unknown":true}`)
	if err != nil || unreadable.Credential != domain.SecretUnreadable {
		t.Fatal("malformed bucket credentials shown as usable")
	}
	refuseUpload(t, service, ash, unreadable.Version, prepared)
}
