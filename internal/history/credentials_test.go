package history

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

// Every credential of the fixtures carries this mark, so a search of the raw
// files finds any one that is stored in the clear.
const disposable = "disposable-"

var grantVerifier = [32]byte{1, 2, 3}

// openPlaintextHistory builds a database as the last version without
// encryption left it: credentials in the clear, an autobrr grant and a push
// identity with one device.
func openPlaintextHistory(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "snug.db")
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE migrations(filename TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := registerFunctions(); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	for _, file := range names {
		if file > "migrations/027_event_logging.sql" {
			break
		}
		if err := applyMigration(ctx, db, file); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO account(id,username,password_hash,stamp) VALUES(1,'ivy','hash','stamp');
INSERT INTO networks(id,name,config,position) VALUES
 (1,'Tracker','{"config":{"name":"Tracker","address":"irc.tracker.test:6697","tls":true,"nick":"ivy","account":"ivy","channels":[{"name":"#chat"},{"name":"#announce","muted":true}]},
   "secrets":{"ServerPassword":"disposable-server","AccountPassword":"disposable-account","InviteCommands":["Gate enter #chat ivy disposable-key","Gate  enter #announce ivy disposable-key"],"OnceCommands":["Link IDENTIFY ivy disposable-once"],"ChannelKeys":{"#chat":"disposable-channel"}}}',1),
 (2,'Plain','{"config":{"name":"Plain","address":"irc.plain.test:6667","tls":false,"nick":"ivy","channels":[]},"secrets":{"ServerPassword":"","AccountPassword":"","InviteCommands":null,"OnceCommands":null,"ChannelKeys":{}}}',2);
INSERT INTO autobrr_grants(network_id,verifier,channels) VALUES(1,?,'["#announce"]');
INSERT INTO push_keys(id,private,public) VALUES(1,'disposable-signing','public-identity');
INSERT INTO push_devices(endpoint,p256dh,auth,added) VALUES('https://push.example.invalid/1','device-key','disposable-auth',1);`, grantVerifier[:]); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func openStore(t *testing.T, path string, options Options) *Store {
	t.Helper()
	store, err := OpenWith(t.Context(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(t.Context())) })
	return store
}

func closeStore(t *testing.T, store *Store) {
	t.Helper()
	if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
}

func network(t *testing.T, store *Store, name string) domain.Network {
	t.Helper()
	networks, err := store.Networks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(networks, func(each domain.Network) bool { return each.Config.Name == name })
	if at < 0 {
		t.Fatalf("no network %q among %d", name, len(networks))
	}
	return networks[at]
}

// leaked names the database files that hold a fixture credential in the clear.
func leaked(t *testing.T, path string) []string {
	t.Helper()
	var found []string
	for _, file := range []string{path, path + "-wal"} {
		data, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if at := bytes.Index(data, []byte(disposable)); at >= 0 {
			found = append(found, filepath.Base(file)+": "+string(data[at:min(at+28, len(data))]))
		}
	}
	return found
}

func checkTracker(t *testing.T, store *Store) {
	t.Helper()
	ctx := t.Context()
	tracker := network(t, store, "Tracker").Config
	secrets := tracker.Secrets
	if secrets.ServerPassword != "disposable-server" || secrets.AccountPassword != "disposable-account" || secrets.ChannelKeys["#chat"] != "disposable-channel" || len(secrets.Unreadable) != 0 {
		t.Fatalf("the upgraded network signs in with %+v, want the credentials it was saved with", secrets)
	}
	invites, problems := tracker.InviteLines(false)
	if want := []string{"Gate enter #chat ivy disposable-key", "Gate  enter #announce ivy disposable-key"}; !slices.Equal(invites, want) || len(problems) != 0 {
		t.Fatalf("the upgraded network sends %q (%v), want %q in that order", invites, problems, want)
	}
	if once, _ := tracker.InviteLines(true); !slices.Equal(once, []string{"Link IDENTIFY ivy disposable-once"}) {
		t.Fatalf("the upgraded network sends %q once, want the link command", once)
	}
	for _, invite := range tracker.Invites {
		if invite.Template != "" {
			t.Fatalf("an old command became the template %q, want all of it kept secret", invite.Template)
		}
	}
	if plain := network(t, store, "Plain").Config; len(plain.Secrets.Fields()) != 0 || len(plain.Invites) != 0 {
		t.Fatalf("a network without credentials gained %+v", plain)
	}
	if active, err := store.AutobrrActive(ctx, grantVerifier); err != nil || !active {
		t.Fatalf("the autobrr grant is active %v (%v) after the upgrade, want it kept", active, err)
	}
	keys, err := store.KeepPushKeys(ctx, domain.PushKeys{Private: "another", Public: "another"})
	if err != nil || keys.Private != "disposable-signing" || keys.Public != "public-identity" {
		t.Fatalf("the push identity is %+v (%v), want the one from before the upgrade", keys, err)
	}
	devices, err := store.PushDevices(ctx)
	if err != nil || len(devices) != 1 || devices[0] != (domain.PushDevice{Endpoint: "https://push.example.invalid/1", P256dh: "device-key", Auth: "disposable-auth"}) {
		t.Fatalf("the push devices are %+v (%v), want the registered one", devices, err)
	}
}

func BenchmarkLegacyInviteConversion(b *testing.B) {
	for _, size := range []int{256, 1024, 4096} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			l := legacySecrets{InviteCommands: make([]string, size)}
			for i := range l.InviteCommands {
				l.InviteCommands[i] = "Gate join disposable"
			}
			b.ReportAllocs()
			for b.Loop() {
				var config domain.NetworkConfig
				l.into(&config)
				if len(config.Invites) != size || len(config.Secrets.Commands) != size {
					b.Fatal("not all commands were converted")
				}
			}
		})
	}
}

func TestAnUpgradeEncryptsSavedCredentialsAndKeepsThemWorking(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	if len(leaked(t, path)) == 0 {
		t.Fatal("the fixture holds no readable credential, so it proves nothing")
	}
	store := openStore(t, path, Options{})
	checkTracker(t, store)
	if found := leaked(t, path); len(found) != 0 {
		t.Fatalf("after the upgrade the files still hold %q", found)
	}
	key := filepath.Join(filepath.Dir(path), KeyFileName)
	if store.KeyFilePath() != key {
		t.Fatalf("the store reads its keys from %s, want %s", store.KeyFilePath(), key)
	}
	closeStore(t, store)

	backup := filepath.Join(t.TempDir(), "snug.db")
	if err := Backup(ctx, path, backup, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if found := leaked(t, backup); len(found) != 0 {
		t.Fatalf("a backup after the upgrade holds %q", found)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(backup), KeyFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the backup folder has a key file (%v), want the key kept out of the copy", err)
	}
	checkTracker(t, openStore(t, backup, Options{KeyFile: key}))
	checkTracker(t, openStore(t, path, Options{}))
}

func TestBackupAfterUpgradeOmitsOldPagesEvenWithoutLiveCredentials(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA secure_delete=OFF;
		UPDATE networks SET config=json_set(config,'$.secrets.AccountPassword',?) WHERE id=2;
		DELETE FROM networks; DELETE FROM push_devices; DELETE FROM push_keys`, strings.Repeat("disposable-retired", 2400)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if len(leaked(t, path)) == 0 {
		t.Fatal("the legacy fixture has no deleted data")
	}
	store := openStore(t, path, Options{})
	key := store.KeyFilePath()
	closeStore(t, store)
	backup := filepath.Join(t.TempDir(), "blabbrr.db")
	if err := Backup(ctx, path, backup, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(leaked(t, backup)) > 0 {
		t.Fatal("post-upgrade backup retained deleted data")
	}
	restored := openStore(t, backup, Options{KeyFile: key})
	if networks, err := restored.Networks(ctx); err != nil || len(networks) != 0 {
		t.Fatalf("restored %d networks after deleting all of them: %v", len(networks), err)
	}
}

func TestRotateKeysRefusesToSplitASharedSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires extra privileges on Windows")
	}
	ctx := t.Context()
	path := openPlaintextHistory(t)
	owner := openStore(t, path, Options{})
	key := owner.KeyFilePath()
	closeStore(t, owner)
	alias := filepath.Join(t.TempDir(), "mounted.key")
	if err := os.Symlink(key, alias); err != nil {
		t.Fatal(err)
	}
	mounted := openStore(t, path, Options{KeyFile: alias})
	checkTracker(t, mounted)
	closeStore(t, mounted)
	if _, err := RotateKeys(ctx, path, alias); err == nil {
		t.Fatal("rotation replaced a link instead of refusing the ambiguous path")
	}
	if target, err := os.Readlink(alias); err != nil || target != key {
		t.Fatalf("key link changed: %v", err)
	}
	checkTracker(t, openStore(t, path, Options{}))
}

func TestCredentialUpgradeWaitsForTheOldServerToClose(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("previous format %d: %v", version, err)
	}
	store, err := Open(ctx, path)
	if store != nil {
		closeStore(t, store)
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("opening with an earlier writer still active returned %v", err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("the running server now sees format %d: %v", version, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	checkTracker(t, openStore(t, path, Options{}))
}

func TestMissingKeyMountDoesNotUpgradePlaintextHistory(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	missing := filepath.Join(t.TempDir(), "not-mounted.key")
	store, err := OpenWith(ctx, path, Options{KeyFile: missing})
	if store != nil {
		closeStore(t, store)
	}
	if !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("missing mount returned %v", err)
	}
	db, err := openReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("the failed startup changed the format to %d: %v", version, err)
	}
}

func TestCredentialUpgradeWaitsForPreviousJournalReaders(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	reader, err := openReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tx, err := reader.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM networks").Scan(&count); err != nil || count != 2 {
		t.Fatalf("before upgrade, found %d networks: %v", count, err)
	}
	store, err := Open(ctx, path)
	if store != nil {
		closeStore(t, store)
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("the old copy is still readable through a snapshot, upgrade returned %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM networks WHERE json_type(config,'$.secrets') IS NOT NULL`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("resume rewrote credentials before acquiring exclusive access, %d old rows remain: %v", count, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := openStore(t, path, Options{})
	checkTracker(t, restarted)
	if files := leaked(t, path); len(files) != 0 {
		t.Fatalf("after restarting, fixture values remain in %v", files)
	}
}

func TestCredentialUpgradeCannotBeBypassedByOfflineCopies(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewImport(ctx, path, testArchive(), archiveRows(1), ImportOptions{}); err == nil || !strings.Contains(err.Error(), "encrypt") {
		t.Errorf("archive import with an unfinished upgrade returned %v", err)
	}
	dest := filepath.Join(t.TempDir(), "compact.db")
	if _, err := CompactCopy(ctx, path, dest, func() error { return nil }, CompactOptions{All: true, Days: 7}); err == nil || !strings.Contains(err.Error(), "encrypt") {
		t.Errorf("compact with an unfinished upgrade returned %v", err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(ctx, path, backup, func() error { return nil }); err != nil {
		t.Fatalf("an owner must be able to back up the original before upgrading: %v", err)
	}
	store := openStore(t, backup, Options{})
	checkTracker(t, store)
	if len(leaked(t, path)) == 0 || len(leaked(t, backup)) != 0 {
		t.Fatal("only the restored copy should have been upgraded")
	}
}

func TestAnInterruptedUpgradeStartsOver(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER interrupt BEFORE UPDATE ON push_devices BEGIN SELECT RAISE(ABORT, 'power cut'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err := Open(ctx, path); err == nil {
		closeStore(t, store)
		t.Fatal("the upgrade finished through the failure")
	}
	db, err = openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	var plain int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM networks WHERE json_extract(config, '$.secrets.AccountPassword') = 'disposable-account'`).Scan(&plain); err != nil || plain != 1 {
		t.Fatalf("after the failed upgrade %d networks keep their old form (%v), want the half-done work undone", plain, err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER interrupt`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, path, Options{})
	checkTracker(t, store)
	if found := leaked(t, path); len(found) != 0 {
		t.Fatalf("after the second start the files still hold %q", found)
	}
}

func TestAFreshDatabaseNeverHoldsReadableCredentials(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "snug.db")
	store := openStore(t, path, Options{})
	config := domain.NetworkConfig{Name: "Tracker", Address: "irc.tracker.test:6697", Nick: "ivy", Account: "ivy", Channels: []domain.ChannelConfig{{Name: "#chat"}},
		Secrets: domain.NetworkSecrets{ServerPassword: "disposable-server", AccountPassword: "disposable-account", ChannelKeys: map[string]string{"#chat": "disposable-channel"},
			InviteSecrets: map[string]string{"irc_key": "disposable-key"}}}
	config.AddInvite("Gate enter #chat ivy ${secret:irc_key}", false)
	config.AddInvite("Gate enter #announce ivy ${secret:irc_key}", false)
	config.AddInvite("Odd disposable-whole", false)
	saved, err := store.SaveNetwork(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	other := config
	other.Name, other.Secrets.InviteSecrets = "Other", map[string]string{"irc_key": "disposable-other"}
	if _, err := store.SaveNetwork(ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err := store.KeepPushKeys(ctx, domain.PushKeys{Private: "disposable-signing", Public: "public"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePushDevice(ctx, domain.PushDevice{Endpoint: "https://push.example.invalid/1", P256dh: "device-key", Auth: "disposable-auth"}, 1, 3); err != nil {
		t.Fatal(err)
	}
	saved.Config.Nick = "renamed"
	if err := store.UpdateNetwork(ctx, saved, ""); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)
	if found := leaked(t, path); len(found) != 0 {
		t.Fatalf("a new database holds %q in the clear", found)
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(path), KeyFileName))
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("expected a regular key file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("key file mode %v allows access beyond its owner", info.Mode().Perm())
	}

	reopened := openStore(t, path, Options{})
	tracker := network(t, reopened, "Tracker").Config
	want := []string{"Gate enter #chat ivy disposable-key", "Gate enter #announce ivy disposable-key", "Odd disposable-whole"}
	if lines, problems := tracker.InviteLines(false); !slices.Equal(lines, want) || len(problems) != 0 || tracker.Nick != "renamed" {
		t.Fatalf("the saved network sends %q (%v), want %q", lines, problems, want)
	}
	if tracker.Invites[0].Template != "Gate enter #chat ivy ${secret:irc_key}" || tracker.Invites[2].Template != "" || !tracker.Secrets.Equal(config.Secrets) {
		t.Fatalf("the saved network reads %+v, want its templates and every credential back", tracker)
	}
	if lines, _ := network(t, reopened, "Other").Config.InviteLines(false); lines[0] != "Gate enter #chat ivy disposable-other" {
		t.Fatalf("the second network sends %q, want its own value of the same name", lines)
	}
}

func TestALostKeyIsNeverReplacedAndAWrongKeyLosesNothing(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	closeStore(t, openStore(t, path, Options{}))
	key := filepath.Join(filepath.Dir(path), KeyFileName)
	away := filepath.Join(t.TempDir(), "kept.key")
	if err := os.Rename(key, away); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, path); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("opening without the key gave %v, want a refusal that names the missing key", err)
	}
	if _, err := os.Stat(key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a new key took the place of the lost one (%v)", err)
	}
	named := filepath.Join(t.TempDir(), "mounted.key")
	fresh := filepath.Join(t.TempDir(), "snug.db")
	if _, err := OpenWith(ctx, fresh, Options{KeyFile: named}); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("a new database with a named key file that is not there gave %v, want a refusal", err)
	}
	if _, err := os.Stat(named); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("blabbrr created the named key file (%v)", err)
	}

	if _, err := encryption.CreateKeyFile(named); err != nil {
		t.Fatal(err)
	}
	locked := openStore(t, path, Options{KeyFile: named})
	if report := locked.Credentials(); len(report.Missing()) != 1 || len(report.Unreadable) == 0 || report.Resealed != 0 {
		t.Fatalf("with the wrong key the start reports %+v, want the missing key named and nothing re-encrypted", report)
	}
	tracker := network(t, locked, "Tracker")
	want := []domain.SecretField{domain.SecretAccountPassword, domain.ChannelKeyField("#chat"), domain.CommandField("c1"), domain.CommandField("c2"), domain.CommandField("c3"), domain.SecretServerPassword}
	if !slices.Equal(tracker.Config.Secrets.Unreadable, want) || len(tracker.Config.Secrets.Fields()) != 0 {
		t.Fatalf("with the wrong key the network reports %v unreadable and %d values, want every saved field named and none opened", tracker.Config.Secrets.Unreadable, len(tracker.Config.Secrets.Fields()))
	}
	if lines, problems := tracker.Config.InviteLines(false); len(lines) != 0 || len(problems) != 2 || !strings.Contains(problems[0], "Invite command 1") {
		t.Fatalf("with the wrong key the network sends %q and reports %q, want nothing sent and both commands named", lines, problems)
	}
	if _, err := locked.KeepPushKeys(ctx, domain.PushKeys{Private: "replacement", Public: "replacement"}); !errors.Is(err, domain.ErrSecretUnreadable) {
		t.Fatalf("the push identity with the wrong key gave %v, want it reported unreadable and not replaced", err)
	}
	tracker.Config.Nick = "renamed"
	tracker.Config.Secrets.Replace(domain.SecretServerPassword, "disposable-replaced")
	warning, ok := errors.AsType[*AutobrrRevocationError](locked.UpdateNetwork(ctx, tracker, ""))
	if !ok {
		t.Fatal("expected a warning before replacing the unreadable server password")
	}
	if err := locked.UpdateNetwork(ctx, tracker, warning.Revision); err != nil {
		t.Fatal(err)
	}
	if active, err := locked.AutobrrActive(ctx, grantVerifier); err != nil || active {
		t.Fatalf("the grant is active %v (%v) after the server password was replaced, want it revoked", active, err)
	}
	closeStore(t, locked)

	both := filepath.Join(t.TempDir(), "both.key")
	original, err := os.ReadFile(away)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := os.ReadFile(named)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(both, append(original, replacement...), 0o600); err != nil { //nolint:gosec // G703: the test writes a key file in its own temporary folder
		t.Fatal(err)
	}
	restored := network(t, openStore(t, path, Options{KeyFile: both}), "Tracker").Config
	if restored.Nick != "renamed" || restored.Secrets.ServerPassword != "disposable-replaced" || restored.Secrets.AccountPassword != "disposable-account" ||
		restored.Secrets.ChannelKeys["#chat"] != "disposable-channel" || len(restored.Secrets.Unreadable) != 0 {
		t.Fatalf("with the key back the network reads %+v, want the edit made meanwhile and every other credential intact", restored)
	}
	if lines, _ := restored.InviteLines(false); len(lines) != 2 {
		t.Fatalf("with the key back the network sends %q, want both invite commands", lines)
	}
}

func TestRotatingKeysKeepsGrantsPushAndOlderBackups(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	closeStore(t, openStore(t, path, Options{}))
	key := filepath.Join(filepath.Dir(path), KeyFileName)
	before, err := CheckKeys(ctx, path, "")
	if err != nil || len(before.Keys) != 1 || before.Keys[0].Key != before.Current || len(before.Unreadable) != 0 {
		t.Fatalf("before the rotation the check reads %+v (%v), want one key that opens everything", before, err)
	}
	old := filepath.Join(t.TempDir(), "snug.db")
	if err := Backup(ctx, path, old, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	oldKey, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}

	rotated, err := RotateKeys(ctx, path, "")
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Current == before.Current || rotated.Resealed != before.Keys[0].Values || len(rotated.Keys) != 1 || rotated.Keys[0].Key != rotated.Current ||
		len(rotated.Unreadable) != 0 || !slices.Equal(rotated.Unused, []string{before.Current}) {
		t.Fatalf("the rotation reports %+v, want every one of the %d values under the new key", rotated, before.Keys[0].Values)
	}
	store := openStore(t, path, Options{})
	checkTracker(t, store)
	tracker := network(t, store, "Tracker")
	tracker.Config.Website = "tracker.test"
	if err := store.UpdateNetwork(ctx, tracker, ""); err != nil {
		t.Fatal(err)
	}
	if active, err := store.AutobrrActive(ctx, grantVerifier); err != nil || !active {
		t.Fatalf("the grant is active %v (%v) after a rotation and an unrelated edit, want it kept", active, err)
	}
	tracker.Config.Secrets.AccountPassword = "disposable-changed"
	if err := store.UpdateNetwork(ctx, tracker, ""); err != nil {
		t.Fatal(err)
	}
	if active, err := store.AutobrrActive(ctx, grantVerifier); err != nil || !active {
		t.Fatalf("the grant is active %v (%v) after the account password changed, want it kept", active, err)
	}
	closeStore(t, store)

	if report, err := CheckKeys(ctx, old, key); err != nil || len(report.Unreadable) != 0 || len(report.Keys) != 1 || report.Keys[0].Key != before.Current || !report.Keys[0].Held {
		t.Fatalf("the backup from before the rotation checks as %+v (%v), want the rotated key file to open it with the earlier key", report, err)
	}
	current, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	alone := filepath.Join(t.TempDir(), "new-only.key")
	earlier := strings.Fields(string(oldKey))
	if err := os.WriteFile(alone, bytes.ReplaceAll(current, []byte(earlier[len(earlier)-1]+"\n"), nil), 0o600); err != nil { //nolint:gosec // G703: the test writes a key file in its own temporary folder
		t.Fatal(err)
	}
	report, err := CheckKeys(ctx, old, alone)
	if err != nil || len(report.Unreadable) != before.Keys[0].Values || len(report.Keys) != 1 || report.Keys[0].Held {
		t.Fatalf("without the earlier key the check of the backup reads %+v (%v), want every value unreadable and the missing key named", report, err)
	}
	if report, err := CheckKeys(ctx, path, alone); err != nil || len(report.Unreadable) != 0 {
		t.Fatalf("the rotated database with only the new key checks as %+v (%v), want everything readable", report, err)
	}

	restored := openStore(t, old, Options{KeyFile: key})
	if report := restored.Credentials(); report.Resealed != before.Keys[0].Values || len(report.Unreadable) != 0 {
		t.Fatalf("starting the backup with the rotated key file reports %+v, want every value moved to the new key", report)
	}
	checkTracker(t, restored)
	if active, err := restored.AutobrrActive(ctx, grantVerifier); err != nil || !active {
		t.Fatalf("the grant is active %v (%v) after the start re-encrypted the backup, want it kept", active, err)
	}
	closeStore(t, restored)
	if report, err := CheckKeys(ctx, old, alone); err != nil || len(report.Unreadable) != 0 {
		t.Fatalf("after that start the backup with only the new key checks as %+v (%v), want everything readable", report, err)
	}
}

func TestOnConnectSecretsSurviveAnUnreadableKeyUntilReplacedOrRemoved(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	store := openStore(t, path, Options{})
	config := domain.NetworkConfig{Name: "Test", Address: "127.0.0.1:6667", Nick: "test",
		OnConnect: domain.ConnectPlan{SaveOperator: true, Enabled: true, Rows: []domain.ConnectRow{
			{ID: "a", Template: "/oper alex ${secret:oper_password}"}, {ID: "b"}, {ID: "c", Template: "/msg Gate ${secret:key}"},
		}},
		Secrets: domain.NetworkSecrets{Connect: map[string]string{"oper_password": "disposable-operator", "row/b": "/msg Gate disposable-hidden", "key": "disposable-bot"}},
	}
	if _, err := store.SaveNetwork(ctx, config); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)
	if len(leaked(t, path)) != 0 {
		t.Fatal("plaintext On connect credentials in SQLite")
	}
	wrong := filepath.Join(t.TempDir(), "unrelated.key")
	if _, err := encryption.CreateKeyFile(wrong); err != nil {
		t.Fatal(err)
	}
	locked := openStore(t, path, Options{KeyFile: wrong})
	saved := network(t, locked, "Test")
	for name := range config.Secrets.Connect {
		if saved.Config.Secrets.State(domain.ConnectField(name)) != domain.SecretUnreadable {
			t.Fatal("missing unreadable state")
		}
	}
	saved.Config.Secrets.Replace(domain.ConnectField("oper_password"), "")
	saved.Config.Secrets.Replace(domain.ConnectField("key"), "disposable-replaced")
	saved.Config.OnConnect.Enabled = false
	saved.Config.OnConnect.SaveOperator = false
	if err := locked.UpdateNetwork(ctx, saved, ""); err != nil {
		t.Fatal(err)
	}
	closeStore(t, locked)
	reopened := openStore(t, path, Options{KeyFile: wrong})
	secrets := network(t, reopened, "Test").Config.Secrets
	if secrets.Connect["key"] != "disposable-replaced" || secrets.State(domain.ConnectField("oper_password")) != domain.SecretNone || secrets.State(domain.ConnectField("row/b")) != domain.SecretUnreadable {
		t.Fatal("the edit replaced the wrong credential")
	}
	closeStore(t, reopened)
	restored := openStore(t, path, Options{})
	if network(t, restored, "Test").Config.Secrets.Connect["row/b"] != config.Secrets.Connect["row/b"] {
		t.Fatal("an unrelated edit lost an unreadable saved command")
	}
}
