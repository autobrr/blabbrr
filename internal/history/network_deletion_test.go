package history

import (
	"bufio"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (r rooms) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.store.writer.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(query, err)
	}
	return n
}

// holder returns the row that owns the conversations of removed networks.
func (r rooms) holder(t *testing.T) domain.NetworkID {
	t.Helper()
	return domain.NetworkID(r.count(t, `SELECT id FROM networks WHERE name=`+removedNetworks))
}

// fillNetwork gives a network everything a removal has to reach: credentials,
// rules, compressed and loose history in every kind of conversation, and a
// conversation that was already being deleted.
func fillNetwork(t *testing.T, r rooms) (domain.Network, domain.BufferID) {
	t.Helper()
	ctx := t.Context()
	networks, err := r.store.Networks(ctx)
	if err != nil || len(networks) != 1 {
		t.Fatal(networks, err)
	}
	network := networks[0]
	network.Config.Channels = []domain.ChannelConfig{{Name: "#lounge"}}
	network.Config.Pins = []string{"pinned-certificate"}
	network.Config.Secrets = domain.NetworkSecrets{AccountPassword: "account-password", ServerPassword: "server-password", ChannelKeys: map[string]string{"#lounge": "channel-key"}}
	if err := r.store.UpdateNetwork(ctx, network, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `INSERT INTO autobrr_grants (network_id,verifier,channels) VALUES (?,zeroblob(32),'["#lounge"]')`, network.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TABLE network_keys (network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE, secret TEXT);
 INSERT INTO network_keys VALUES (?,'sealed')`, network.ID); err != nil {
		t.Fatal(err)
	}
	friend, _, err := r.store.EnsureBuffer(ctx, network.ID, "ivy", domain.BufferQuery, false)
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := r.store.EnsureBuffer(ctx, network.ID, domain.ServerBufferName, domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	var drafts []Draft
	for i := range 700 {
		d := line(r.lounge, i, "ivy", fmt.Sprintf("lounge secret %03d", i))
		d.Highlight = i%50 == 0
		drafts = append(drafts, d, line(friend.ID, i, "ivy", fmt.Sprintf("private secret %03d", i)))
	}
	drafts[0].ClientTag = "old-send"
	drafts = append(drafts, line(server.ID, 701, "", "server secret"), line(r.help, 702, "ivy", "help secret"))
	stored := r.say(t, drafts...)
	sealForTest(t, r, r.lounge, stored[1000].ID)
	if r.count(t, `SELECT count(*) FROM history_blocks`) < 2 {
		t.Fatal("fixture not compressed")
	}
	if err := r.store.Bookmark(ctx, stored[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetRetention(ctx, RetentionChange{Network: network.ID, Rule: &Retention{Days: 30}}, 0, firstMoment); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.SetLogging(ctx, LoggingChange{Network: network.ID, Rule: EventRule{"join": "skip"}}); err != nil {
		t.Fatal(err)
	}
	r.closeChannel(t, r.help)
	if _, err := r.store.BeginDeletion(ctx, r.help); err != nil {
		t.Fatal(err)
	}
	return network, friend.ID
}

func TestADeletedNetworkIsGoneBeforeItsHistoryIs(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	network, friend := fillNetwork(t, r)
	messages := r.count(t, `SELECT count(*) FROM message_log`)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `SELECT count(*) FROM message_log`); n != messages {
		t.Fatalf("the first transaction removed %d messages, so it grows with the history", messages-n)
	}

	for what, query := range map[string]string{
		"settings":       `SELECT count(*) FROM networks WHERE id=?`,
		"autobrr access": `SELECT count(*) FROM autobrr_grants WHERE network_id=?`,
		"later table":    `SELECT count(*) FROM network_keys WHERE network_id=?`,
	} {
		if n := r.count(t, query, network.ID); n != 0 {
			t.Fatal("kept the", what, "of the network")
		}
	}
	var kept string
	if err := r.store.writer.QueryRowContext(ctx, `SELECT group_concat(config) FROM networks`).Scan(&kept); err != nil || kept != removedNetworksConfig {
		t.Fatal("kept settings of the network:", kept, err)
	}
	if sealed, err := sealedValues(ctx, r.store.writer); err != nil || len(sealed) != 0 {
		t.Fatal("kept credentials:", sealed, err)
	}

	empty := func(stage string) {
		t.Helper()
		networks, err := r.store.Networks(ctx)
		if err != nil || len(networks) != 0 {
			t.Fatal(stage, "listed", networks, err)
		}
		buffers, err := r.reader.Buffers(ctx)
		if err != nil || len(buffers) != 0 {
			t.Fatal(stage, "listed", buffers, err)
		}
		if id, open, err := r.reader.OpenQuery(ctx, network.ID, "ivy"); err != nil || open {
			t.Fatal(stage, "kept the private chat open", id, err)
		}
		if name, err := r.reader.BufferName(ctx, network.ID, "#lounge"); err != nil || name != "" {
			t.Fatal(stage, "found", name, err)
		}
		if active, err := r.reader.Active(ctx, network.ID, 0, domain.UnixMilli(newestPossibleID), 100, true); err != nil || len(active) != 0 {
			t.Fatal(stage, "listed activity for IRC clients", active, err)
		}
		for _, text := range []string{"lounge secret 001", "lounge secret 650", "private secret 300", "server secret", "help secret"} {
			if hits := archiveHits(t, r, SearchRequest{Text: text, Limit: 40}); len(hits) != 0 {
				t.Fatal(stage, "found", text)
			}
		}
		if n, err := r.reader.UnreadMentions(ctx); err != nil || n != 0 {
			t.Fatal(stage, "counted", n, "unread mentions", err)
		}
		if mentions, err := r.reader.Mentions(ctx, 0, 100); err != nil || len(mentions) != 0 {
			t.Fatal(stage, "listed", len(mentions), "mentions", err)
		}
		if bookmarks, err := r.reader.Bookmarks(ctx); err != nil || len(bookmarks) != 0 {
			t.Fatal(stage, "listed bookmarks", bookmarks, err)
		}
		if replay, _, err := r.reader.Since(ctx, 0, 5000); err != nil || len(replay) != 0 {
			t.Fatal(stage, "replayed", len(replay), err)
		}
		if sent, err := r.reader.ByClientTag(ctx, "old-send"); err != nil || len(sent) != 0 {
			t.Fatal(stage, "matched an old send", err)
		}
		report, err := r.reader.Storage(ctx, nil)
		if err != nil || len(report.Networks) != 0 || len(report.Rooms) != 0 || len(report.Logging.Networks) != 0 {
			t.Fatal(stage, "reported", report.Networks, report.Rooms, report.Logging, err)
		}
		if due, err := r.reader.Due(ctx, time.Now().AddDate(10, 0, 0)); err != nil || len(due) != 0 {
			t.Fatal(stage, "planned expiry of", len(due), "conversations", err)
		}
	}
	empty("hidden")
	for _, room := range []domain.BufferID{r.lounge, friend} {
		if _, err := r.reader.Page(ctx, room, Latest(), 50); !errors.Is(err, ErrNotFound) {
			t.Fatal("paged a conversation of the network:", err)
		}
	}
	if err := r.store.DeleteNetwork(ctx, network.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted it twice:", err)
	}
	if err := r.store.DeleteNetwork(ctx, r.holder(t)); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted the row that holds removed conversations:", err)
	}

	if steps := r.deleteAll(t); steps < 10 {
		t.Fatal("removed the history in", steps, "steps")
	}
	empty("removed")
	for _, table := range []string{"networks", "buffers", "message_log", "history_blocks", "messages_plain", "messages_fts_docsize"} {
		if table == "messages_plain" && r.count(t, `SELECT count(*) FROM sqlite_schema WHERE name='messages_plain'`) == 0 {
			continue
		}
		if n := r.count(t, `SELECT count(*) FROM `+table); n != 0 {
			t.Fatal("left", n, "rows in", table)
		}
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestAddingADeletedNetworkAgainStartsEmptyAndKeepsItsNewHistory(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	network, _ := fillNetwork(t, r)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	again, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: network.Config.Name, Address: network.Config.Address, Nick: "reader"})
	if err != nil || again.ID == network.ID || again.ID == r.holder(t) {
		t.Fatal(again, err)
	}
	networks, err := r.store.Networks(ctx)
	if err != nil || len(networks) != 1 || networks[0].ID != again.ID || networks[0].Config.Secrets.AccountPassword != "" {
		t.Fatal(networks, err)
	}
	lounge, created, err := r.store.EnsureBuffer(ctx, again.ID, "#lounge", domain.BufferChannel, false)
	if err != nil || !created || lounge.ID == r.lounge || lounge.Newest != 0 {
		t.Fatal(lounge, created, err)
	}
	r.say(t, line(lounge.ID, 800, "ivy", "lounge secret kept"))
	if _, err := r.store.DeleteStep(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.DeleteNetwork(ctx, again.ID); err != nil {
		t.Fatal("removed a second network while the first was being removed:", err)
	}
	if n := r.count(t, `SELECT count(DISTINCT network_id) FROM buffers`); n != 1 || r.holder(t) == 0 {
		t.Fatal("two removals keep their conversations in", n, "rows")
	}
	third, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: network.Config.Name, Address: network.Config.Address, Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	lounge, _, err = r.store.EnsureBuffer(ctx, third.ID, "#lounge", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	r.say(t, line(lounge.ID, 801, "ivy", "lounge secret kept"))
	r.deleteAll(t)
	page, err := r.reader.Page(ctx, lounge.ID, Latest(), 50)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "lounge secret kept" || page.HasOlder {
		t.Fatal(page, err)
	}
	if hits := archiveHits(t, r, SearchRequest{Text: "secret", Limit: 40}); len(hits) != 1 {
		t.Fatal("search found", len(hits), "lines, want the new one")
	}
	if networks, err := r.store.Networks(ctx); err != nil || len(networks) != 1 || networks[0].ID != third.ID {
		t.Fatal(networks, err)
	}
}

func TestABackupDuringANetworkDeletionIsSoundAndFinishesTheDeletion(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	r := openRoomsAt(t, path)
	network, _ := fillNetwork(t, r)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.DeleteStep(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Offline(ctx, path, r.store.KeyFilePath(), nil, func(ctx context.Context, batch *Batch) error {
		names, err := batch.NetworkNames(ctx)
		if len(names) != 0 {
			t.Errorf("an import sees the networks %q", names)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "copy.db")
	if err := Backup(ctx, path, copied, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenWith(ctx, copied, Options{KeyFile: r.store.KeyFilePath()})
	if err != nil {
		t.Fatal(err)
	}
	r = rooms{store: restored, reader: restored.Reader()}
	r.deleteAll(t)
	if n := r.count(t, `SELECT (SELECT count(*) FROM networks)+(SELECT count(*) FROM buffers)+(SELECT count(*) FROM message_log)`); n != 0 {
		t.Fatal("left", n, "rows")
	}
	if err := restored.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// An earlier version of blabbrr knows nothing about the row, so 0 would mean
// every network to it, and it lets you edit or remove the row.
func TestAnEarlierVersionSeesTheRemovedNetworksAsAnOrdinaryNetwork(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	network, _ := fillNetwork(t, r)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	holder := r.holder(t)
	if holder <= network.ID {
		t.Fatal("the row has the ID", holder)
	}
	edited, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	edited.ID, edited.Config.Name = holder, "Removed networks"
	if err := r.store.UpdateNetwork(ctx, edited, ""); err != nil {
		t.Fatal(err)
	}
	if networks, err := r.store.Networks(ctx); err != nil || len(networks) != 2 {
		t.Fatal("hides a network that was saved with an ordinary name:", networks, err)
	}
	r.deleteAll(t)
	if networks, err := r.store.Networks(ctx); err != nil || len(networks) != 2 {
		t.Fatal("removed a network that was saved with an ordinary name:", networks, err)
	}
}

func TestNoNameOfANetworkCollidesWithTheRemovedNetworks(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	for _, name := range []string{"\x00", "Removed networks"} {
		if _, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: name, Disabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	networks, err := r.store.Networks(ctx)
	if err != nil || len(networks) != 3 {
		t.Fatal(networks, err)
	}
	for _, network := range networks {
		if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
			t.Fatalf("remove %q: %v", network.Config.Name, err)
		}
	}
	r.deleteAll(t)
	if n := r.count(t, `SELECT count(*) FROM networks`); n != 0 {
		t.Fatal("left", n, "networks")
	}
}

func TestReconnectingDuringANetworkDeletionReplaysWhatWasMissed(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	kept, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "kept", Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	room, _, err := r.store.EnsureBuffer(ctx, kept.ID, "#kept", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	stored := r.say(t, line(room.ID, 0, "ivy", "seen"), line(r.lounge, 1, "ivy", "expired"), line(room.ID, 2, "ivy", "missed"))
	if _, err := r.store.writer.ExecContext(ctx, `UPDATE buffers SET expired_through=? WHERE id=?`, stored[1].ID, r.lounge); err != nil {
		t.Fatal(err)
	}
	if _, complete, err := r.reader.Since(ctx, stored[0].ID, 20); err != nil || complete {
		t.Fatal("replayed past expired history:", err)
	}
	networks, err := r.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.DeleteNetwork(ctx, networks[0].ID); err != nil {
		t.Fatal(err)
	}
	missed, complete, err := r.reader.Since(ctx, stored[0].ID, 20)
	if err != nil || !complete || len(missed) != 1 || missed[0].ID != stored[2].ID {
		t.Fatal("asked for a reload instead of the missed line:", missed, complete, err)
	}
}

func TestOpeningHidesWhatAnEarlierVersionAddedToTheRemovedNetworks(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	r := openRoomsAt(t, path)
	network, _ := fillNetwork(t, r)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	added, _, err := r.store.EnsureBuffer(ctx, r.holder(t), domain.ServerBufferName, domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	r.say(t, line(added.ID, 900, "", "earlier version"))
	holder := r.holder(t)
	if err := r.store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewImport(ctx, path, testArchive(), archiveRows(6), ImportOptions{Into: holder}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("an import into the row that holds removed conversations gave", err)
	}
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
	r = rooms{store: store, reader: store.Reader()}
	if buffers, err := r.reader.Buffers(ctx); err != nil || len(buffers) != 0 {
		t.Fatal("listed", buffers, err)
	}
	if hits := archiveHits(t, r, SearchRequest{Text: "earlier version", Limit: 40}); len(hits) != 0 {
		t.Fatal("found", hits)
	}
	r.deleteAll(t)
	if n := r.count(t, `SELECT (SELECT count(*) FROM networks)+(SELECT count(*) FROM buffers)+(SELECT count(*) FROM message_log)`); n != 0 {
		t.Fatal("left", n, "rows")
	}
	if err := verifyIndexes(ctx, store.writer); err != nil {
		t.Fatal(err)
	}
}

func TestOpeningKeepsHistoryThatAnEarlierVersionImportedIntoTheRemovedNetworks(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path, target := filepath.Join(dir, "history.db"), filepath.Join(dir, "imported.db")
	r := openRoomsAt(t, path)
	network, _ := fillNetwork(t, r)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	holder := r.holder(t)
	if _, err := r.store.writer.ExecContext(ctx, `UPDATE networks SET event_logging='{"join":"skip"}' WHERE id=?`, holder); err != nil {
		t.Fatal(err)
	}
	if logging, err := r.reader.Logging(ctx); err != nil || len(logging.Networks) != 0 {
		t.Fatal("listed the event rule of the removed networks:", logging.Networks, err)
	}
	if err := r.store.OrderBuffers(ctx, r.lounge, domain.BuffersOrdered{Buffers: []domain.BufferID{r.lounge}}); !errors.Is(err, ErrNotFound) {
		t.Fatal("placing a removed conversation gave", err)
	}
	rename := func(store *Store, name any) {
		t.Helper()
		if _, err := store.writer.ExecContext(ctx, `UPDATE networks SET name=? WHERE id=?`, name, holder); err != nil {
			t.Fatal(err)
		}
	}
	// An earlier version reads the name as text and accepts the row.
	rename(r.store, "Removed networks")
	if err := r.store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	plan, err := PreviewImport(ctx, path, testArchive(), archiveRows(6), ImportOptions{Into: holder})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Write(ctx, CopyOptions{Target: target}); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	rename(store, []byte("Removed networks"))
	if _, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "Removed networks 1", Address: "127.0.0.1:1", Nick: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}

	store, err = Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.WithoutCancel(ctx)) })
	r = rooms{store: store, reader: store.Reader()}
	r.deleteAll(t)
	networks, err := store.Networks(ctx)
	if i := slices.IndexFunc(networks, func(n domain.Network) bool { return n.ID == holder }); err != nil || len(networks) != 2 || i < 0 ||
		!networks[i].Config.Disabled || networks[i].Config.Name != "Removed networks 2" {
		t.Fatalf("networks %+v (%v)", networks, err)
	}
	if n := r.count(t, `SELECT count(*) FROM message_log`); n != 6 {
		t.Fatal("kept", n, "messages, want the 6 imported ones")
	}
	if err := verifyIndexes(ctx, store.writer); err != nil {
		t.Fatal(err)
	}
}

const (
	killedDeletion = "BLABBRR__TEST_KILLED_DELETION"
	insideStep     = "inside a step"
)

func TestANetworkDeletionKilledInsideAStepFinishesAfterTheRestart(t *testing.T) {
	ctx := t.Context()
	if os.Getenv(killedDeletion) != "" {
		removed := 0
		if err := sqlite.RegisterScalarFunction("hold_the_step", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			if removed++; removed == 300 {
				_, _ = os.Stdout.WriteString(insideStep + "\n")
				select {}
			}
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		store, err := Open(ctx, "history.db")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.writer.ExecContext(ctx, `CREATE TEMP TRIGGER hold AFTER DELETE ON main.message_log BEGIN SELECT hold_the_step(); END`); err != nil {
			t.Fatal(err)
		}
		for more := true; more; {
			if more, err = store.DeleteStep(ctx); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatal("the deletion ended before the kill")
	}
	if testing.Short() {
		t.Skip("kills a child process")
	}
	path := filepath.Join(t.TempDir(), "history.db")
	r := openRoomsAt(t, path)
	network, _ := fillNetwork(t, r)
	if err := r.store.DeleteNetwork(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	before := r.count(t, `SELECT count(*) FROM message_log`)
	if err := r.store.Close(ctx); err != nil {
		t.Fatal(err)
	}

	limited, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	child := exec.CommandContext(limited, os.Args[0], "-test.run=^"+t.Name()+"$") //nolint:gosec // G204: the test runs its own binary again
	child.Env = append(os.Environ(), killedDeletion+"=1")
	child.Dir = filepath.Dir(path)
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	reached := false
	var said strings.Builder
	for lines := bufio.NewScanner(output); !reached && lines.Scan(); {
		reached = lines.Text() == insideStep
		said.WriteString(lines.Text() + "\n")
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil || !reached {
		t.Fatal("the child was not killed inside a step:", err, said.String())
	}

	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	r = rooms{store: store, reader: store.Reader()}
	left := r.count(t, `SELECT count(*) FROM message_log`)
	if left <= before-300 || left >= before {
		t.Fatalf("%d of %d messages left after the kill, want the finished steps kept and the last one undone", left, before)
	}
	if err := verifyIndexes(ctx, store.writer); err != nil {
		t.Fatal(err)
	}
	if buffers, err := r.reader.Buffers(ctx); err != nil || len(buffers) != 0 {
		t.Fatal("listed", buffers, err)
	}
	r.deleteAll(t)
	if n := r.count(t, `SELECT (SELECT count(*) FROM networks)+(SELECT count(*) FROM buffers)+(SELECT count(*) FROM message_log)`); n != 0 {
		t.Fatal("left", n, "rows")
	}
	if err := verifyIndexes(ctx, store.writer); err != nil {
		t.Fatal(err)
	}
}
