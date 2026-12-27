package history

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func beforeSojuMarks(t *testing.T) (db *sql.DB, upgrade func() SojuMark) {
	t.Helper()
	db, err := openWriter(dsn(filepath.Join(t.TempDir(), "history.db"), "NORMAL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE migrations(filename TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	at := slices.Index(names, "migrations/044_soju_marks.sql")
	for _, file := range names[:at] {
		if err := applyMigration(t.Context(), db, file); err != nil {
			t.Fatal(err)
		}
	}
	return db, func() SojuMark {
		t.Helper()
		if err := applyMigration(t.Context(), db, names[at]); err != nil {
			t.Fatal(err)
		}
		mark, err := sojuMark(context.WithoutCancel(t.Context()), db, 1)
		if err != nil {
			t.Fatal(err)
		}
		return mark
	}
}

func TestAnUpgradeDoubtsOnlyTheTimeInWhichMessagesWereRemoved(t *testing.T) {
	const second, minute, hour = int64(1), int64(60), int64(3600)
	now := time.Now().Unix()
	type line struct{ room, ago int64 }
	busy := []line{{1, 3 * hour}, {1, 2 * minute}, {2, 90 * second}, {1, minute}}
	for name, test := range map[string]struct {
		lines []line
		then  string
		until int64
	}{
		"nothing":                              {lines: busy},
		"the newest message":                   {lines: busy, then: `DELETE FROM message_log WHERE id=4`, until: now},
		"a chat with a later line":             {lines: busy, then: `DELETE FROM message_log WHERE buffer_id=2; DELETE FROM buffers WHERE id=2`, until: now - minute},
		"a chat whose removal is not finished": {lines: busy, then: `UPDATE buffers SET deleting=1,folded=char(0)||id WHERE id=2`, until: now - minute},
		"something long before":                {lines: append([]line{{1, 5 * hour}, {2, 4 * hour}}, busy...), then: `DELETE FROM message_log WHERE id=2`},
		"a network with reserved IDs":          {lines: busy, then: `INSERT INTO reserved_ids(network_id,first_id,last_id,lowest_id) VALUES(1,5,104,105); UPDATE sqlite_sequence SET seq=104 WHERE name='message_log'`},
		"the message before reserved IDs":      {lines: busy, then: `DELETE FROM message_log WHERE id=4; INSERT INTO reserved_ids(network_id,first_id,last_id,lowest_id) VALUES(1,5,104,105); UPDATE sqlite_sequence SET seq=104 WHERE name='message_log'`, until: now},
		"a message on reserved IDs":            {lines: busy, then: `INSERT INTO reserved_ids(network_id,first_id,last_id,lowest_id) VALUES(1,5,104,103); UPDATE sqlite_sequence SET seq=104 WHERE name='message_log'`, until: now},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db, upgrade := beforeSojuMarks(t)
			if _, err := db.ExecContext(t.Context(), `INSERT INTO networks(id,name,config) VALUES(1,'sim','{}');
 INSERT INTO buffers(id,network_id,name,folded,kind) VALUES(1,1,'#lounge','#lounge','channel'),(2,1,'wren','wren','query')`); err != nil {
				t.Fatal(err)
			}
			for i, said := range test.lines {
				at := now - said.ago
				if _, err := db.ExecContext(t.Context(), `INSERT INTO message_log(buffer_id,ts,received,kind,nick,nick_folded,text,flags) VALUES(?1,?2*1000,?2,'message','ivy','ivy','hi',?3)`, said.room, at, flagConversational); err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(t.Context(), `INSERT INTO receipt_windows(first_id,started) VALUES(?,?)`, i+1, at/300*300); err != nil {
					t.Fatal(err)
				}
			}
			if test.then != "" {
				if _, err := db.ExecContext(t.Context(), test.then); err != nil {
					t.Fatal(err)
				}
			}
			got, want := int64(upgrade().Chats.Doubt)/1000, test.until
			if want != 0 {
				want += minute
			}
			if late := got - want; want == 0 && got != 0 || late < 0 || late > 30 {
				t.Errorf("in doubt until %d, want %d", got, want)
			}
		})
	}
}

func TestOnlyAnOlderMessageShowsThatNothingWasRemoved(t *testing.T) {
	r := openRooms(t)
	saved := r.say(t, said(r.lounge, 1100, "ivy", "kept on purpose"), said(r.lounge, 1200, "ivy", "kept"), said(r.lounge, 1300, "ivy", "newest"))
	at := func(ms domain.UnixMilli) domain.UnixMilli { return saved[0].Time - 1100 + ms }
	check := func(room domain.BufferID, ms domain.UnixMilli, want bool) {
		t.Helper()
		if got, err := r.reader.KeptSince(t.Context(), room, at(ms)); err != nil || got != want {
			t.Errorf("conversation %d from %d: %v, %v", room, ms, got, err)
		}
	}
	check(r.lounge, 1100, false)
	check(r.lounge, 1101, true)
	check(r.help, 1400, false)
	if _, err := r.store.writer.ExecContext(t.Context(), `UPDATE buffers SET expired_through=? WHERE id=?`, saved[1].ID, r.lounge); err != nil {
		t.Fatal(err)
	}
	check(r.lounge, 1300, false)
	check(r.lounge, 1301, true)
	network, err := r.reader.BufferMeta(t.Context(), r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := r.store.EnsureBuffer(t.Context(), network.Network, domain.ServerBufferName, domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	check(server.ID, 1100, true)
}
