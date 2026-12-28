package backlogtest

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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
	sojuStops    = 5 * time.Second
	disposable   = "$2a$04$BVnU3rEbFMrxkxWNJB4Y4uDoETDxuWxZsADChNlHXkEhIA9nga6ca"
)

type SojuLine struct {
	At         time.Time
	Nick, Text string
	Kind       domain.MessageKind
}

func (l SojuLine) String() string { return string(l.Kind) + " " + l.Nick + ": " + l.Text }

type Soju struct {
	Address        string
	Stop           func()
	database, logs string
}

type SojuTalk struct {
	Chats    map[string][]SojuLine
	Detached []string
	// Settings are more lines for the configuration of soju.
	Settings []string
}

func StartSoju(t *testing.T, version, store, upstream string, talk SojuTalk) *Soju {
	t.Helper()
	installed := os.Getenv("BLABBRR__SOJU")
	if installed == "" {
		if os.Getenv("BLABBRR__REQUIRE_SOJU") == "1" {
			t.Fatal("BLABBRR__SOJU does not name the folder with the soju versions")
		}
		t.Skip("run this test through native/with-soju.sh")
	}
	dir, err := os.MkdirTemp("", "soju")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	soju := &Soju{database: filepath.Join(dir, "main.db"), logs: filepath.Join(dir, "logs")}
	messages := "message-store " + store
	if store == "fs" {
		messages += " " + soju.logs
	}
	run := func(until string) (stop func(), up bool) {
		t.Helper()
		soju.Address = freeAddress(t)
		config := []string{"listen irc+insecure://" + soju.Address, "hostname soju.test", "db sqlite3 " + soju.database, messages}
		config = append(append(config, talk.Settings...), "")
		if err := os.WriteFile(filepath.Join(dir, "config"), []byte(strings.Join(config, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		log := &sojuLog{until: []byte(until), ready: make(chan struct{})}
		running := exec.CommandContext(context.WithoutCancel(t.Context()), filepath.Join(installed, version, "soju"), "-config", "config") //nolint:gosec // G204: the pinned soju that native/with-soju.sh installs
		running.Dir, running.Stderr = dir, log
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
			// soju can hang when it has to stop while it still starts.
			select {
			case <-ended:
			case <-time.After(sojuStops):
				_ = running.Process.Kill()
				<-ended
			}
			if t.Failed() {
				t.Log(log.text.String())
			}
		})
		t.Cleanup(stop)
		select {
		case <-log.ready:
			return stop, true
		case <-ended:
			return stop, false
		case <-time.After(sojuPatience):
			t.Fatalf("soju %s was never ready", version)
			return stop, false
		}
	}
	start := func(until string) func() {
		t.Helper()
		for range 5 {
			if stop, up := run(until); up {
				return stop
			}
		}
		t.Fatalf("soju %s did not start", version)
		return nil
	}
	start("server listening on")()
	if store == "fs" {
		writeSojuLogs(t, filepath.Join(soju.logs, "silt", "sim"), talk.Chats)
		talk.Chats = nil
	}
	writeSojuDatabase(t, soju.database, upstream, talk)
	soju.Stop = start(`starting bouncer for user "silt"`)
	return soju
}

type sojuLog struct {
	until []byte
	text  bytes.Buffer
	ready chan struct{}
	seen  bool
}

func (l *sojuLog) Write(p []byte) (int, error) {
	n, err := l.text.Write(p)
	if !l.seen && bytes.Contains(l.text.Bytes(), l.until) {
		l.seen = true
		close(l.ready)
	}
	return n, err
}

// Backup copies the database while soju has it open.
func (s *Soju) Backup(t *testing.T) string {
	t.Helper()
	db, err := openSQLite(s.database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	backup := filepath.Join(t.TempDir(), "backup.db")
	if _, err := db.ExecContext(t.Context(), "VACUUM INTO ?", backup); err != nil {
		t.Fatal(err)
	}
	return backup
}

// Said reads what soju saved in a chat, in the order it saved it.
func (s *Soju) Said(t *testing.T, chat string) []SojuLine {
	t.Helper()
	return s.SaidOn(t, "sim", chat)
}

func (s *Soju) SaidOn(t *testing.T, network, chat string) []SojuLine {
	t.Helper()
	days, err := filepath.Glob(filepath.Join(s.logs, "silt", network, chat, "*.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(days) == 0 {
		return s.saidInDatabase(t, network, chat)
	}
	var said []SojuLine
	for _, day := range days {
		text, err := os.ReadFile(day)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(text)) {
			if spoken, ok := readSojuLog(strings.TrimSuffix(line, "\n")); ok {
				said = append(said, spoken)
			}
		}
	}
	return said
}

func readSojuLog(line string) (SojuLine, bool) {
	_, said, _ := strings.Cut(line, "] ")
	for _, shape := range []struct {
		opener, closer string
		kind           domain.MessageKind
	}{{"<", "> ", domain.KindMessage}, {"-", "- ", domain.KindNotice}, {"* ", " ", domain.KindAction}} {
		if rest, ok := strings.CutPrefix(said, shape.opener); ok {
			nick, text, _ := strings.Cut(rest, shape.closer)
			return SojuLine{Nick: nick, Text: text, Kind: shape.kind}, true
		}
	}
	return SojuLine{}, false
}

func (s *Soju) saidInDatabase(t *testing.T, network, chat string) []SojuLine {
	t.Helper()
	db, err := openSQLite(s.database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(t.Context(), `SELECT m.raw,m.sender FROM Message m JOIN MessageTarget t ON t.id=m.target JOIN Network n ON n.id=t.network
 WHERE n.name=? AND t.target=? ORDER BY m.time,m.id`, network, chat)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var said []SojuLine
	for rows.Next() {
		var raw, sender string
		if err := rows.Scan(&raw, &sender); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(raw, "@") {
			_, raw, _ = strings.Cut(raw, " ")
		}
		_, sentence, _ := strings.Cut(raw, " ")
		command, rest, _ := strings.Cut(sentence, " ")
		if command != "PRIVMSG" && command != "NOTICE" {
			continue
		}
		_, text, _ := strings.Cut(rest, " ")
		line := SojuLine{Nick: sender, Text: strings.TrimPrefix(text, ":"), Kind: domain.KindMessage}
		if command == "NOTICE" {
			line.Kind = domain.KindNotice
		} else if action, ok := strings.CutPrefix(line.Text, "\x01ACTION "); ok {
			line.Text, line.Kind = strings.TrimSuffix(action, "\x01"), domain.KindAction
		}
		said = append(said, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return said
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

func writeSojuDatabase(t *testing.T, path, upstream string, talk SojuTalk) {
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
	user := `INSERT INTO User(username,password) VALUES('silt',?)`
	var dated bool
	if err := tx.QueryRowContext(t.Context(), `SELECT count(*)>0 FROM pragma_table_info('User') WHERE name='created_at'`).Scan(&dated); err != nil {
		t.Fatal(err)
	}
	if dated {
		user = `INSERT INTO User(username,password,created_at) VALUES('silt',?,'2024-01-01T00:00:00.000Z')`
	}
	owner := run(user, disposable)
	run(`INSERT INTO Network(name,user,addr,nick) VALUES('sim',?,?,'silt')`, owner, "irc+insecure://"+upstream)
	run(`INSERT INTO Channel(network,name) SELECT id,'#lounge' FROM Network`)
	for _, name := range talk.Detached {
		run(`INSERT INTO Channel(network,name,detached) SELECT id,?,1 FROM Network`, name)
	}
	for target, lines := range talk.Chats {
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
		days, ended := make(map[string]*strings.Builder), make(map[string]time.Time)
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
			ended[day] = line.At
			fmt.Fprintf(days[day], format, line.At.Format(time.TimeOnly), line.Nick, line.Text)
		}
		for day, text := range days {
			log := filepath.Join(room, day+".log")
			if err := os.WriteFile(log, []byte(text.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(log, ended[day], ended[day]); err != nil {
				t.Fatal(err)
			}
		}
	}
}
