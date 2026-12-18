package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/history"
)

const sampleLoungeUUID = "8f6a2d1c-0b7e-4c55-9a43-1d2e3f4a5b6c"

func TestLoungeHistoryAccountsForMissingAndSkippedNetworks(t *testing.T) {
	home, data := loungeHomeWith(t, "owner"), t.TempDir()
	file := backlogtest.SQLite(t, `CREATE TABLE messages(network TEXT,channel TEXT,time INTEGER,type TEXT,msg TEXT);
 INSERT INTO messages VALUES
 ('`+sampleLoungeUUID+`','#lounge',100,'message','{"text":"already here"}'),
 ('gone','#old',10,'message','{"text":"archived line"}'),
 ('gone','#old',11,'join','{"from":{"nick":"river"}}'),
 ('gone','#old',12,'invite','{"text":"discard me"}'),
 ('gone','#old',13,'message','{broken'),
 (NULL,'#old',14,'message','{}');`)
	if err := os.Mkdir(filepath.Join(home, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(home, "logs", "owner.sqlite3")
	if err := os.Rename(file, log); err != nil {
		t.Fatal(err)
	}
	fresh := []string{"import-thelounge", "--from", home, "--data-dir", data}
	for i := range 2 {
		out, err := runBlabbrr(t, "", fresh...)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"6 history rows", "1 unsupported", "1 unassigned", `"gone"`, "4 rows", "1 line of history could not be read", "import-thelounge history", []string{"1 copied, 2 skipped", "0 copied, 3 skipped"}[i]} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in %s", want, out)
			}
		}
		if i == 1 && !strings.Contains(out, sampleLoungeUUID) {
			t.Errorf("skipped network missing its UUID: %s", out)
		}
	}
	base := []string{"import-thelounge", "history", "--data-dir", data, "--from", log}
	before, err := os.ReadFile(filepath.Join(ownDir(t, data), "blabbrr.db"))
	if err != nil {
		t.Fatal(err)
	}
	choices, err := runBlabbrr(t, "", base...)
	if err == nil || !strings.Contains(choices, sampleLoungeUUID) || !strings.Contains(choices, `"gone"`) || !strings.Contains(choices, "1 unassigned") {
		t.Fatalf("history choices %q %v", choices, err)
	}
	args := append(slices.Clone(base), "--network", "gone", "--name", "Recovered", "--skip-events", "join", "--json")
	report, err := runBlabbrr(t, "", args...)
	if err != nil {
		t.Fatal(err)
	}
	var counts history.ImportReport
	if err := json.Unmarshal([]byte(report), &counts); err != nil || counts.Scanned != 4 || counts.Unassigned != 1 || counts.OtherNetworks != 1 || counts.Total != (history.ImportCounts{Added: 1, Skipped: 1, Unsupported: 2}) || strings.Contains(report, "gone") {
		t.Fatalf("unexpected report %s %v", report, err)
	}
	dest := filepath.Join(t.TempDir(), "copy")
	out, err := runBlabbrr(t, "", append(args, "--output", dest)...)
	if runtime.GOOS == "windows" {
		checkWindowsPreviewOnly(t, dest, err)
		return
	}
	if err != nil || out != report {
		t.Fatalf("write %v %s", err, out)
	}
	if dataAfter, err := os.ReadFile(filepath.Join(ownDir(t, data), "blabbrr.db")); err != nil || !bytes.Equal(before, dataAfter) {
		t.Fatal("original changed")
	}
	path := filepath.Join(dest, "blabbrr.db")
	if err := history.Verify(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(t.Context())
	networks, err := store.Networks(t.Context())
	if err != nil || len(networks) != 2 {
		t.Fatalf("networks %d %v", len(networks), err)
	}
	recovered := networks[1].Config
	if recovered.Name != "Recovered" || !recovered.Disabled || recovered.Address != "" || recovered.Nick != "" || len(recovered.Channels) > 0 {
		t.Fatal("expected a disconnected history-only archive")
	}
}
