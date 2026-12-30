package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type bulkTarget interface {
	AddNetwork(context.Context, domain.NetworkConfig) (domain.NetworkID, error)
	AddBuffer(context.Context, BufferDraft) (domain.BufferID, error)
}

func bulkRooms(ctx context.Context, target bulkTarget, network string) ([]domain.BufferID, error) {
	id, err := target.AddNetwork(ctx, domain.NetworkConfig{Name: network, Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		return nil, err
	}
	var rooms []domain.BufferID
	for _, name := range []string{"#busy", "#quiet", "#empty"} {
		room, err := target.AddBuffer(ctx, BufferDraft{Network: id, Name: name, Kind: domain.BufferChannel})
		if err != nil {
			return nil, err
		}
		rooms = append(rooms, room)
	}
	return rooms, nil
}

func bulkDraft(rooms []domain.BufferID, i int) Draft {
	draft := line(rooms[0], i/60, fmt.Sprintf("Writer%d", i%5), fmt.Sprintf("message number %d about the harbour lights", i))
	switch {
	case i%50 == 0:
		draft.Buffer = rooms[1]
	case i%7 == 0:
		draft.Kind, draft.Text = domain.KindJoin, ""
	case i%11 == 0:
		draft.Text = "https://example.test/" + strconv.Itoa(i)
		draft.Role = domain.RoleOp
	case i%13 == 0:
		draft.Style = []domain.Span{{Text: draft.Text, Bold: true}}
	case i%17 == 0:
		draft.Highlight = true
	}
	return draft
}

func bulkImport(ctx context.Context, path, network string, count, unread int, options BulkOptions) error {
	options.Path = path
	return BulkImport(ctx, options, func(ctx context.Context, bulk *Bulk) error {
		if err := bulk.Begin(ctx, int64(count), int64(count)*40); err != nil {
			return err
		}
		rooms, err := bulkRooms(ctx, bulk, network)
		if err != nil {
			return err
		}
		plan := BulkPlan{Lines: map[domain.BufferID]int64{rooms[0]: 0, rooms[1]: 0}, Nicks: make(map[string]int64)}
		for i := range count {
			draft := bulkDraft(rooms, i)
			plan.Lines[draft.Buffer]++
			plan.Nicks[draft.Nick]++
		}
		return bulk.Load(ctx, plan, func(_ context.Context, emit func(BulkLine) error) error {
			for i := range count {
				row, err := NewBulkLine(bulkDraft(rooms, i), i >= unread)
				if err != nil {
					return err
				}
				if err := emit(row); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

func savedConversations(t *testing.T, path, network string) map[string][]domain.Message {
	t.Helper()
	ctx := t.Context()
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	networks, err := store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	buffers, err := store.Reader().Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := make(map[string][]domain.Message)
	for _, buffer := range buffers {
		for _, each := range networks {
			if each.ID != buffer.Network || each.Config.Name != network {
				continue
			}
			var lines []domain.Message
			for position := Latest(); ; {
				page, err := store.Reader().Page(ctx, buffer.ID, position, 200)
				if err != nil {
					t.Fatal(err)
				}
				if len(page.Messages) == 0 {
					break
				}
				lines = append(page.Messages, lines...)
				position = Before(page.Messages[0].ID)
			}
			for i := range lines {
				lines[i].ID, lines[i].Buffer = 0, 0
			}
			saved[buffer.Name] = lines
		}
	}
	return saved
}

func searchAll(t *testing.T, store *Store, text string) int {
	t.Helper()
	found := 0
	for request := (SearchRequest{Text: text, Limit: 10}); ; {
		result, err := store.Reader().Search(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		found += len(result.Hits)
		if result.Next == 0 {
			return found
		}
		request.Before = result.Next
	}
}

func TestBulkImportMatchesTheOfflineBatch(t *testing.T) {
	const count = 3000
	ctx := t.Context()
	dir := t.TempDir()
	expected := filepath.Join(dir, "offline.db")
	if err := Offline(ctx, expected, "", nil, func(ctx context.Context, batch *Batch) error {
		rooms, err := bulkRooms(ctx, batch, "harbor")
		if err != nil {
			return err
		}
		for i := range count {
			if err := batch.Append(ctx, bulkDraft(rooms, i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := savedConversations(t, expected, "harbor")
	if len(want["#busy"]) < 2900 || len(want["#quiet"]) != 60 {
		t.Fatalf("the offline batch kept %d and %d messages", len(want["#busy"]), len(want["#quiet"]))
	}
	for name, compression := range map[string]*CompactOptions{
		"plain":      nil,
		"compressed": {All: true, Days: 1, Recent: 20},
		"announce":   {Days: 1, Recent: 20, AnnounceSource: func(string, string) string { return "" }},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bulk.db")
			for _, network := range []string{"harbor", "second", "third"} {
				if err := bulkImport(ctx, path, network, count, count, BulkOptions{Compression: compression, Workers: 2}); err != nil {
					t.Fatal(err)
				}
				if got := savedConversations(t, path, network); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s differs from the offline batch", network)
				}
			}
			if err := Verify(ctx, path); err != nil {
				t.Fatal(err)
			}
			store, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close(ctx)
			var blocks int
			if err := store.reader.QueryRowContext(ctx, "SELECT count(*) FROM history_blocks").Scan(&blocks); err != nil || (blocks > 0) != (name == "compressed") {
				t.Fatalf("%d compressed blocks: %v", blocks, err)
			}
			if found := searchAll(t, store, "number 1234 about"); found != 3 {
				t.Fatalf("found %d messages, want one per network", found)
			}
			rooms, err := store.Reader().Buffers(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, room := range rooms {
				if room.Unread != 0 || room.ReadUpTo != room.Newest {
					t.Fatalf("%s arrived unread", room.Name)
				}
			}
			if _, err := store.Append(ctx, line(rooms[0].ID, 99999, "Writer1", "a live message afterwards")); err != nil {
				t.Fatal(err)
			}
			if found := searchAll(t, store, "live message afterwards"); found != 1 {
				t.Fatalf("found %d live messages", found)
			}
		})
	}
}

func TestBulkImportJoinsHistoryAndSpansGroups(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	for i := range 100 {
		r.say(t, line(r.lounge, i, "Writer1", fmt.Sprintf("kept message %d", i)))
	}
	path := filepath.Join(t.TempDir(), "history.db")
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		t.Fatal(err)
	}
	before := savedConversations(t, path, "testnet")
	const count = blockSpan + 5000
	if err := bulkImport(ctx, path, "harbor", count, count-10, BulkOptions{Compression: &CompactOptions{All: true, Days: 1, Recent: 100}, Workers: 4}); err != nil {
		t.Fatal(err)
	}
	if after := savedConversations(t, path, "testnet"); !reflect.DeepEqual(after, before) {
		t.Fatal("the import changed saved messages")
	}
	if err := Verify(ctx, path); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	var stored, groups, queued int
	if err := store.reader.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM message_log),(SELECT count(*) FROM history_block_filters),(SELECT count(*) FROM history_group_queue)`).Scan(&stored, &groups, &queued); err != nil {
		t.Fatal(err)
	}
	if stored != count+100 || groups != 2 || queued != 0 {
		t.Fatalf("stored %d messages with %d search groups and %d waiting", stored, groups, queued)
	}
	buffers, err := store.Reader().Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unread := 0
	for _, buffer := range buffers {
		if buffer.Name == "#busy" {
			unread = buffer.Unread
		}
	}
	if unread == 0 || unread > 10 {
		t.Fatalf("%d unread messages", unread)
	}
}

func TestBulkImportLeavesTheOriginalWhenItFails(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	if err := bulkImport(ctx, path, "first", 500, 500, BulkOptions{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	want := savedConversations(t, path, "first")
	full := errors.New("no space")
	for allowed := range 2 {
		calls := 0
		err := bulkImport(ctx, path, "second", 500, 500, BulkOptions{Workers: 2, CheckSpace: func(ImportSpace) error {
			if calls++; calls > allowed {
				return full
			}
			return nil
		}})
		if !errors.Is(err, full) {
			t.Fatalf("import without space gave %v", err)
		}
	}
	stopped, cancel := context.WithCancel(ctx)
	err := bulkImport(stopped, path, "second", 500, 500, BulkOptions{Workers: 2, Indexing: func(int, int) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled import gave %v", err)
	}
	if err := os.MkdirAll(filepath.Join(path+".import", "leftover"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := savedConversations(t, path, "second"); len(got) != 0 {
		t.Fatal("a failed import added a network")
	}
	if got := savedConversations(t, path, "first"); !reflect.DeepEqual(got, want) {
		t.Fatal("a failed import changed the database")
	}
	if err := bulkImport(ctx, path, "second", 500, 500, BulkOptions{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".import"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the import folder is still there: %v", err)
	}
}

func TestBulkImportKeepsFilePermissionsAndTheLock(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := bulkImport(ctx, path, "first", 10, 10, BulkOptions{}); !errors.Is(err, ErrInUse) {
		t.Fatalf("import beside a running server gave %v", err)
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o600)
	mode |= 0o040
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	if err := bulkImport(ctx, path, "first", 10, 10, BulkOptions{Indexing: func(done, _ int) {
		if done > 0 {
			return
		}
		if other, err := Open(ctx, path); !errors.Is(err, ErrInUse) {
			if err == nil {
				err = other.Close(ctx)
			}
			t.Errorf("a server started during the import: %v", err)
		}
	}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != mode {
		t.Fatalf("mode %v: %v", info.Mode(), err)
	}
}

func TestBulkImportRefusesADatabaseThatWasJustReplaced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not replace a database that another process has open")
	}
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	if err := bulkImport(ctx, path, "original", 10, 10, BulkOptions{}); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	started := false
	if err := bulkImport(ctx, path, "first", 10, 10, BulkOptions{Indexing: func(done, total int) {
		if started || done != total-1 {
			return
		}
		started = true
		go func() {
			err := bulkImport(ctx, path, "second", 10, 10, BulkOptions{})
			select {
			case second <- err:
			case <-ctx.Done():
			}
		}()
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
		}
	}}); err != nil {
		t.Fatal(err)
	}
	if !started {
		t.Fatal("the second import never started")
	}
	if err := <-second; !errors.Is(err, ErrReplaced) {
		t.Fatalf("the second import gave %v", err)
	}
	if len(savedConversations(t, path, "first")) == 0 {
		t.Fatal("the second import removed the first")
	}
	if err := bulkImport(ctx, path, "second", 10, 10, BulkOptions{}); err != nil {
		t.Fatal(err)
	}
}
