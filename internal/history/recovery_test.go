package history

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestVerifiedCopyRestoresMixedHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	target := filepath.Join(t.TempDir(), "snug.db")
	if err := Offline(ctx, path, "", nil, func(ctx context.Context, b *Batch) error {
		network, err := b.AddNetwork(ctx, domain.NetworkConfig{Name: "private-network", Address: "127.0.0.1:1", Disabled: true})
		if err != nil {
			return err
		}
		room, err := b.AddBuffer(ctx, BufferDraft{Network: network, Name: "#quiet", Kind: domain.BufferChannel})
		if err != nil {
			return err
		}
		if err := b.Append(ctx, Draft{Buffer: room, Time: 1, Kind: domain.KindMessage, Nick: "elm", Text: "private text"}); err != nil {
			return err
		}
		return b.Append(ctx, Draft{Buffer: room, Time: 2, Kind: domain.KindPart, Nick: "elm", Text: "private event"})
	}); err != nil {
		t.Fatal(err)
	}

	if err := Backup(ctx, path, target, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close(context.WithoutCancel(ctx))
	result, err := restored.Reader().Search(ctx, SearchRequest{Text: "private", Limit: 20})
	if err != nil || len(result.Hits) != 1 || result.Hits[0].ID != 1 {
		t.Fatalf("search %+v %v", result, err)
	}
	if head, err := restored.Reader().Head(ctx); err != nil || head != 2 {
		t.Fatalf("lost head %d %v", head, err)
	}
}

func TestVerifyDetectsMissingPostings(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	forgetReservedIDs(t, store.writer)
	room, _, err := store.EnsureBuffer(ctx, network.ID, "#feed", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, line(room.ID, 1, "elm", "restored post")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `INSERT INTO messages_fts(messages_fts,rowid,text) SELECT 'delete',id,text FROM message_log`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Verify(ctx, path); err == nil {
		t.Fatal("verified a missing search posting")
	}
}

func TestLegacyVerificationChecksOnlySearchableMessagesWithoutUpgrading(t *testing.T) {
	ctx := t.Context()
	path, db := openPreviousHistory(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO networks(id,name,config) VALUES(1,'local','{}');
 INSERT INTO buffers(id,network_id,name,folded,kind) VALUES(1,1,'#lobby','#lobby','channel');
 INSERT INTO messages(buffer_id,ts,kind,nick,nick_folded,text,flags)
 VALUES(1,42,'join','sky','sky','lobby',0),(1,43,'message','sky','sky','rarecomet',8);
 INSERT INTO messages_fts(rowid,text) SELECT id,text FROM messages WHERE flags & 8 !=0`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, damage, term string
		hits               int
	}{
		{"missing", "INSERT INTO messages_fts(messages_fts,rowid,text) SELECT 'delete',id,text FROM messages WHERE id=2", "rar", 0},
		{"extra", "INSERT INTO messages_fts(rowid,text) SELECT id,text FROM messages WHERE id=1", "lob", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			backup := filepath.Join(t.TempDir(), "backup.db")
			if err := Backup(ctx, path, backup, func() error { return nil }); err != nil {
				t.Fatalf("rejected an unindexed join: %v", err)
			}
			db, err := openWriter(dsn(backup, "NORMAL"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, test.damage); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := Verify(ctx, backup); err == nil {
				t.Error("verified an old store with damaged search postings")
			}
			if err := Backup(ctx, backup, filepath.Join(t.TempDir(), "damaged.db"), func() error { return nil }); err == nil {
				t.Error("accepted a backup with damaged search postings")
			}
			db, err = openWriter(dsn(backup, "NORMAL"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var version, records, hits int
			err = db.QueryRowContext(ctx, `SELECT user_version,(SELECT count(*) FROM messages),
 (SELECT count(*) FROM messages_fts WHERE messages_fts MATCH ?) FROM pragma_user_version`, test.term).Scan(&version, &records, &hits)
			if err != nil || version != 0 || records != 2 || hits != test.hits {
				t.Fatalf("version %d, rows %d, hits %d: %v", version, records, hits, err)
			}
			if _, err := db.ExecContext(ctx, `SELECT filename FROM migrations;
 INSERT INTO messages(buffer_id,ts,kind,nick,nick_folded,text,flags) VALUES(1,44,'part','sky','sky','gone',0)`); err != nil {
				t.Fatalf("old server could not use the store: %v", err)
			}
		})
	}
}

func TestBackupRecoversCommittedMessagesFromTheWriteAheadLog(t *testing.T) {
	ctx := t.Context()
	rooms := openRooms(t)
	if _, err := rooms.store.writer.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.store.Append(ctx, line(rooms.lounge, 1, "elm", "after the checkpoint")); err != nil {
		t.Fatal(err)
	}
	stopped, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stopped.Close()
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(rooms.store.path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := stopped.WriteFile("snug.db"+suffix, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(t.TempDir(), "restored.db")
	if err := Backup(ctx, filepath.Join(stopped.Name(), "snug.db"), target, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close(context.WithoutCancel(ctx))
	result, err := restored.Reader().Search(ctx, SearchRequest{Scope: rooms.lounge, Text: "checkpoint", Limit: 20})
	if err != nil || len(result.Hits) != 1 || result.Hits[0].Text != "after the checkpoint" {
		t.Fatalf("missing committed message after recovery: %+v %v", result, err)
	}
}
