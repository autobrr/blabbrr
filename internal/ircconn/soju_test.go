package ircconn_test

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestSayThroughSojuWithoutUpstreamLabels(t *testing.T) {
	server := startNetwork(t, simnet.Options{Lacks: []string{"message-tags", "labeled-response", "echo-message"}})
	server.Join("zeph", "#chat")
	address := startSoju(t, server.Addr())
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{
		Address: address, Nick: "silt", Account: "silt/sim", AccountPassword: "disposable", RequireSASL: true,
		Channels: []ircconn.Channel{{Name: "#chat"}},
	}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join through soju", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#chat"
	}))
	heard := hearing(t, server)
	start := time.Now()
	sent, err := session.Say(t.Context(), "#chat", "hello", ircconn.SayOptions{})
	took := time.Since(start)
	heard("the message through soju")
	server.Say("zeph", "#chat", "received")
	sink.waitFor(t, "a reply through soju", hasLine(func(line ircconn.Line) bool { return line.Nick == "zeph" && line.Text == "received" }))
	sink.mu.Lock()
	extra := ownTalk(sink.lines)
	sink.mu.Unlock()
	if err != nil || len(sent) != 1 || sent[0].Text != "hello" || took > 2*time.Second || len(extra) != 0 {
		t.Fatalf("send returned %+v (%v) after %v, extra copies: %+v", sent, err, took, extra)
	}
}

func TestARawCommandShowsItsAnswerThroughSoju(t *testing.T) {
	server := startNetwork(t, simnet.Options{FallbackReplies: map[string][]string{
		"HELP":     {":sim.blabbrr.test 704 silt start :Help System", ":sim.blabbrr.test 705 silt start :JOIN PART", ":sim.blabbrr.test 706 silt start :End of /HELP."},
		"KNOCK":    {":sim.blabbrr.test 711 silt #attic :Your KNOCK has been delivered."},
		"NAMES":    {":sim.blabbrr.test 353 silt = #other :mira", ":sim.blabbrr.test 366 silt #other :End of /NAMES list."},
		"USERHOST": {":sim.blabbrr.test 302 silt :mira=+mira@host.example"},
	}})
	server.Join("zeph", "#chat")
	server.Join("mira", "#other")
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{
		Address: startSoju(t, server.Addr()), Nick: "silt", Account: "silt/sim", AccountPassword: "disposable", RequireSASL: true,
		Channels: []ircconn.Channel{{Name: "#chat"}},
	}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join through soju", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#chat"
	}))
	want := []string{"mira 0", "#other End of WHO list", "= #other mira", "#other End of /NAMES list.", "start Help System", "start JOIN PART", "start End of /HELP.", "mira #chat", "mira=+mira@host.example", "#attic Your KNOCK has been delivered."}
	for _, each := range []struct{ line, last string }{{"WHO #other %na", want[1]}, {"NAMES #other", want[3]}, {"HELP", want[6]}, {"INVITE mira #chat", want[7]}, {"USERHOST mira", want[8]}, {"KNOCK #attic", want[9]}} {
		if err := session.Quote(t.Context(), each.line); err != nil {
			t.Fatal(err)
		}
		sink.waitFor(t, "the whole answer to "+each.line, hasLine(func(line ircconn.Line) bool { return line.Text == each.last }))
	}
	var got []string
	for _, line := range chatLines(sink, func(line ircconn.Line) bool { return line.Quiet && line.Target == "" && line.Kind == domain.KindNotice }) {
		got = append(got, line.Text)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the chat shows\n%q\nwant\n%q", got, want)
	}
}

func startSoju(t *testing.T, upstream string) string {
	t.Helper()
	binary, err := exec.LookPath("soju")
	if err != nil {
		if os.Getenv("BLABBRR__REQUIRE_SOJU") == "1" {
			t.Fatal(err)
		}
		t.Skip("soju v0.11.1 is not installed")
	}
	info, err := buildinfo.ReadFile(binary)
	if err != nil || info.Main.Version != "v0.11.1" {
		t.Fatal("need soju v0.11.1")
	}
	dir := t.TempDir()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	config := "listen irc+insecure://" + address + "\nlisten unix+admin://admin\nhostname soju.test\n"
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cmd := exec.CommandContext(t.Context(), binary, "-config", "config")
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
		select {
		case <-ctx.Done():
			t.Fatalf("soju did not become ready: %s", state)
		case <-tick:
		}
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "admin")); err == nil {
			break
		}
		wait("admin socket")
	}
	control := func(args ...string) string {
		ctl := exec.CommandContext(ctx, "sojuctl", "-config", "config")
		ctl.Args = append(ctl.Args, args...)
		ctl.Dir = dir
		out, err := ctl.CombinedOutput()
		if err != nil {
			t.Fatalf("sojuctl: %v: %s", err, out)
		}
		return string(out)
	}
	control("user", "create", "-username", "silt", "-password", "disposable")
	control("user", "run", "silt", "network", "create", "-name", "sim", "-addr", "irc+insecure://"+upstream)
	for {
		status := control("user", "run", "silt", "network", "status")
		if strings.Contains(status, "[connected") {
			return address
		}
		wait(status)
	}
}
