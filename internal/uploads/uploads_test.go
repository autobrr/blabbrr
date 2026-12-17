package uploads

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func open(t *testing.T, limit int64) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "uploads")
	store, err := Open(dir, limit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, dir
}

func kept(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestASavedFileComesBackUnderItsLink(t *testing.T) {
	store, dir := open(t, 1<<20)
	saved, err := store.Save(`C:\Users\silt\Skjermbilde 2026 (1).PNG`, strings.NewReader(png+"rest"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != "Skjermbilde-2026-1-.PNG" || saved.Size != int64(len(png)+4) || !validToken(saved.Token) {
		t.Fatalf("saved %+v, want the cleaned name, the size and a token", saved)
	}
	file, err := store.Open(saved.Token, saved.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil || string(body) != png+"rest" || file.Type != "image/png" || !file.Inline || file.Modified.IsZero() {
		t.Fatalf("read %q as %s (inline %t, %v), want the bytes back as a picture", body, file.Type, file.Inline, err)
	}
	other, err := store.Save("Skjermbilde 2026 (1).PNG", strings.NewReader(png), nil)
	if err != nil || other.Token == saved.Token {
		t.Fatalf("a second file with the same name got %+v (%v), want its own link", other, err)
	}
	if names := kept(t, dir); len(names) != 2 {
		t.Fatalf("the folder holds %v, want the two uploads and nothing else", names)
	}
}

func TestAFileThatIsNotThereIsNotFound(t *testing.T) {
	store, dir := open(t, 1<<20)
	saved, err := store.Save("note.txt", strings.NewReader("hello"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "secret.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, saved.Token, "folder.txt"), 0o700); err != nil {
		t.Fatal(err)
	}
	strays := []string{"abc", strings.Repeat("b", 17), "ABCDEFGHIJKLMNOP", "0189018901890189", "tmp-abcdefghijkl", "abcdefgh.ijklmno"}
	for _, stray := range strays {
		if err := os.Mkdir(filepath.Join(dir, stray), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, stray, "note.txt"), []byte("stray"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	checks := []struct{ token, name string }{
		{saved.Token, "other.txt"},
		{saved.Token, ""},
		{saved.Token, "folder.txt"},
		{saved.Token, "../" + saved.Token + "/note.txt"},
		{saved.Token, "note.txt/"},
		{saved.Token, "Note.txt "},
		{"..", "secret.txt"},
		{"", "note.txt"},
		{strings.ToUpper(saved.Token), "note.txt"},
		{saved.Token[:15], "note.txt"},
		{saved.Token + "a", "note.txt"},
		{"tmp-" + saved.Token[4:], "note.txt"},
		{strings.Repeat("a", 16), "note.txt"},
	}
	for _, stray := range strays {
		checks = append(checks, struct{ token, name string }{stray, "note.txt"})
	}
	for _, check := range checks {
		if file, err := store.Open(check.token, check.name); !errors.Is(err, ErrNotFound) {
			if err == nil {
				_ = file.Close()
			}
			t.Errorf("opening %q/%q gave %v, want it not found", check.token, check.name, err)
		}
	}
}

func TestAFileOverTheLimitLeavesNothingBehind(t *testing.T) {
	store, dir := open(t, 8)
	if saved, err := store.Save("exact.bin", strings.NewReader("12345678"), nil); err != nil || saved.Size != 8 {
		t.Fatalf("a file of exactly the limit gave %+v (%v), want it saved", saved, err)
	}
	for _, check := range []struct {
		name string
		body io.Reader
		want error
	}{
		{"one byte over", strings.NewReader("123456789"), ErrTooLarge},
		{"far over", bytes.NewReader(make([]byte, 1<<16)), ErrTooLarge},
		{"empty", strings.NewReader(""), ErrEmpty},
		{"cut off", io.MultiReader(strings.NewReader("123"), failing{}), errCutOff},
	} {
		if saved, err := store.Save("big.bin", check.body, nil); !errors.Is(err, check.want) || saved != (Saved{}) {
			t.Errorf("%s: saved %+v (%v), want %v", check.name, saved, err, check.want)
		}
	}
	if names := kept(t, dir); len(names) != 1 {
		t.Fatalf("the folder holds %v, want only the file that fit", names)
	}
}

var errCutOff = errors.New("the connection dropped")

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errCutOff }

func TestTurningOffUploadsHidesOldLinksUntilReenabled(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "uploads")
	first, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := first.Save("note.txt", strings.NewReader("hello"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "tmp-abcdefghijklmnop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tmp-abcdefghijklmnop", "partial"), []byte("unfinished"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int64{0, -5} {
		off, err := Open(dir, limit)
		if err != nil {
			t.Fatal(err)
		}
		if names := kept(t, dir); len(names) != 1 || names[0] != saved.Token {
			t.Fatalf("disabled startup kept %v, want only the completed upload", names)
		}
		if _, err := off.Save("more.txt", strings.NewReader("hello"), nil); !errors.Is(err, ErrOff) || off.Limit() != 0 {
			t.Errorf("with the limit %d a save gave %v and the limit reads %d, want uploads off", limit, err, off.Limit())
		}
		if _, err := off.Open(saved.Token, saved.Name); !errors.Is(err, ErrOff) {
			t.Fatalf("with the limit %d the old file gave %v, want uploads off", limit, err)
		}
		if err := off.Close(); err != nil {
			t.Fatal(err)
		}
	}
	again, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	file, err := again.Open(saved.Token, saved.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if names := kept(t, dir); len(names) != 1 || names[0] != saved.Token {
		t.Errorf("the folder holds %v, want the old upload and no unfinished one", names)
	}
}

func TestOnlyPicturesSoundVideoAndTextOpenInTheBrowser(t *testing.T) {
	store, _ := open(t, 1<<20)
	for _, check := range []struct {
		name, body, kind string
		inline           bool
	}{
		{"shot.png", png, "image/png", true},
		{"photo.jpg", "\xff\xd8\xff\xe0\x00\x10JFIF", "image/jpeg", true},
		{"anim.gif", "GIF89a\x01\x00\x01\x00", "image/gif", true},
		{"pic.webp", "RIFF\x24\x00\x00\x00WEBPVP8 ", "image/webp", true},
		{"clip.webm", "\x1a\x45\xdf\xa3\x01\x00\x00\x00", "video/webm", true},
		{"song.mp3", "ID3\x03\x00\x00\x00\x00\x00\x21", "audio/mpeg", true},
		{"photo.avif", "\x00\x00\x00\x1cftypavif\x00\x00\x00\x00", "image/avif", true},
		{"photo.AVIF", "\x00\x00\x00\x1cftypavif\x00\x00\x00\x00", "image/avif", true},
		{"notes.txt", "plain words\n", "text/plain; charset=utf-8", true},
		{"log", "no extension at all\n", "text/plain; charset=utf-8", true},
		{"page.html", "<!DOCTYPE html><script>alert(1)</script>", "text/plain; charset=utf-8", true},
		{"page.png", "<html><script>alert(1)</script></html>", "text/plain; charset=utf-8", true},
		{"drawing.svg", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`, "text/plain; charset=utf-8", true},
		{"feed.xml", `<?xml version="1.0"?><x/>`, "text/plain; charset=utf-8", true},
		{"wide.txt", "\xfe\xff\x00h\x00i", "text/plain; charset=utf-16be", true},
		{"paper.pdf", "%PDF-1.7\n", "application/octet-stream", false},
		{"tool.exe", "MZ\x90\x00\x03\x00\x00\x00", "application/octet-stream", false},
		{"data.bin", "\x00\x01\x02\x03", "application/octet-stream", false},
		{"archive.zip", "PK\x03\x04\x14\x00", "application/octet-stream", false},
		{"fake.avif.zip", "\x00\x01\x02\x03", "application/octet-stream", false},
		{"clip.mov", "\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00", "video/quicktime", true},
		{"zipped.mov", "PK\x03\x04\x14\x00", "application/octet-stream", false},
		{"paper.avif", "%PDF-1.7\n", "application/octet-stream", false},
	} {
		saved, err := store.Save(check.name, strings.NewReader(check.body), nil)
		if err != nil {
			t.Fatal(err)
		}
		file, err := store.Open(saved.Token, saved.Name)
		if err != nil {
			t.Fatal(err)
		}
		if file.Type != check.kind || file.Inline != check.inline {
			t.Errorf("%s is served as %q (inline %t), want %q (inline %t)", check.name, file.Type, file.Inline, check.kind, check.inline)
		}
		if body, err := io.ReadAll(file); err != nil || string(body) != check.body {
			t.Errorf("%s reads %q (%v) after its type was worked out, want the whole file", check.name, body, err)
		}
		_ = file.Close()
	}
}

func TestNamesAreMadeSafeForALinkAndAFolder(t *testing.T) {
	long := strings.Repeat("å", 80)
	for _, check := range []struct{ typed, want string }{
		{"photo.png", "photo.png"},
		{"my holiday photo.png", "my-holiday-photo.png"},
		{"/etc/passwd", "passwd"},
		{`..\..\boot.ini`, "boot.ini"},
		{"../../.ssh/authorized_keys", "authorized_keys"},
		{".bashrc", "bashrc"},
		{"...", "file"},
		{"", "file"},
		{"   ", "file"},
		{"-rf.sh", "rf.sh"},
		{"a\x00b\r\nc.txt", "a-b-c.txt"},
		{"100% <done> & \"quoted\"?.log", "100-done-quoted-.log"},
		{"blåbærsyltetøy.jpg", "blåbærsyltetøy.jpg"},
		{"写真 一.png", "写真-一.png"},
		{"हिन्दी नोट.txt", "हिन्दी-नोट.txt"},
		{"e\u0301te\u0301.txt", "e\u0301te\u0301.txt"},
		{"swapped\ufffdletter.txt", "swapped-letter.txt"},
		{"trailing.", "trailing"},
		{"bad\xffbytes.txt", "bad-bytes.txt"},
		{long + ".png", strings.Repeat("å", 48) + ".png"},
		{"x." + strings.Repeat("y", 40), "x." + strings.Repeat("y", 40)},
		{strings.Repeat("a", 99) + "." + strings.Repeat("b", 30), strings.Repeat("a", 99)},
	} {
		got := CleanName(check.typed)
		if got != check.want {
			t.Errorf("CleanName(%q) = %q, want %q", check.typed, got, check.want)
		}
		if len(got) > maxNameLength {
			t.Errorf("CleanName(%q) is %d bytes long, want at most %d", check.typed, len(got), maxNameLength)
		}
	}
}

func TestACleanedNameStaysTheSameWhenCleanedAgain(t *testing.T) {
	joints := []string{".", ".", "..", "-", "_", " ", "/", "\\", "å", "写", "\u0301", "%", "\x00", ".png"}
	random := rand.New(rand.NewPCG(7, 11))
	for range 50000 {
		var typed strings.Builder
		for range random.IntN(6) {
			typed.WriteString(strings.Repeat("a", random.IntN(110)))
			typed.WriteString(joints[random.IntN(len(joints))])
		}
		once := CleanName(typed.String())
		if again := CleanName(once); again != once || once == "" || len(once) > maxNameLength || strings.ContainsAny(once, "/\\ %\x00") {
			t.Fatalf("CleanName(%q) = %q, and cleaned again %q: want one safe name that stays put", typed.String(), once, again)
		}
	}
}

func TestDisabledStartupLeavesUnrelatedFilesAlone(t *testing.T) {
	dir := t.TempDir()
	names := []string{"tmp-archive/keep", "tmp-abcdefghijklmnop"}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := Open(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, name := range names {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "keep" {
			t.Fatalf("startup changed %s: %q, %v", name, data, err)
		}
	}
}
