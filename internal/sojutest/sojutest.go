package sojutest

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	Older  = "v0.8.2"
	Newest = "v0.11.1"

	Username = "silt"
	Password = "disposable"
	Network  = "sim"
)

type Server struct {
	Address  string
	Database string
}

func Start(t *testing.T, version, store, upstream string) Server {
	t.Helper()
	installed := os.Getenv("BLABBRR__SOJU")
	if installed == "" {
		t.Skip("run this test through native/with-soju.sh")
	}
	program := func(name string) string { return filepath.Join(installed, version, name) }
	dir, err := os.MkdirTemp("", "soju")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := Server{Address: listener.Addr().String(), Database: filepath.Join(dir, "main.db")}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	admin := filepath.Join(dir, "admin")
	config := strings.Join([]string{
		"listen irc+insecure://" + server.Address, "listen unix+admin://" + admin,
		"hostname soju.test", "db sqlite3 " + server.Database, "message-store " + store, "",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cmd := exec.CommandContext(t.Context(), program("soju"), "-config", "config") //nolint:gosec // G204: the pinned soju that native/with-soju.sh installs
	cmd.Dir, cmd.Stderr = dir, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tick := time.Tick(25 * time.Millisecond)
	wait := func(state string) {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatalf("soju %s did not become ready: %s", version, state)
		case <-tick:
		}
	}
	for {
		if _, err := os.Stat(admin); err == nil {
			break
		}
		wait("admin socket")
	}
	control := func(args ...string) string {
		t.Helper()
		ctl := exec.CommandContext(ctx, program("sojuctl"), append([]string{"-config", "config"}, args...)...) //nolint:gosec // G204: the pinned sojuctl that native/with-soju.sh installs
		ctl.Dir = dir
		out, err := ctl.CombinedOutput()
		if err != nil {
			t.Fatalf("sojuctl: %v: %s", err, out)
		}
		return string(out)
	}
	control("user", "create", "-username", Username, "-password", Password)
	control("user", "run", Username, "network", "create", "-name", Network, "-addr", "irc+insecure://"+upstream)
	for {
		status := control("user", "run", Username, "network", "status")
		if strings.Contains(status, "[connected") {
			return server
		}
		wait(status)
	}
}
