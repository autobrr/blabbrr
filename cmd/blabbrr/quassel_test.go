package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestQuasselCLI(t *testing.T) {
	file := backlogtest.SQLite(t, `
 CREATE TABLE coreinfo(key TEXT PRIMARY KEY, value TEXT);
 INSERT INTO coreinfo VALUES('schemaversion','32');
 CREATE TABLE quasseluser(userid INTEGER,username TEXT);
 CREATE TABLE network(networkid INTEGER,userid INTEGER,networkname TEXT);
 CREATE TABLE buffer(bufferid INTEGER,userid INTEGER,networkid INTEGER,buffername TEXT,buffertype INTEGER,lastseenmsgid INTEGER);
 CREATE TABLE sender(senderid INTEGER,sender TEXT);
 CREATE TABLE backlog(messageid INTEGER,time INTEGER,bufferid INTEGER,type INTEGER,flags INTEGER,senderid INTEGER,senderprefixes TEXT,message TEXT);
 INSERT INTO quasseluser VALUES(1,'private-user');
 INSERT INTO network VALUES(2,1,'private-network');
 INSERT INTO buffer VALUES(3,1,2,'#private-room',2,100);
 INSERT INTO sender VALUES(4,'private-sender');
 INSERT INTO backlog VALUES(100,1711850399999,3,1,1,4,'@','private message'),(101,1711850400000,3,32,1,4,'','#private-room');`)
	call := func(args ...string) (string, error) {
		root := rootCommand()
		root.SetArgs(append([]string{"import-quassel", "--empty", "--json"}, args...))
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		err := root.ExecuteContext(t.Context())
		return out.String(), err
	}
	for _, args := range [][]string{{}, {"--pg-role", "offline"}, {"--pg-socket", "remote.example"}, {"--pg-database", "local"}, {"--pg-socket", "localhost", "--pg-database", "invalid"}, {"--from", file, "--pg-role", "db"}, {"--from", file, "--pg-port", "5555"}, {"--from", file, "--pg-database", "other"}, {"--from", file, "--pg-socket", "/tmp"}, {"--from", file, "--skip-events", "notice"}} {
		if _, err := call(args...); err == nil {
			t.Errorf("accepted incompatible source options: %v", args)
		}
	}
	dst := filepath.Join(t.TempDir(), "copy")
	preview, err := call("--from", file, "--skip-events", "join")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var r history.ImportReport
	if err := json.Unmarshal([]byte(preview), &r); err != nil || r.Total.Added != 1 || r.Total.Skipped != 1 || strings.Contains(preview, "private") {
		t.Fatal(preview, err)
	}
	data := t.TempDir()
	for _, name := range []string{"ivy", "ash"} {
		if _, err := runBlabbrr(t, "", "create-user", "--data-dir", data, "--username", name, "--password", "fixture-only"); err != nil {
			t.Fatal(err)
		}
	}
	if again, err := call("--from", file, "--skip-events", "join", "--data-dir", data); err != nil || again != preview {
		t.Fatalf("an empty import on a server with two users gave %q %v, want it to need no user", again, err)
	}
	copied, err := call("--from", file, "--skip-events", "join", "--output", dst)
	if runtime.GOOS == "windows" {
		checkWindowsPreviewOnly(t, dst, err)
		return
	}
	if err != nil || copied != preview {
		t.Fatal(copied, err)
	}
	if err := history.Verify(t.Context(), filepath.Join(dst, "blabbrr.db")); err != nil {
		t.Fatal(err)
	}
}
