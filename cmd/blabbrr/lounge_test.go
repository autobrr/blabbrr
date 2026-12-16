package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/lounge"
)

const loungeUser = `{"log": false, "networks": [
	{"uuid": "8f6a2d1c-0b7e-4c55-9a43-1d2e3f4a5b6c", "name": "Libera", "host": "irc.libera.test", "port": 6697, "tls": true,
	 "nick": "soup", "sasl": "external", "commands": ["/oper soup oper-secret"],
	 "channels": [{"name": "#lounge", "muted": false, "key": ""}]},
	{"uuid": "5e4d3c2b-1a09-4f8e-8d7c-6b5a49382716", "name": "Broken", "host": "", "nick": "soup", "channels": []}
]}`

func loungeHomeWith(t *testing.T, users ...string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "users"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, user := range users {
		if err := os.WriteFile(filepath.Join(home, "users", user+".json"), []byte(loungeUser), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestImportTheLoungeReportsWhatItCopiedAndLeftOut(t *testing.T) {
	home, data := loungeHomeWith(t, "soup"), t.TempDir()
	out, err := runBlabbrr(t, "", "import-thelounge", "--data-dir", data, "--from", home)
	if err != nil {
		t.Fatalf("import-thelounge said %q %v", out, err)
	}
	for _, expected := range []string{
		`Copied 1 network and 0 messages from the The Lounge user "soup".`,
		"Libera: 1 channel, 0 messages",
		"client certificate",
		"/oper",
		"Broken: skipped, it has no server address",
		"The Lounge has no SQLite history for this user",
		"Stop The Lounge before you start blabbrr",
	} {
		if !strings.Contains(out, expected) {
			t.Errorf("the report lacks %q:\n%s", expected, out)
		}
	}
	if strings.Contains(out, "oper-secret") {
		t.Errorf("the report shows a secret:\n%s", out)
	}

	t.Setenv("THELOUNGE_HOME", home)
	again, err := runBlabbrr(t, "", "import-thelounge", "--data-dir", data)
	if err != nil || !strings.Contains(again, "Copied 0 networks and 0 messages") ||
		!strings.Contains(again, "Libera: skipped, blabbrr already has a network with this name") || strings.Contains(again, "Stop The Lounge") {
		t.Fatalf("a second import said %q %v", again, err)
	}
}

func TestImportTheLoungeSaysHowToGetUnstuck(t *testing.T) {
	data := t.TempDir()
	t.Setenv("THELOUNGE_HOME", "")
	if _, err := runBlabbrr(t, "", "import-thelounge", "--data-dir", data, "--from", t.TempDir()); err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("an import from an empty folder gave %v, want a pointer to --from", err)
	}
	several := loungeHomeWith(t, "soup", "mira")
	if _, err := runBlabbrr(t, "", "import-thelounge", "--data-dir", data, "--from", several); err == nil ||
		!strings.Contains(err.Error(), "mira, soup") || !strings.Contains(err.Error(), "--user") {
		t.Fatalf("an import from a folder with two users gave %v, want both names and --user", err)
	}
	if _, err := runBlabbrr(t, "", "import-thelounge", "--data-dir", data, "--from", several, "--user", "nobody"); err == nil || !strings.Contains(err.Error(), "--user") {
		t.Fatalf("an import of a user that The Lounge lacks gave %v, want a pointer to --user", err)
	}

	store, err := history.Open(t.Context(), filepath.Join(data, "blabbrr.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = runBlabbrr(t, "", "import-thelounge", "--data-dir", data, "--from", several, "--user", "soup")
	if closeErr := store.Close(t.Context()); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err == nil || !strings.Contains(err.Error(), "stop it") {
		t.Fatalf("an import beside a running server gave %v, want it to say to stop the server", err)
	}
}

func TestTheLoungeReportCountsHistoryItCouldNotRead(t *testing.T) {
	var out bytes.Buffer
	printLoungeReport(&out, lounge.Report{User: "soup", HasHistory: true, Lines: 2, Unreadable: 1, Networks: []lounge.NetworkReport{{Name: "Libera", Channels: 2, Lines: 2}}})
	for _, expected := range []string{"Copied 1 network and 2 messages", "Libera: 2 channels, 2 messages", "1 line of history could not be read"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("the report lacks %q:\n%s", expected, out.String())
		}
	}
	if strings.Contains(out.String(), "no SQLite history") {
		t.Errorf("the report says there was no history:\n%s", out.String())
	}
}
