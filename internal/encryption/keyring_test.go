package encryption

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var passwordScope = Scope{Table: "networks", Column: "config.accountPassword", Row: "1"}

func TestASealedValueOpensOnlyInItsOwnPlace(t *testing.T) {
	ring, err := NewKeyring(GenerateKey())
	if err != nil {
		t.Fatal(err)
	}
	seal := func(scope Scope, plaintext string) string {
		t.Helper()
		sealed, err := ring.Seal(scope, plaintext)
		if err != nil {
			t.Fatal(err)
		}
		return sealed
	}
	first, second := seal(passwordScope, "hunter2"), seal(passwordScope, "hunter2")
	if first == second || strings.Contains(first, "hunter2") || !strings.HasPrefix(first, Prefix+ring.CurrentKeyID()+":") {
		t.Fatalf("two seals of one value are %q and %q, want two different texts that name the key and not the value", first, second)
	}
	if plain, err := ring.Open(passwordScope, first); err != nil || plain != "hunter2" {
		t.Fatalf("opened %q, %v, want the sealed value", plain, err)
	}
	for name, scope := range map[string]Scope{
		"another row":    {Table: "networks", Column: "config.accountPassword", Row: "2"},
		"another column": {Table: "networks", Column: "config.serverPassword", Row: "1"},
		"another table":  {Table: "push_keys", Column: "config.accountPassword", Row: "1"},
	} {
		if _, err := ring.Open(scope, first); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("a value moved to %s opened with %v, want ErrUnreadable", name, err)
		}
	}
	start := strings.LastIndexByte(first, ':') + 1
	payload, err := base64.StdEncoding.DecodeString(first[start:])
	if err != nil {
		t.Fatal(err)
	}
	payload[len(payload)-1] ^= 1
	for name, stored := range map[string]string{
		"an altered value": first[:start] + base64.StdEncoding.EncodeToString(payload),
		"a plain password": "hunter2",
	} {
		if _, err := ring.Open(passwordScope, stored); !errors.Is(err, ErrUnreadable) || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("%s opened with %v, want ErrUnreadable without the value", name, err)
		}
	}
	if _, sealed := SealedKeyID("hunter2"); sealed {
		t.Fatal("a plain password counts as sealed")
	}
	if empty := seal(passwordScope, ""); empty != "" {
		t.Fatalf("an empty value sealed to %q, want it to stay empty", empty)
	}
	if _, err := ring.Seal(Scope{Table: "networks"}, "hunter2"); err == nil {
		t.Fatal("a value sealed without a column and row")
	}
}

func TestTheKeyFileIsPrivateAndNeverReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blabbrr.key")
	if _, err := LoadKeyFile(path); !errors.Is(err, ErrKeyFileNotFound) {
		t.Fatalf("loading a missing key file gave %v, want ErrKeyFileNotFound and no new key", err)
	}
	created, err := CreateKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckKeyFilePermissions(path); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("the key file has mode %v, %v, want access for its owner alone", info.Mode(), err)
		}
		if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: the test needs a key file that others can read
			t.Fatal(err)
		}
		if err := CheckKeyFilePermissions(path); err == nil {
			t.Fatal("a key file that everyone can read passed the check")
		}
	}
	if _, err := CreateKeyFile(path); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("creating over an existing key file gave %v, want a refusal", err)
	}
	loaded, err := LoadKeyFile(path)
	if err != nil || loaded.CurrentKeyID() != created.CurrentKeyID() {
		t.Fatalf("the key file loads key %v, %v, want the key that was created", loaded, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Fatalf("the directory holds %v, %v, want the key file alone", entries, err)
	}
}

func TestARotatedKeyringSealsWithTheNewKeyAndOpensOlderValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blabbrr.key")
	ring, err := CreateKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ring.Seal(passwordScope, "signing key")
	if err != nil {
		t.Fatal(err)
	}
	next, err := ring.WithNewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteKeyFile(path, next); err != nil {
		t.Fatal(err)
	}
	if err := CheckKeyFilePermissions(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if ids := reloaded.KeyIDs(); len(ids) != 2 || ids[0] == ring.CurrentKeyID() || ids[1] != ring.CurrentKeyID() {
		t.Fatalf("after a rotation the file holds %v, want a new sealing key above %s", ids, ring.CurrentKeyID())
	}
	if plain, err := reloaded.Open(passwordScope, old); err != nil || plain != "signing key" {
		t.Fatalf("the old value opened as %q, %v", plain, err)
	}
	fresh, err := reloaded.Seal(passwordScope, "signing key")
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := SealedKeyID(fresh); id != reloaded.CurrentKeyID() {
		t.Fatalf("a new value is sealed with key %s, want the current key %s", id, reloaded.CurrentKeyID())
	}
	if _, err := ring.Open(passwordScope, fresh); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("the keyring from before the rotation opened a new value with %v, want ErrUnreadable", err)
	}
}

func TestAKeyFileNamesABadLineWithoutEchoingIt(t *testing.T) {
	ring, err := ParseKeyFile([]byte("# a mounted secret\n\nq83vEjRWeJCrze8SNFZ4kKvN7xI0VniQq83vEjRWeJA=\n"))
	if err != nil || len(ring.KeyIDs()) != 1 {
		t.Fatalf("a key from openssl rand -base64 32 parsed as %v, %v", ring, err)
	}
	for name, file := range map[string]string{
		"not base64":  "not-a-key!\n",
		"a short key": "c2hvcnQ=\n",
		"no keys":     "# nothing here\n",
	} {
		_, err := ParseKeyFile([]byte("# header\n" + file))
		if err == nil || strings.Contains(err.Error(), strings.TrimSpace(file)) {
			t.Fatalf("%s parsed with %v, want an error that leaves the line out", name, err)
		}
	}
}

func TestFailedKeyWriteAllowsRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blabbrr.key")
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAndClose(f, []byte("disposable")); err == nil {
		t.Fatal("writing to a read-only descriptor succeeded")
	}
	if _, err := CreateKeyFile(path); err != nil {
		t.Fatalf("the failed write blocked a retry: %v", err)
	}
	if _, err := CreateKeyFile(path); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("creating over the recovered key gave %v", err)
	}
}

func TestConcurrentCreatorsReadOneCompleteKey(t *testing.T) {
	const n = 12
	results := make(chan string, n)
	start := make(chan struct{})
	path := filepath.Join(t.TempDir(), "first.key")
	for range n {
		go func() {
			<-start
			ring, err := CreateKeyFile(path)
			if errors.Is(err, fs.ErrExist) {
				ring, err = LoadKeyForWriting(path, false)
			}
			if err != nil {
				t.Error(err)
				results <- ""
				return
			}
			results <- ring.CurrentKeyID()
		}()
	}
	close(start)
	first := <-results
	for i := 1; i < n; i++ {
		if got := <-results; got == "" || got != first {
			t.Error("concurrent startup received a different or incomplete key")
		}
	}
}

func TestOnlyOneRotationHoldsTheKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blabbrr.key")
	unlock, err := LockKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockKeyFile(path); !errors.Is(err, ErrKeyFileLocked) {
		t.Fatalf("a second lock gave %v, want ErrKeyFileLocked", err)
	}
	unlock()
	again, err := LockKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	again()
}
