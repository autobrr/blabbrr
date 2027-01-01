package main

import (
	"bytes"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/history"
)

func TestHistoryCompressionDefaultsToAll(t *testing.T) {
	if options, err := compressionOptions("off"); err != nil || options != nil {
		t.Fatal("ignored explicit off")
	}
	for _, mode := range []string{"", "announce", "all"} {
		options, err := compressionOptions(mode)
		if err != nil || options == nil || options.All != (mode != "announce") || options.Days != 7 || options.Recent != 2048 || options.AnnounceSource == nil {
			t.Fatalf("%s: %+v %v", mode, options, err)
		}
	}
	if _, err := compressionOptions("maybe"); err == nil {
		t.Fatal("accepted invalid mode")
	}
	if result, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--history-compression", "unknown"); err == nil || err.Error() != "--history-compression must be off, announce or all" {
		t.Fatalf("unexpected result %q: %v", result, err)
	}
}

func TestImportUsesCompressionSettings(t *testing.T) {
	file := snapshotWithMessages(t, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<2300)
 INSERT INTO Message(id,target,time,raw) SELECT 104+i,1,'2024-01-03T08:03:00.010Z',':quiet PRIVMSG #private-channel :compressible archive line '||i FROM n`)
	for _, test := range []struct {
		env   string
		flags []string
		want  int64
	}{
		{"", nil, 256}, {"off", nil, 0}, {"announce", nil, 0}, {"all", []string{"--compress=false"}, 0},
		{"off", []string{"--history-compression=all"}, 256}, {"", []string{"--history-compression=off"}, 0},
		{"", []string{"--compress"}, 256},
	} {
		t.Setenv("BLABBRR__HISTORY_COMPRESSION", test.env)
		dest := filepath.Join(t.TempDir(), "history")
		_, err := archiveCLI(t, append([]string{"--from", file, "--empty", "--output", dest}, test.flags...)...)
		if runtime.GOOS == "windows" {
			checkWindowsPreviewOnly(t, dest, err)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := history.Inspect(t.Context(), filepath.Join(dest, "blabbrr.db"))
		if err != nil || got.Packed != test.want {
			t.Fatalf("env=%q args=%q packed=%d want %d: %v", test.env, test.flags, got.Packed, test.want, err)
		}
	}
}

func TestImportHelpShowsDefaultAndOptOut(t *testing.T) {
	for _, command := range []string{"import-thelounge", "import-thelounge history", "import-soju", "import-quassel", "import-quassel history"} {
		root := rootCommand()
		root.SetArgs(append(strings.Fields(command), "--help"))
		var out bytes.Buffer
		root.SetOut(&out)
		if err := root.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{"--compress=false", "--history-compression", "default \"all\""} {
			if !strings.Contains(out.String(), required) {
				t.Errorf("%s help missing %q", command, required)
			}
		}
	}
}
