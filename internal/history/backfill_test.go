package history

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func forgetReservedIDs(tb testing.TB, db executor) {
	tb.Helper()
	if _, err := db.ExecContext(tb.Context(), `DELETE FROM reserved_ids; DELETE FROM sqlite_sequence WHERE name='message_log'`); err != nil {
		tb.Fatal(err)
	}
}

func (r rooms) addNetwork(t *testing.T, name string) domain.NetworkID {
	t.Helper()
	network, err := r.store.SaveNetwork(t.Context(), domain.NetworkConfig{Name: name, Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	return network.ID
}

func (r rooms) open(t *testing.T, network domain.NetworkID, name string) domain.BufferID {
	t.Helper()
	kind := domain.BufferQuery
	if domain.IsChannelName(name) {
		kind = domain.BufferChannel
	}
	buffer, _, err := r.store.EnsureBuffer(t.Context(), network, name, kind, false)
	if err != nil {
		t.Fatal(err)
	}
	return buffer.ID
}

func TestAddingANetworkLeavesRoomBelowItsFirstMessage(t *testing.T) {
	r := openRooms(t)
	before := r.say(t, line(r.lounge, 0, "zeph", "before"))[0].ID
	second := r.open(t, r.addNetwork(t, "second"), "#room")
	first := r.say(t, line(second, 1, "zeph", "after"))[0].ID
	if gap := first - before; gap < 200_000_000 || first > 1<<40 {
		t.Fatalf("the first message after adding a network has ID %d, %d above the one before it", first, gap)
	}
	if next := r.say(t, line(second, 2, "zeph", "again"))[0].ID; next != first+1 {
		t.Fatalf("the next message has ID %d, want %d", next, first+1)
	}
}

func TestSavingANetworkAgainReservesNothingMore(t *testing.T) {
	r := openRooms(t)
	first := r.say(t, line(r.lounge, 0, "zeph", "one"))[0].ID
	r.addNetwork(t, "testnet")
	if next := r.say(t, line(r.lounge, 1, "zeph", "two"))[0].ID; next != first+1 {
		t.Fatalf("the next message has ID %d, want %d", next, first+1)
	}
}

type backfilled struct {
	rooms
	network domain.NetworkID
}

func openReserved(t *testing.T) backfilled {
	t.Helper()
	r := openRooms(t)
	return backfilled{rooms: r, network: r.addNetwork(t, "bouncer")}
}

func (b backfilled) stage(t *testing.T, buffer domain.BufferID, from, through string, lines ...Draft) {
	t.Helper()
	state, err := b.reader.Backfill(t.Context(), b.network)
	if err != nil {
		t.Fatal(err)
	}
	if place := state.Fetched[buffer]; place.Through != from {
		t.Fatalf("the fetch stands at %q, want %q", place.Through, from)
	}
	page := BackfillPage{Buffer: buffer, After: state.Fetched[buffer], Through: through, Lines: lines}
	if err := b.store.StageBackfill(t.Context(), b.network, page); err != nil {
		t.Fatal(err)
	}
}

func endFetches(tb testing.TB, store *Store, network domain.NetworkID) (ended int) {
	tb.Helper()
	state, err := store.Reader().Backfill(tb.Context(), network)
	if err != nil {
		tb.Fatal(err)
	}
	for room, place := range state.Fetched {
		if place.Complete || state.settled() {
			continue
		}
		if err := store.StageBackfill(tb.Context(), network, BackfillPage{Buffer: room, After: place, Through: place.Through}); err != nil {
			tb.Fatal(err)
		}
		ended++
	}
	return ended
}

func (b backfilled) settle(t *testing.T) {
	t.Helper()
	endFetches(t, b.store, b.network)
	if err := b.store.SettleBackfill(t.Context(), b.network); err != nil {
		t.Fatal(err)
	}
}

func (b backfilled) place(t *testing.T) []domain.Buffer {
	t.Helper()
	var finished []domain.Buffer
	for {
		step, err := b.store.PlaceBackfill(t.Context(), b.network)
		if err != nil {
			t.Fatal(err)
		}
		finished = append(finished, step.Finished...)
		if step.Done {
			return finished
		}
	}
}

func (b backfilled) texts(t *testing.T, buffer domain.BufferID) []string {
	t.Helper()
	var texts []string
	cursor := Latest()
	for {
		page, err := b.reader.Page(t.Context(), buffer, cursor, 400)
		if err != nil {
			t.Fatal(err)
		}
		older := make([]string, len(page.Messages))
		for i, m := range page.Messages {
			older[i] = m.Text
		}
		texts = append(older, texts...)
		if !page.HasOlder {
			return texts
		}
		cursor = Before(page.Messages[0].ID)
	}
}

func TestOldMessagesArriveBelowTheFirstSavedOne(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	b.say(t, line(room, 30, "zeph", "live one"), line(room, 31, "zeph", "live two"))
	b.stage(t, room, "", "page 1", line(room, 1, "ivy", "old one"), line(room, 2, "oak", "old two"))
	b.stage(t, room, "page 1", "page 2", line(room, 3, "ivy", "old three"))
	b.settle(t)
	b.say(t, line(room, 32, "zeph", "live three"))
	b.place(t)
	want := []string{"old one", "old two", "old three", "live one", "live two", "live three"}
	if got := b.texts(t, room); !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}

func TestOldMessagesOfSeveralChatsEndInTimeOrder(t *testing.T) {
	b := openReserved(t)
	first, second := b.open(t, b.network, "#first"), b.open(t, b.network, "zeph")
	var early, late []Draft
	for minute := range 600 {
		draft := line(first, minute, "ivy", "ping "+strconv.Itoa(minute))
		draft.Highlight = true
		if minute%3 == 0 {
			draft.Buffer = second
			late = append(late, draft)
		} else {
			early = append(early, draft)
		}
	}
	b.stage(t, first, "", "end", early...)
	b.stage(t, second, "", "end", late...)
	b.settle(t)
	b.place(t)
	mentions, err := b.reader.Mentions(t.Context(), 0, 400)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := b.reader.Mentions(t.Context(), mentions[len(mentions)-1].ID, 400)
	if err != nil {
		t.Fatal(err)
	}
	mentions = append(mentions, rest...)
	if len(mentions) != 600 {
		t.Fatalf("%d mentions, want 600", len(mentions))
	}
	for i, m := range mentions {
		if want := "ping " + strconv.Itoa(599-i); m.Text != want {
			t.Fatalf("mention %d from the newest is %q, want %q", i, m.Text, want)
		}
	}
	found, err := b.reader.Search(t.Context(), SearchRequest{Text: "ping", Limit: 200})
	if err != nil || len(found.Hits) != 200 {
		t.Fatalf("search found %d lines: %v", len(found.Hits), err)
	}
	for i, m := range found.Hits {
		if want := "ping " + strconv.Itoa(599-i); m.Text != want {
			t.Fatalf("search hit %d is %q, want %q", i, m.Text, want)
		}
	}
}

func TestReconnectingClientsGetNewMessagesOnly(t *testing.T) {
	b := openReserved(t)
	seen := b.say(t, line(b.lounge, 0, "zeph", "seen before the import"))[0].ID
	third := b.open(t, b.addNetwork(t, "third"), "#third")
	room := b.open(t, b.network, "#room")
	b.stage(t, room, "", "end", line(room, 1, "ivy", "old one"), line(room, 2, "ivy", "old two"))
	b.settle(t)
	b.place(t)
	live := b.say(t, line(b.lounge, 30, "zeph", "live"), line(third, 31, "zeph", "elsewhere"))
	for _, after := range []domain.MessageID{0, seen, live[0].ID - 1} {
		want := []string{"live", "elsewhere"}
		if after == 0 {
			want = append([]string{"seen before the import"}, want...)
		}
		missed, complete, err := b.reader.Since(t.Context(), after, 10)
		if err != nil || !complete || !slices.Equal(textsOf(missed), want) {
			t.Fatalf("after %d the replay holds %q (complete %v, %v), want %q", after, textsOf(missed), complete, err, want)
		}
	}
	if missed, complete, err := b.reader.Since(t.Context(), 0, 2); err != nil || complete || len(missed) != 0 {
		t.Fatalf("a replay of three lines fits a limit of two: %q, %v, %v", textsOf(missed), complete, err)
	}
}

func textsOf(messages []domain.Message) []string {
	texts := make([]string, len(messages))
	for i, m := range messages {
		texts[i] = m.Text
	}
	return texts
}

func (b backfilled) pointsAt(t *testing.T, room domain.BufferID, reply, target string) {
	t.Helper()
	page, err := b.reader.Page(t.Context(), room, Latest(), 400)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(page.Messages, func(m domain.Message) bool { return m.Text == reply })
	if index < 0 {
		t.Fatalf("the chat lacks %q", reply)
	}
	link := page.Messages[index].Reply
	if link == nil || link.Snippet != target || link.Certainty != domain.ReplyTagged {
		t.Fatalf("%q points at %+v, want %q", reply, link, target)
	}
	around, err := b.reader.Page(t.Context(), room, Around(link.To), 400)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(around.Messages, func(m domain.Message) bool { return m.ID == link.To && m.Text == target }) {
		t.Fatalf("%q jumps to message %d, which is not %q", reply, link.To, target)
	}
}

func (b backfilled) importOffline(t *testing.T, text string, minute int, resume bool) backfilled {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "stopped.db")
	if err := copyDatabase(ctx, b.store.writer, path); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := testArchive()
	archive.Rooms[0].Name = "#room"
	lines := importFixture{{ID: 1, Draft: line(0, minute, "oak", text)}}
	plan := func() *ImportPlan {
		return previewArchive(t, path, archive, lines, ImportOptions{Into: b.network, Overlap: "match"})
	}
	target := filepath.Join(t.TempDir(), "copy.db")
	if resume {
		full := errors.New("no space")
		checks := 0
		if _, err := plan().Write(ctx, CopyOptions{Target: target, CheckSpace: func(int64) error {
			if checks++; checks == 2 {
				return full
			}
			return nil
		}}); !errors.Is(err, full) {
			t.Fatalf("the interrupted import gave %v", err)
		}
	}
	if _, err := plan().Write(ctx, CopyOptions{Target: target, Resume: resume}); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, original) {
		t.Fatal("the import changed the original database")
	}
	store, err := OpenWith(ctx, target, Options{KeyFile: b.store.KeyFilePath()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	b.store, b.reader = store, store.Reader()
	return b
}
