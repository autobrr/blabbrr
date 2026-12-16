package history

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

func TestACipherKeyBelongsToARoomByNameAndLeavesWithItsNetwork(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	networks, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	network := networks[0].ID
	chosen := domain.CipherKey{Secret: "between us", Mode: domain.CipherCBC}
	if err := opened.store.SaveCipherKey(ctx, network, "#Lounge", chosen); err != nil {
		t.Fatal(err)
	}
	exchanged := domain.CipherKey{Secret: "from an exchange", Mode: domain.CipherECB, Exchanged: true}
	if err := opened.store.SaveCipherKey(ctx, network, "Zeph[away]", exchanged); err != nil {
		t.Fatal(err)
	}
	keys, err := opened.store.CipherKeys(ctx, network)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[domain.Fold("#lounge")] != chosen || keys[domain.Fold("zeph{away}")] != exchanged {
		t.Fatalf("keys read back as %+v", keys)
	}
	lounge, err := opened.reader.Buffer(ctx, opened.lounge)
	if err != nil || lounge.Cipher != domain.CipherCBC {
		t.Fatalf("the keyed room reads %+v (%v), want its mode", lounge, err)
	}
	help, err := opened.reader.Buffer(ctx, opened.help)
	if err != nil || help.Cipher != "" {
		t.Fatalf("a room without a key reads %+v (%v)", help, err)
	}
	chat, _, err := opened.store.EnsureBuffer(ctx, network, "zeph[away]", domain.BufferQuery, false)
	if err != nil || chat.Cipher != domain.CipherECB {
		t.Fatalf("a chat opened after its key was saved reads %+v (%v), want the key's mode", chat, err)
	}

	replaced := domain.CipherKey{Secret: "a newer one", Mode: domain.CipherECB}
	if err := opened.store.SaveCipherKey(ctx, network, "#lounge", replaced); err != nil {
		t.Fatal(err)
	}
	if err := opened.store.DropCipherKey(ctx, network, "ZEPH[AWAY]"); err != nil {
		t.Fatal(err)
	}
	keys, err = opened.store.CipherKeys(ctx, network)
	if err != nil || len(keys) != 1 || keys[domain.Fold("#lounge")] != replaced {
		t.Fatalf("after replacing one key and dropping the other: %+v (%v)", keys, err)
	}

	if err := opened.store.DeleteNetwork(ctx, network); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := opened.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM cipher_keys`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d keys outlived their network (%v)", left, err)
	}
}

func TestALineRemembersHowItArrivedInAKeyedRoom(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	read, plain, sealed, joined := line(opened.lounge, 1, "zeph", "decrypted fine"), line(opened.lounge, 2, "mara", "sent in the clear"), line(opened.lounge, 3, "olin", "+OK abcdefghijkl"), line(opened.lounge, 4, "mara", "")
	plain.Secrecy, sealed.Secrecy = domain.SecrecyPlain, domain.SecrecySealed
	joined.Kind, joined.Secrecy = domain.KindJoin, domain.SecrecyPlain
	stored := opened.say(t, read, plain, sealed, joined)
	want := []domain.Secrecy{"", domain.SecrecyPlain, domain.SecrecySealed, ""}
	for at, message := range stored {
		if message.Secrecy != want[at] {
			t.Errorf("line %d was stored as %q, want %q", at, message.Secrecy, want[at])
		}
	}
	page, err := opened.reader.Page(ctx, opened.lounge, Latest(), 10)
	if err != nil || len(page.Messages) != len(want) {
		t.Fatalf("read %d lines (%v)", len(page.Messages), err)
	}
	for at, message := range page.Messages {
		if message.Secrecy != want[at] {
			t.Errorf("line %d reads back as %q, want %q", at, message.Secrecy, want[at])
		}
	}
	if err := opened.store.Bookmark(ctx, stored[1].ID, true); err != nil {
		t.Fatal(err)
	}
	kept, err := opened.reader.Message(ctx, stored[1].ID)
	if err != nil || kept.Secrecy != domain.SecrecyPlain || !kept.Bookmarked {
		t.Fatalf("a bookmark should not change how the line arrived, got %+v (%v)", kept, err)
	}
}

func TestBlowfishKeysSavedBeforeTheyWereEncryptedAreEncryptedOnTheNextStart(t *testing.T) {
	ctx := t.Context()
	path := openPlaintextHistory(t)
	db, err := openWriter(dsn(path, "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := fs.ReadFile(migrationFiles, "migrations/029_cipher_keys.sql")
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	column := "script"
	if version == 0 {
		column = "filename"
	}
	if _, err := db.ExecContext(ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO migrations(`+column+`) VALUES('028_cipher_keys.sql');
INSERT INTO cipher_keys(network_id, folded, secret, mode, exchanged) VALUES(1, '#chat', 'disposable-blowfish', 'cbc', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, path, Options{})
	keys, err := store.CipherKeys(ctx, 1)
	if err != nil || keys["#chat"] != (domain.CipherKey{Secret: "disposable-blowfish", Mode: domain.CipherCBC}) {
		t.Fatalf("a key saved before keys were encrypted reads %+v (%v)", keys, err)
	}
	if report := store.Credentials(); len(report.Unreadable) != 0 {
		t.Fatalf("the start reports %q unreadable", report.Unreadable)
	}
	closeStore(t, store)
	if found := leaked(t, path); len(found) != 0 {
		t.Fatalf("after the start the files still hold %q", found)
	}
	store = openStore(t, path, Options{})
	if _, err := store.writer.ExecContext(ctx, `UPDATE cipher_keys SET secret = 'disposable-again'`); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)
	store = openStore(t, path, Options{})
	if keys, err := store.CipherKeys(ctx, 1); err != nil || keys["#chat"].Secret != "disposable-again" {
		t.Fatalf("the only key left in the clear reads %+v (%v)", keys, err)
	}
	closeStore(t, store)
	if found := leaked(t, path); len(found) != 0 {
		t.Fatalf("a key left in the clear next to encrypted credentials stayed readable as %q", found)
	}
}

func TestBlowfishKeysAreEncryptedLikeTheOtherCredentials(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "snug.db")
	store := openStore(t, path, Options{})
	saved, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "Tracker", Address: "irc.tracker.test:6697", Nick: "ivy"})
	if err != nil {
		t.Fatal(err)
	}
	chosen := domain.CipherKey{Secret: "disposable-blowfish", Mode: domain.CipherCBC}
	exchanged := domain.CipherKey{Secret: "disposable-exchanged", Mode: domain.CipherECB, Exchanged: true}
	if err := errors.Join(store.SaveCipherKey(ctx, saved.ID, "#Chat", chosen), store.SaveCipherKey(ctx, saved.ID, "zeph", exchanged)); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)
	if found := leaked(t, path); len(found) != 0 {
		t.Fatalf("the database holds %q in the clear", found)
	}
	before, err := CheckKeys(ctx, path, "")
	if err != nil || len(before.Keys) != 1 || before.Keys[0].Values != 2 || len(before.Unreadable) != 0 {
		t.Fatalf("the check reads %+v (%v), want both Blowfish keys under the one key", before, err)
	}
	rotated, err := RotateKeys(ctx, path, "")
	if err != nil || rotated.Resealed != 2 || rotated.Current == before.Current || len(rotated.Unreadable) != 0 {
		t.Fatalf("the rotation reports %+v (%v), want both Blowfish keys under the new key", rotated, err)
	}
	original, err := os.ReadFile(filepath.Join(filepath.Dir(path), KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	store = openStore(t, path, Options{})
	keys, err := store.CipherKeys(ctx, saved.ID)
	if err != nil || len(keys) != 2 || keys["#chat"] != chosen || keys["zeph"] != exchanged {
		t.Fatalf("after the rotation the keys read %+v (%v)", keys, err)
	}
	closeStore(t, store)

	other := filepath.Join(t.TempDir(), "other.key")
	if _, err := encryption.CreateKeyFile(other); err != nil {
		t.Fatal(err)
	}
	locked := openStore(t, path, Options{KeyFile: other})
	want := []string{"Tracker: the Blowfish key of #chat", "Tracker: the Blowfish key of zeph"}
	if report := locked.Credentials(); !slices.Equal(report.Unreadable, want) {
		t.Fatalf("with another key file the start reports %q unreadable, want %q", report.Unreadable, want)
	}
	keys, err = locked.CipherKeys(ctx, saved.ID)
	lost := domain.CipherKey{Mode: domain.CipherCBC, Unreadable: true}
	if err != nil || len(keys) != 2 || keys["#chat"] != lost || keys["zeph"] != (domain.CipherKey{Mode: domain.CipherECB, Exchanged: true, Unreadable: true}) {
		t.Fatalf("with another key file the keys read %+v (%v), want both named and neither opened", keys, err)
	}
	if err := locked.SaveCipherKey(ctx, saved.ID, "#chat", lost); err == nil {
		t.Fatal("a key that was never read was saved over the one that is stored")
	}
	again := domain.CipherKey{Secret: "disposable-again", Mode: domain.CipherECB}
	if err := locked.SaveCipherKey(ctx, saved.ID, "#chat", again); err != nil {
		t.Fatal(err)
	}
	closeStore(t, locked)

	both := filepath.Join(t.TempDir(), "both.key")
	replacement, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(both, append(replacement, original...), 0o600); err != nil { //nolint:gosec // G703: the test writes a key file in its own temporary folder
		t.Fatal(err)
	}
	restored := openStore(t, path, Options{KeyFile: both})
	keys, err = restored.CipherKeys(ctx, saved.ID)
	if err != nil || len(keys) != 2 || keys["#chat"] != again || keys["zeph"] != exchanged {
		t.Fatalf("with both key files the keys read %+v (%v), want the one saved meanwhile and the one that waited", keys, err)
	}
	if _, err := restored.writer.ExecContext(ctx, `UPDATE cipher_keys SET secret = '' WHERE folded = 'zeph'`); err != nil {
		t.Fatal(err)
	}
	if keys, err := restored.CipherKeys(ctx, saved.ID); err != nil || keys["zeph"] != (domain.CipherKey{Mode: domain.CipherECB, Exchanged: true, Unreadable: true}) {
		t.Fatalf("an empty stored key reads %+v (%v), want it unreadable", keys["zeph"], err)
	}
	closeStore(t, restored)
	if report, err := CheckKeys(ctx, path, both); err != nil || !slices.ContainsFunc(report.Unreadable, func(owner string) bool { return strings.HasSuffix(owner, "the Blowfish key of zeph") }) {
		t.Fatalf("the check with an empty stored key reports %+v (%v), want that key named", report, err)
	}
	restored = openStore(t, path, Options{KeyFile: both})
	if _, err := restored.writer.ExecContext(ctx, `DROP TABLE cipher_keys`); err != nil {
		t.Fatal(err)
	}
	closeStore(t, restored)
	if without, err := CheckKeys(ctx, path, both); err != nil || len(without.Keys) != 0 || len(without.Unreadable) != 0 {
		t.Fatalf("a database from before Blowfish keys checks as %+v (%v)", without, err)
	}
}
