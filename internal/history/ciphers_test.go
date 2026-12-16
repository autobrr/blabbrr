package history

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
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
