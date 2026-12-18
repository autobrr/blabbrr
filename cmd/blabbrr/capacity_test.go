package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestBudgetFlagsAndEnvironment(t *testing.T) {
	for _, option := range []settings{{StorageBudget: "-1"}, {StorageBudget: "too large"}, {StorageReserve: "12.4"}, {UploadBudget: "4294967296"}} {
		if _, err := option.spaceLimits(); err == nil {
			t.Fatalf("invalid limits were accepted: %+v", option)
		}
	}
	options := settings{StorageBudget: "0", UploadBudget: "8192", StorageReserve: "128"}
	got, err := options.spaceLimits()
	if err != nil || got != (capacity.Limits{Uploads: 8192 * megabyte, Reserve: 128 * megabyte}) {
		t.Fatalf("limits %+v %v", got, err)
	}
	t.Setenv("BLABBRR__STORAGE_BUDGET", "abc")
	root := rootCommand()
	root.SetArgs([]string{"serve", "--data-dir", t.TempDir(), "--listen", "invalid"})
	if err := root.ExecuteContext(t.Context()); err == nil || err.Error() != "--storage-budget must be a nonnegative whole number of MiB" {
		t.Fatalf("invalid environment %v", err)
	}
}

func TestHistoryStartsEvenWhenTheUploadFolderCannotOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(ownDir(t, dir), "uploads")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("leave me alone"), 0600); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("history opened")
	settings := settings{DataDir: dir, UploadsEnabled: true, UploadLimit: "5"}
	err := run(t.Context(), settings, hooks{beforeStart: func(ctx context.Context, s *history.Store, _ zerolog.Logger) error {
		if _, err := s.Reader().Head(ctx); err != nil {
			return err
		}
		return stopped
	}})
	if !errors.Is(err, stopped) {
		t.Fatalf("uploads blocked IRC startup: %v", err)
	}
	if contents, err := os.ReadFile(path); err != nil || string(contents) != "leave me alone" {
		t.Fatalf("replaced unreadable uploads path: %q, %v", contents, err)
	}
}

func TestHostingRequiresOptInAndPositiveLimit(t *testing.T) {
	for _, test := range []struct {
		env   string
		flags []string
		open  bool
	}{
		{"", nil, false},
		{"", []string{"--upload-limit", "25"}, false},
		{"true", []string{"--upload-limit", "0"}, false},
		{"true", []string{"--uploads-enabled=false"}, false},
		{"true", nil, true},
		{"", []string{"--uploads-enabled"}, true},
		{"", []string{"--public-url=https://chat.test", "--uploads-url=https://files.test"}, false},
		{"true", []string{"--public-url=https://chat.test", "--uploads-url=https://files.test", "--upload-limit=0"}, false},
		{"true", []string{"--public-url=https://chat.test", "--uploads-url=https://files.test"}, true},
	} {
		dir := t.TempDir()
		t.Setenv("BLABBRR__UPLOADS_ENABLED", test.env)
		t.Setenv("BLABBRR__UPLOAD_LIMIT", "")
		root := rootCommand()
		root.SetArgs(append([]string{"serve", "--data-dir", dir, "--listen", "invalid"}, test.flags...))
		if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "missing port") {
			t.Fatalf("want to reach listener, got %v", err)
		}
		if _, err := os.Stat(filepath.Join(ownDir(t, dir), "uploads")); (err == nil) != test.open || err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%+v: uploads folder: %v", test, err)
		}
	}
}

func TestDedicatedFileHostnameRequiresSeparatePublicAddresses(t *testing.T) {
	const chat = "https://chat.test/team/irc/"
	const files = "https://files.test/pub/"
	for _, test := range []struct{ chat, files string }{
		{"", files}, {chat, "https://CHAT.TEST.:8443/"},
		{chat, "http://files.test/"}, {chat, "https://user@files.test/"},
		{chat, files + "?"}, {chat, files + "#"}, {chat, files + "?k=v"}, {chat, files + "#top"},
		{chat, files + "../private"}, {chat, files + "%2e/"}, {chat, files + "/"},
		{chat, files + "a%2Fb"}, {chat, files + "a\\b"}, {chat, "https://files.test:65536"},
		{chat, "https://files.test:"}, {chat, "https://.files.test/"}, {chat, "https://files..test/"},
		{"https://chat.test/a/../b", files}, {"https://chat.test:0", files},
	} {
		t.Setenv("BLABBRR__UPLOADS_URL", test.files)
		root := rootCommand()
		root.SetArgs([]string{"serve", "--public-url", test.chat, "--listen", "invalid", "--data-dir", t.TempDir()})
		if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "--uploads-url") {
			t.Fatalf("chat %q, files %q: want configuration error, got %v", test.chat, test.files, err)
		}
	}
}

func TestExternalUploadAllowlistIsValidatedBeforeStartup(t *testing.T) {
	for _, input := range []string{"", " ", ",chibisafe", "chibisafe,", "chibisafe,,chibisafe", "unknown", "https://example.test"} {
		for _, cmd := range []string{"serve", "demo"} {
			t.Setenv("BLABBRR__EXTERNAL_UPLOAD_PROVIDERS", input)
			root := rootCommand()
			root.SetArgs([]string{cmd, "--listen=invalid", "--data-dir", t.TempDir(), "--sim-listen=invalid"})
			if cmd == "serve" {
				root.SetArgs([]string{cmd, "--listen=invalid", "--data-dir", t.TempDir()})
			}
			if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "external-upload-providers") {
				t.Errorf("%s %q: %v", cmd, input, err)
			}
		}
	}
}

func TestExternalUploadPolicyIsIndependentOfLocalHosting(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, local := range []bool{false, true} {
			for _, providers := range []*string{nil, new("chibisafe"), new(" chibisafe ")} {
				cfg := settings{UploadsEnabled: local, UploadLimit: "0", ExternalUploadsEnabled: enabled, ExternalUploadProviders: providers}
				policy, err := cfg.externalPolicy()
				_, allowed := policy["chibisafe"]
				if err != nil || allowed != enabled {
					t.Fatalf("local %t, external %t: %v, %v", local, enabled, policy, err)
				}
			}
		}
	}
	t.Setenv("BLABBRR__EXTERNAL_UPLOAD_PROVIDERS", "chibisafe")
	root := rootCommand()
	root.SetArgs([]string{"serve", "--external-upload-providers=", "--listen=invalid", "--data-dir", t.TempDir()})
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "external-upload-providers") {
		t.Fatalf("explicitly empty flag: %v", err)
	}
}

func TestZiplineCanBeAllowedSeparatelyOrWithChibisafe(t *testing.T) {
	for _, tc := range []struct {
		list  *string
		chibi bool
	}{
		{nil, true},
		{new("zipline"), false},
		{new("zipline, chibisafe"), true},
	} {
		policy, err := (settings{ExternalUploadsEnabled: true, ExternalUploadProviders: tc.list}).externalPolicy()
		_, zipline := policy["zipline"]
		_, chibi := policy["chibisafe"]
		if err != nil || !zipline || chibi != tc.chibi {
			t.Fatalf("external policy: %v, %v", policy, err)
		}
	}
}
