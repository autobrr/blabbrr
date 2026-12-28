package history_test

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func privateArchive(t *testing.T) *backlog.Snapshot {
	t.Helper()
	archive, err := backlog.OpenSoju(t.Context(), backlogtest.SQLite(t, `
 CREATE TABLE User (id INTEGER PRIMARY KEY, username TEXT, nick TEXT);
 CREATE TABLE Network (id INTEGER PRIMARY KEY, user INTEGER, name TEXT,nick TEXT);
 CREATE TABLE MessageTarget (id INTEGER PRIMARY KEY,network INTEGER,target TEXT,muted INTEGER);
 CREATE TABLE Message (id INTEGER PRIMARY KEY,target INTEGER,time TEXT,raw TEXT);
 CREATE TABLE ReadReceipt (network INTEGER,target TEXT,timestamp TEXT);
 INSERT INTO User VALUES(7,'tester',NULL);
 INSERT INTO Network VALUES(110,7,'Lantern',NULL);
 INSERT INTO MessageTarget VALUES(2,110,'wren',0),(3,110,'zeph',0),(4,110,'finch',0);
 INSERT INTO Message VALUES
 (1,2,'2024-03-31T01:00:00.000Z',':wren PRIVMSG tester :oldest'),
 (2,4,'2024-03-31T01:00:06.000Z',':finch PRIVMSG tester :between'),
 (3,3,'2024-03-31T01:00:00.000Z',':zeph PRIVMSG tester :oldest'),
 (4,4,'2024-03-31T01:00:00.000Z',':finch PRIVMSG tester :oldest');`), backlog.Selection{User: 7, Network: 110})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	return archive
}

type sojuVisits struct {
	network domain.NetworkID
	key     string
}

func (v sojuVisits) says(t *testing.T, store *history.Store, chat string, second int) {
	t.Helper()
	room, _, err := store.EnsureBuffer(t.Context(), v.network, chat, domain.BufferQuery, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(t.Context(), importedLine(room.ID, second, "live")); err != nil {
		t.Fatal(err)
	}
}

func (v sojuVisits) deletes(t *testing.T, store *history.Store, chat string, second int) {
	t.Helper()
	room, err := store.Reader().BufferNamed(t.Context(), v.network, chat)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetBufferClosed(t.Context(), room.ID, true); err != nil {
		t.Fatal(err)
	}
	mark, err := store.Reader().SojuMark(t.Context(), v.network)
	if err != nil {
		t.Fatal(err)
	}
	gone, err := store.BeginDeletion(t.Context(), room.ID, mark, 0)
	if err != nil {
		t.Fatal(err)
	}
	if reached := int64(gone.Soju.Until)/1000 - importedMoment; reached != int64(second) {
		t.Errorf("deleting %s reaches to second %d, want %d", chat, reached, second)
	}
}

func (v sojuVisits) enters(t *testing.T, store *history.Store, source string) (history.SojuMark, bool) {
	t.Helper()
	mark, marked, err := store.EnterSoju(t.Context(), v.network, source)
	if err != nil {
		t.Fatal(err)
	}
	return mark, marked
}

func (v sojuVisits) check(t *testing.T, path, source string, away bool, reaches map[string]int) {
	t.Helper()
	store, err := history.OpenWith(t.Context(), path, history.Options{KeyFile: v.key})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(context.WithoutCancel(t.Context()))
	for chat, second := range reaches {
		v.deletes(t, store, chat, second)
	}
	if !away {
		v.enters(t, store, "elsewhere")
	}
	v.says(t, store, "heron", 20)
	if _, marked := v.enters(t, store, source); !marked {
		t.Fatalf("the mark of %s is gone", source)
	}
	v.says(t, store, "ibis", 21)
	v.deletes(t, store, "heron", 1)
	v.deletes(t, store, "ibis", 21)
}

func TestAnOfflineImportKeepsWhichSojuAMessageCameFrom(t *testing.T) {
	for name, test := range map[string]struct {
		visits  []string
		source  string
		reaches map[string]int
		// between is how far finch reaches with the line that the import adds
		// between two that move.
		between int
	}{
		"on another soju": {visits: []string{"first", "second"}, source: "second", reaches: map[string]int{"wren": 7, "zeph": 1, "finch": 7, "oak": 1}, between: 7},
		"during a visit":  {visits: []string{"first", "elsewhere"}, source: "first", reaches: map[string]int{"wren": 3, "zeph": 3, "finch": 1, "oak": 3}, between: 6},
		"after a visit":   {visits: []string{"first", "elsewhere", "first"}, source: "first", reaches: map[string]int{"wren": 9, "zeph": 3, "finch": 1, "oak": 3}, between: 6},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "blabbrr.db")
			store, err := history.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "Lantern", Nick: "tester", Address: "lantern.test:6697"})
			if err != nil {
				t.Fatal(err)
			}
			v := sojuVisits{network: network.ID, key: store.KeyFilePath()}
			chats := [][]string{{"wren", "zeph", "oak"}, {"wren", "finch"}, {"wren"}}
			for i, source := range test.visits {
				if mark, marked := v.enters(t, store, source); !marked && source != "elsewhere" {
					mark.At = domain.UnixMilli((importedMoment + 1) * 1000)
					if err := store.SaveSojuMark(ctx, v.network, mark); err != nil {
						t.Fatal(err)
					}
				}
				if i == 1 {
					v.says(t, store, "finch", 5)
				}
				for _, chat := range chats[i] {
					v.says(t, store, chat, []int{3, 7, 9}[i])
				}
			}
			if err := store.Close(ctx); err != nil {
				t.Fatal(err)
			}
			away := test.visits[len(test.visits)-1] == "elsewhere"
			writes := func(options history.CopyOptions) error {
				t.Helper()
				archive := privateArchive(t)
				plan, err := history.PreviewImport(ctx, path, archive.Archive, archive, history.ImportOptions{Into: v.network, Overlap: "match"})
				if err != nil {
					t.Fatal(err)
				}
				if plan.Report.Renumbered == 0 {
					t.Fatal("the import moves no message")
				}
				_, err = plan.Write(ctx, options)
				return err
			}

			imported := maps.Clone(test.reaches)
			imported["finch"] = test.between
			target := filepath.Join(t.TempDir(), "copy.db")
			if err := writes(history.CopyOptions{Target: target}); err != nil {
				t.Fatal(err)
			}
			v.check(t, target, test.source, away, imported)

			paused := errors.New("paused")
			for stop, done := 2, false; !done; stop++ {
				target, calls := filepath.Join(t.TempDir(), "resumed.db"), 0
				pause := func() error {
					if calls++; calls == stop {
						return paused
					}
					return nil
				}
				err := writes(history.CopyOptions{Target: target, CheckSpace: func(int64) error { return pause() }, CopyFiles: func() error { done = true; return paused }})
				if !errors.Is(err, paused) {
					t.Fatalf("the import went on after a pause: %v", err)
				}
				if err := writes(history.CopyOptions{Target: target, Resume: true}); err != nil {
					t.Fatal(err)
				}
				v.check(t, target, test.source, away, imported)
			}

			unmoved := filepath.Join(t.TempDir(), "unmoved.db")
			backlogtest.Alter(t, path, "VACUUM INTO '"+unmoved+"'")
			v.check(t, unmoved, test.source, away, test.reaches)

			backlogtest.Alter(t, path, "DROP TABLE soju_marks")
			if err := writes(history.CopyOptions{Target: filepath.Join(t.TempDir(), "older.db")}); err != nil {
				t.Errorf("a database from before the marks: %v", err)
			}
		})
	}
}
