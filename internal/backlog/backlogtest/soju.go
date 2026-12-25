package backlogtest

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	sojuTime     = "2006-01-02T15:04:05.000Z"
	sojuPatience = 30 * time.Second
)

type SojuLine struct {
	At         time.Time
	Nick, Text string
	Kind       domain.MessageKind
}

func (l SojuLine) String() string { return string(l.Kind) + " " + l.Nick + ": " + l.Text }

func StartSoju(t *testing.T, version, store, upstream string, talk map[string][]SojuLine) string {
	t.Helper()
	installed := os.Getenv("BLABBRR__SOJU")
	if installed == "" {
		if os.Getenv("BLABBRR__REQUIRE_SOJU") == "1" {
			t.Fatal("BLABBRR__SOJU does not name the folder with the soju versions")
		}
		t.Skip("run this test through native/with-soju.sh")
	}
	program := func(name string) string { return filepath.Join(installed, version, name) }
	dir, err := os.MkdirTemp("", "soju")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	admin, database, logs := filepath.Join(dir, "admin"), filepath.Join(dir, "main.db"), filepath.Join(dir, "logs")
	messages := "message-store db"
	if store == "fs" {
		messages = "message-store fs " + logs
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		expired := time.After(sojuPatience)
		for tick := time.Tick(20 * time.Millisecond); !ready(); {
			select {
			case <-tick:
			case <-expired:
				t.Fatalf("soju %s: %s never happened", version, what)
			}
		}
	}
	run := func(listen ...string) (stop func(), up bool) {
		t.Helper()
		config := slices.Concat(listen, []string{"listen unix+admin://" + admin, "hostname soju.test", "db sqlite3 " + database, messages, ""})
		if err := os.WriteFile(filepath.Join(dir, "config"), []byte(strings.Join(config, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(admin); err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		running := exec.CommandContext(context.WithoutCancel(t.Context()), program("soju"), "-config", "config") //nolint:gosec // G204: the pinned soju that native/with-soju.sh installs
		running.Dir, running.Stderr = dir, &log
		running.Env = append(os.Environ(), "TZ=UTC")
		if err := running.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			_ = running.Wait()
		}()
		stop = sync.OnceFunc(func() {
			_ = running.Process.Signal(syscall.SIGTERM)
			<-ended
			if t.Failed() {
				t.Log(log.String())
			}
		})
		t.Cleanup(stop)
		wait("the admin socket", func() bool {
			select {
			case <-ended:
				return true
			default:
				_, err := os.Stat(admin)
				up = err == nil
				return up
			}
		})
		return stop, up
	}
	ask := func(args ...string) (string, error) {
		command := exec.CommandContext(t.Context(), program("sojuctl"), append([]string{"-config", "config"}, args...)...) //nolint:gosec // G204: the pinned sojuctl that native/with-soju.sh installs
		command.Dir = dir
		answer, err := command.CombinedOutput()
		return string(answer), err
	}
	control := func(args ...string) {
		t.Helper()
		if answer, err := ask(args...); err != nil {
			t.Fatalf("sojuctl: %v: %s", err, answer)
		}
	}
	stop, up := run()
	if !up {
		t.Fatalf("soju %s did not start", version)
	}
	control("user", "create", "-username", "silt", "-password", "disposable")
	control("user", "run", "silt", "network", "create", "-name", "sim", "-addr", "irc+insecure://"+upstream)
	stop()
	if store == "fs" {
		writeSojuLogs(t, filepath.Join(logs, "silt", "sim"), talk)
		talk = nil
	}
	writeSojuDatabase(t, database, talk)
	var address string
	up = false
	for attempt := 0; !up; attempt++ {
		if attempt == 5 {
			t.Fatalf("soju %s found no free port", version)
		}
		address = freeAddress(t)
		_, up = run("listen irc+insecure://" + address)
	}
	wait("the upstream connection", func() bool {
		status, err := ask("user", "run", "silt", "network", "status")
		return err == nil && strings.Contains(status, "[connected")
	})
	return address
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func writeSojuDatabase(t *testing.T, path string, talk map[string][]SojuLine) {
	t.Helper()
	db, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	run := func(query string, args ...any) int64 {
		t.Helper()
		result, err := tx.ExecContext(t.Context(), query, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	run(`INSERT INTO Channel(network,name) SELECT id,'#lounge' FROM Network`)
	for target, lines := range talk {
		id := run(`INSERT INTO MessageTarget(network,target) SELECT id,? FROM Network`, target)
		for _, line := range lines {
			command, text, to := "PRIVMSG", line.Text, target
			switch line.Kind { //nolint:exhaustive // soju writes every other kind here as speech
			case domain.KindAction:
				text = "\x01ACTION " + text + "\x01"
			case domain.KindNotice:
				command = "NOTICE"
			}
			if line.Nick == target {
				to = "silt"
			}
			at := line.At.Format(sojuTime)
			run(`INSERT INTO Message(target,raw,time,sender,text) VALUES(?,?,?,?,?)`, id,
				fmt.Sprintf("@time=%s :%s!u@h %s %s :%s", at, line.Nick, command, to, text), at, line.Nick, line.Text)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func writeSojuLogs(t *testing.T, dir string, talk map[string][]SojuLine) {
	t.Helper()
	for target, lines := range talk {
		room := filepath.Join(dir, target)
		if err := os.MkdirAll(room, 0o700); err != nil {
			t.Fatal(err)
		}
		days := make(map[string]*strings.Builder)
		for _, line := range lines {
			format := "[%s] <%s> %s\n"
			switch line.Kind { //nolint:exhaustive // soju writes every other kind here as speech
			case domain.KindAction:
				format = "[%s] * %s %s\n"
			case domain.KindNotice:
				format = "[%s] -%s- %s\n"
			}
			day := line.At.Format(time.DateOnly)
			if days[day] == nil {
				days[day] = new(strings.Builder)
			}
			fmt.Fprintf(days[day], format, line.At.Format(time.TimeOnly), line.Nick, line.Text)
		}
		for day, text := range days {
			if err := os.WriteFile(filepath.Join(room, day+".log"), []byte(text.String()), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
