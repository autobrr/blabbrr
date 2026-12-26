package history

import (
	"context"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type rooms struct {
	store  *Store
	reader *Reader
	lounge domain.BufferID
	help   domain.BufferID
}

var firstMoment = time.Date(2026, 1, 10, 12, 0, 0, 0, time.Local)

func openRooms(t *testing.T) rooms {
	t.Helper()
	opened := openRoomsAt(t, filepath.Join(t.TempDir(), "history.db"))
	t.Cleanup(func() {
		if err := opened.store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	return opened
}

func openRoomsAt(t *testing.T, path string) rooms {
	t.Helper()
	ctx := t.Context()
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "testnet", Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	opened := rooms{store: store, reader: store.Reader()}
	for name, room := range map[string]*domain.BufferID{"#lounge": &opened.lounge, "#help": &opened.help} {
		buffer, _, err := store.EnsureBuffer(ctx, network.ID, name, domain.BufferChannel, false)
		if err != nil {
			t.Fatal(err)
		}
		*room = buffer.ID
	}
	return opened
}

func line(buffer domain.BufferID, minute int, nick, text string) Draft {
	return Draft{Buffer: buffer, Time: domain.UnixMilli(firstMoment.Add(time.Duration(minute) * time.Minute).UnixMilli()), Kind: domain.KindMessage, Nick: nick, Text: text}
}

func (r rooms) say(t *testing.T, drafts ...Draft) []domain.Message {
	t.Helper()
	stored, err := r.store.Append(t.Context(), drafts...)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func ids(messages []domain.Message) []domain.MessageID {
	out := make([]domain.MessageID, len(messages))
	for index, message := range messages {
		out[index] = message.ID
	}
	return out
}

func TestPagingShowsEveryMessageOnceInOrder(t *testing.T) {
	opened := openRooms(t)
	random := rand.New(rand.NewPCG(3, 9))
	var want []domain.MessageID
	for minute := range 600 {
		buffer := opened.lounge
		if random.IntN(3) == 0 {
			buffer = opened.help
		}
		stored := opened.say(t, line(buffer, minute, "nick"+strconv.Itoa(random.IntN(5)), "line "+strconv.Itoa(minute)))
		if buffer == opened.lounge {
			want = append(want, stored[0].ID)
		}
	}

	var backward []domain.MessageID
	cursor := Latest()
	for {
		page, err := opened.reader.Page(t.Context(), opened.lounge, cursor, 1+random.IntN(40))
		if err != nil {
			t.Fatal(err)
		}
		backward = append(ids(page.Messages), backward...)
		if !page.HasOlder {
			break
		}
		cursor = Before(page.Messages[0].ID)
	}
	if !slices.Equal(backward, want) {
		t.Fatalf("paging back gave %d messages, want the %d of the channel in order", len(backward), len(want))
	}

	var forward []domain.MessageID
	cursor = After(0)
	for {
		page, err := opened.reader.Page(t.Context(), opened.lounge, cursor, 1+random.IntN(40))
		if err != nil {
			t.Fatal(err)
		}
		forward = append(forward, ids(page.Messages)...)
		if !page.HasNewer {
			break
		}
		cursor = After(page.Messages[len(page.Messages)-1].ID)
	}
	if !slices.Equal(forward, want) {
		t.Fatalf("paging forward gave %d messages, want the %d of the channel in order", len(forward), len(want))
	}

	for _, target := range []domain.MessageID{want[0], want[len(want)/2], want[len(want)-1]} {
		page, err := opened.reader.Page(t.Context(), opened.lounge, Around(target), 30)
		if err != nil {
			t.Fatal(err)
		}
		got := ids(page.Messages)
		start := slices.Index(want, got[0])
		if !slices.Contains(got, target) || start < 0 || !slices.Equal(got, want[start:start+len(got)]) {
			t.Fatalf("the page around %d is %v, want a run of the channel that holds it", target, got)
		}
	}
}

func TestPageSaysWhatLiesBeyondIt(t *testing.T) {
	opened := openRooms(t)
	empty, err := opened.reader.Page(t.Context(), opened.lounge, Latest(), 50)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Messages == nil || len(empty.Messages) != 0 || empty.HasOlder || empty.HasNewer {
		t.Fatalf("an empty channel gave %+v, want an empty page with nothing beyond it", empty)
	}

	var stored []domain.Message
	for minute := range 10 {
		stored = append(stored, opened.say(t, line(opened.lounge, minute, "zeph", "line"))...)
	}
	later := opened.say(t, line(opened.help, 20, "zeph", "in another channel"))

	cases := []struct {
		name               string
		cursor             Cursor
		hasOlder, hasNewer bool
	}{
		{"the newest page", Latest(), true, false},
		{"the oldest page", Before(stored[4].ID), false, true},
		{"a page in the middle", After(stored[2].ID), true, true},
	}
	for _, check := range cases {
		page, err := opened.reader.Page(t.Context(), opened.lounge, check.cursor, 4)
		if err != nil {
			t.Fatal(err)
		}
		if page.HasOlder != check.hasOlder || page.HasNewer != check.hasNewer {
			t.Errorf("%s: older=%v newer=%v, want older=%v newer=%v", check.name, page.HasOlder, page.HasNewer, check.hasOlder, check.hasNewer)
		}
		if page.Head != later[0].ID {
			t.Errorf("%s: head is %d, want the newest message of the whole store, %d", check.name, page.Head, later[0].ID)
		}
	}
}

func TestMarkUnreadKeepsTheChosenLineThroughLateReads(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	stored := opened.say(t,
		line(opened.lounge, 0, "sky", "first"),
		line(opened.help, 1, "sky", "different room"),
		line(opened.lounge, 2, "sky", "read this later"),
		line(opened.lounge, 3, "sky", "last"))
	change := func(update domain.ReadChange, want domain.MessageID, unread int, version int64) {
		t.Helper()
		got, err := opened.store.SetRead(ctx, opened.lounge, update)
		if err != nil || got.ReadUpTo != want || got.Unread != unread || got.ReadVersion != version {
			t.Fatalf("read marker %+v (%v), want position %d, count %d and version %d", got, err, want, unread, version)
		}
	}
	change(domain.ReadChange{UpTo: stored[3].ID}, stored[3].ID, 0, 0)
	if _, err := opened.store.SetRead(ctx, opened.lounge, domain.ReadChange{From: stored[1].ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v for a line in another conversation", err)
	}
	change(domain.ReadChange{From: stored[2].ID}, stored[0].ID, 2, 1)
	change(domain.ReadChange{UpTo: stored[3].ID, ReadVersion: new(int64(0))}, stored[0].ID, 2, 1)
	change(domain.ReadChange{UpTo: stored[3].ID, ReadVersion: new(int64(1))}, stored[3].ID, 0, 1)
	change(domain.ReadChange{From: stored[0].ID}, 0, 3, 2)
}

func TestConversationOrder(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	home, err := r.reader.Buffer(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	direct, _, err := r.store.EnsureBuffer(ctx, home.Network, "finch", domain.BufferQuery, false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "other", Address: "127.0.0.1:2", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, _, err := r.store.EnsureBuffer(ctx, other.ID, "#help", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	verify := func(id domain.BufferID, pinned bool, position int) {
		t.Helper()
		room, err := r.reader.Buffer(ctx, id)
		if err != nil || room.Pinned != pinned || room.Position != position {
			t.Fatalf("room %d should be pinned=%t at %d, got %+v (%v)", id, pinned, position, room, err)
		}
	}
	move := func(id domain.BufferID, pinned bool, ordered ...domain.BufferID) error {
		return r.store.OrderBuffers(ctx, id, domain.BuffersOrdered{Buffers: ordered, Pinned: pinned})
	}
	if err := move(r.help, false, r.help, r.lounge); err != nil {
		t.Fatal(err)
	}
	if err := move(r.lounge, true, r.lounge); err != nil {
		t.Fatal(err)
	}
	if err := move(direct.ID, true, direct.ID); err != nil {
		t.Fatal(err)
	}
	verify(direct.ID, true, 1)
	for _, wrong := range [][]domain.BufferID{{}, {r.help}, {r.lounge, r.lounge}, {r.lounge, direct.ID}, {r.lounge, elsewhere.ID}, {r.lounge, 999}} {
		if err := move(r.lounge, false, wrong...); !errors.Is(err, ErrNotFound) {
			t.Fatalf("accepted invalid order %v: %v", wrong, err)
		}
		verify(r.lounge, true, 1)
		verify(r.help, false, 1)
	}
	if err := move(r.help, false, r.help, r.lounge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale move unpinned another room: %v", err)
	}
	if err := move(r.help, true, r.lounge, r.help); err != nil {
		t.Fatal(err)
	}
	verify(r.lounge, true, 1)
	verify(r.help, true, 2)
	if _, err := r.store.SetBufferClosed(ctx, r.help, true); err != nil {
		t.Fatal(err)
	}
	if err := move(r.lounge, true, r.help, r.lounge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moved a closed room: %v", err)
	}
	if err := move(r.lounge, false, r.lounge); err != nil {
		t.Fatal(err)
	}
	verify(r.lounge, false, 1)
}

func TestBookmarkSearch(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	stored := opened.say(t,
		line(opened.lounge, 0, "sky", "a saved message"),
		line(opened.help, 1, "leaf", "saved in another room"),
		line(opened.lounge, 2, "sky", "also in this room"))
	for _, message := range stored[:2] {
		if err := opened.store.Bookmark(ctx, message.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	find := func(query string, ids ...domain.MessageID) {
		t.Helper()
		result, err := opened.reader.Search(ctx, SearchRequest{Text: query, Limit: 20})
		if err != nil || len(result.Hits) != len(ids) {
			t.Fatalf("search %q returned %d results (%v), want %d", query, len(result.Hits), err, len(ids))
		}
		for i, hit := range result.Hits {
			if hit.ID != ids[i] || !hit.Bookmarked {
				t.Fatalf("got %+v, want saved message %d", hit, ids[i])
			}
		}
	}
	find("is:bookmark", stored[1].ID, stored[0].ID)
	find("is:bookmark from:sky saved", stored[0].ID)
	if err := opened.store.Bookmark(ctx, stored[0].ID, false); err != nil {
		t.Fatal(err)
	}
	find("is:bookmark", stored[1].ID)
	if err := opened.store.Bookmark(ctx, 9999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message: %v", err)
	}
}

func TestReadMarkerOnlyMovesForwardAndStopsAtTheNewestMessage(t *testing.T) {
	opened := openRooms(t)
	var stored []domain.Message
	for minute := range 6 {
		stored = append(stored, opened.say(t, line(opened.lounge, minute, "zeph", "line"))...)
	}
	opened.say(t, line(opened.help, 9, "zeph", "newer, in another channel"))
	newest := stored[len(stored)-1].ID

	steps := []struct {
		upTo, want domain.MessageID
		unread     int
	}{
		{stored[3].ID, stored[3].ID, 2},
		{stored[1].ID, stored[3].ID, 2},
		{newest + 500, newest, 0},
		{0, newest, 0},
	}
	for _, step := range steps {
		state, err := opened.store.SetRead(t.Context(), opened.lounge, domain.ReadChange{UpTo: step.upTo})
		if err != nil {
			t.Fatal(err)
		}
		if state.ReadUpTo != step.want || state.Unread != step.unread {
			t.Fatalf("mark read up to %d gave marker %d with %d unread, want %d with %d", step.upTo, state.ReadUpTo, state.Unread, step.want, step.unread)
		}
	}
	if _, err := opened.store.SetRead(t.Context(), 9999, domain.ReadChange{UpTo: 1}); err == nil {
		t.Fatal("marking a channel that does not exist gave no error")
	}
}

func TestUnreadCountsOnlyWhatOthersSaid(t *testing.T) {
	opened := openRooms(t)
	own := line(opened.lounge, 1, "reader", "my own line")
	own.Self = true
	joined := line(opened.lounge, 2, "zeph", "")
	joined.Kind = domain.KindJoin
	mention := line(opened.lounge, 3, "zeph", "reader: ping")
	mention.Highlight = true
	opened.say(t, own, joined, line(opened.lounge, 3, "zeph", "hello"), mention)

	buffer, err := opened.reader.Buffer(t.Context(), opened.lounge)
	if err != nil {
		t.Fatal(err)
	}
	if buffer.Unread != 2 || buffer.Mentions != 1 {
		t.Fatalf("got %d unread and %d mentions, want 2 and 1: own lines and joins do not count", buffer.Unread, buffer.Mentions)
	}
}

func TestReadingMentionsLeavesOtherLinesAndNewMentionsUnread(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	mention := line(r.help, 1, "zeph", "reader: ping")
	mention.Highlight = true
	ordinary := line(r.help, 2, "fox", "hello")
	lines := r.say(t, ordinary, mention, ordinary, mention)
	read := domain.ReadChange{MentionsUpTo: lines[2].ID, ReadVersion: new(int64(0))}
	for range 2 {
		state, err := r.store.SetRead(ctx, r.help, read)
		if err != nil || state.ReadUpTo != 0 || state.MentionsUpTo != lines[2].ID || state.Unread != 3 || state.Mentions != 1 {
			t.Fatalf("reading mentions: %+v, %v", state, err)
		}
	}
	if got, err := r.reader.UnreadMentions(ctx); err != nil || got != 1 {
		t.Fatalf("badge count %d, %v", got, err)
	}
	if got, err := r.reader.Mentions(ctx, 0, 10); err != nil || len(got) != 2 {
		t.Fatalf("mention history: %+v, %v", got, err)
	}
	if _, err := r.store.SetRead(ctx, r.help, domain.ReadChange{From: lines[1].ID}); err != nil {
		t.Fatal(err)
	}
	if state, err := r.store.SetRead(ctx, r.help, read); err != nil || state.Unread != 3 || state.Mentions != 2 {
		t.Fatalf("late read after marking unread: %+v, %v", state, err)
	}
}

func TestReadingOneMentionLeavesTheRestOfTheConversationUnread(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	mention := line(r.help, 1, "zeph", "reader: ping")
	mention.Highlight = true
	elsewhere := mention
	elsewhere.Buffer = r.lounge
	ordinary := line(r.help, 2, "fox", "hello")
	lines := r.say(t, mention, ordinary, mention, ordinary, elsewhere)
	set := func(change domain.ReadChange, unread, mentions int, read ...domain.MessageID) {
		t.Helper()
		state, err := r.store.SetRead(ctx, r.help, change)
		if err != nil || state.Unread != unread || state.Mentions != mentions || !slices.Equal(state.ReadMentions, read) {
			t.Fatalf("after %+v: %+v, %v", change, state, err)
		}
	}
	first, newest := lines[0].ID, lines[2].ID
	version := new(int64(0))
	for range 2 {
		set(domain.ReadChange{Mentions: []domain.MessageID{newest, lines[1].ID, lines[4].ID}, ReadVersion: version}, 3, 1, newest)
	}
	if got, err := r.reader.UnreadMentions(ctx); err != nil || got != 2 {
		t.Fatalf("badge count %d, %v", got, err)
	}
	for id, want := range map[domain.MessageID]bool{first: false, lines[1].ID: false, newest: true, lines[4].ID: false} {
		if got, err := r.reader.MentionRead(ctx, id); err != nil || got != want {
			t.Fatalf("mention %d read: %t, %v", id, got, err)
		}
	}
	set(domain.ReadChange{Mentions: []domain.MessageID{first}, ReadVersion: version}, 2, 0, first, newest)
	set(domain.ReadChange{From: newest}, 2, 1)
	set(domain.ReadChange{Mentions: []domain.MessageID{newest}, ReadVersion: version}, 2, 1)
	set(domain.ReadChange{Mentions: []domain.MessageID{newest}, ReadVersion: new(int64(1))}, 1, 0, newest)
}

func TestUnreadMentionsFollowsReadMarkersAndMutes(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	check := func(want int) {
		t.Helper()
		if got, err := r.reader.UnreadMentions(ctx); err != nil || got != want {
			t.Fatalf("got %d unread mentions, want %d: %v", got, want, err)
		}
	}
	check(0)
	first := line(r.help, 1, "zeph", "reader: ping")
	first.Highlight = true
	second := first
	second.Buffer = r.lounge
	stored := r.say(t, first, second, first, line(r.help, 3, "fox", "hello"))
	check(3)
	if _, err := r.store.SetRead(ctx, r.help, domain.ReadChange{UpTo: stored[0].ID}); err != nil {
		t.Fatal(err)
	}
	check(2)
	for _, mute := range []struct {
		permanent bool
		until     domain.UnixMilli
		want      int
	}{{true, 0, 1}, {false, domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli()), 1}, {false, 1, 2}} {
		if _, err := r.store.MuteBuffer(ctx, r.help, mute.permanent, mute.until); err != nil {
			t.Fatal(err)
		}
		check(mute.want)
	}
	room, err := r.reader.BufferMeta(ctx, r.help)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.MuteNetwork(ctx, room.Network, true); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestPushKeysAreMadeOnceAndDevicesOutliveAReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "push.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.KeepPushKeys(ctx, domain.PushKeys{Private: "first private", Public: "first public"})
	if err != nil {
		t.Fatal(err)
	}
	for id := range domain.UnixMilli(5) {
		device := domain.PushDevice{Endpoint: "https://push.example.invalid/" + strconv.Itoa(int(id)), P256dh: "key", Auth: "secret"}
		if err := store.SavePushDevice(ctx, device, 100+id, 3); err != nil {
			t.Fatal(err)
		}
	}
	renewed := domain.PushDevice{Endpoint: "https://push.example.invalid/2", P256dh: "new key", Auth: "new secret"}
	if err := store.SavePushDevice(ctx, renewed, 200, 3); err != nil {
		t.Fatal(err)
	}
	if err := store.DropPushDevice(ctx, "https://push.example.invalid/3", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	kept, err := reopened.KeepPushKeys(ctx, domain.PushKeys{Private: "second private", Public: "second public"})
	if err != nil {
		t.Fatal(err)
	}
	if kept != first || kept.Public != "first public" {
		t.Fatalf("the push keys changed after a reopen to %+v, so every device would stop hearing", kept)
	}
	devices, err := reopened.PushDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.PushDevice{{Endpoint: "https://push.example.invalid/4", P256dh: "key", Auth: "secret"}, renewed}
	if !slices.Equal(devices, want) {
		t.Fatalf("the devices after a reopen are %+v, want the newest ones without the dropped one: %+v", devices, want)
	}
}

func TestAppendingNothingStoresNothing(t *testing.T) {
	opened := openRooms(t)
	stored, err := opened.store.Append(t.Context())
	if err != nil || len(stored) != 0 {
		t.Fatalf("got %v, %v", stored, err)
	}
	head, err := opened.reader.Head(t.Context())
	if err != nil || head != 0 {
		t.Fatalf("head is %d, %v, want an empty store", head, err)
	}
}

func TestReplyLinks(t *testing.T) {
	opened := openRooms(t)
	tagged := line(opened.lounge, 0, "zeph", "set the category first")
	tagged.MsgID = "abc123"
	before := opened.say(t,
		tagged,
		line(opened.lounge, 1, "zeph", "then the save path follows"),
		line(opened.lounge, 2, "puff", "unrelated"),
		line(opened.help, 3, "zeph", "a line in another channel"),
	)
	first, second, elsewhere := before[0], before[1], before[3]

	reply := func(minute int, nick, text string, target ReplyTarget) Draft {
		draft := line(opened.lounge, minute, nick, text)
		draft.Reply = target
		return draft
	}
	quoted := `zeph: re "set the category..." - thanks`
	cases := []struct {
		name      string
		draft     Draft
		to        domain.MessageID
		certainty domain.ReplyCertainty
		body      string
	}{
		{"picked in the client", reply(10, "reader", quoted, ReplyTarget{ID: first.ID, Lead: len(quoted) - len("thanks")}), first.ID, domain.ReplyExplicit, "thanks"},
		{"tagged by the server", reply(11, "puff", "agreed", ReplyTarget{MsgID: "abc123"}), first.ID, domain.ReplyTagged, ""},
		{"quoted by hand", reply(12, "puff", quoted, ReplyTarget{Nick: "zeph", QuotePrefix: "set the category", Lead: len(quoted) - len("thanks")}), first.ID, domain.ReplyQuoted, "thanks"},
		{"a quote that matches no line falls back to the newest line of that nick", reply(13, "puff", `zeph: re "no such line..." - hm`, ReplyTarget{Nick: "zeph", QuotePrefix: "no such line", Lead: 5}), second.ID, domain.ReplyAddressed, ""},
		{"addressed by nick", reply(14, "puff", "ZePH: thanks", ReplyTarget{Nick: "ZePH", Within: time.Hour}), second.ID, domain.ReplyAddressed, ""},
	}
	for _, check := range cases {
		stored := opened.say(t, check.draft)[0]
		if stored.Reply == nil {
			t.Errorf("%s: no reply link", check.name)
			continue
		}
		if stored.Reply.To != check.to || stored.Reply.Certainty != check.certainty || stored.Reply.Body != check.body {
			t.Errorf("%s: linked to %d as %q with body %q, want %d as %q with body %q",
				check.name, stored.Reply.To, stored.Reply.Certainty, stored.Reply.Body, check.to, check.certainty, check.body)
		}
		reread, err := opened.reader.Message(t.Context(), stored.ID)
		if err != nil {
			t.Fatal(err)
		}
		if reread.Reply == nil || *reread.Reply != *stored.Reply {
			t.Errorf("%s: read back %+v, want the stored %+v", check.name, reread.Reply, stored.Reply)
		}
	}

	unlinked := []struct {
		name  string
		draft Draft
	}{
		{"a line that is too old to be the one addressed", reply(500, "puff", "zeph: still there?", ReplyTarget{Nick: "zeph", Within: time.Hour})},
		{"a nick talking to itself", reply(15, "zeph", "zeph: note to self", ReplyTarget{Nick: "zeph"})},
		{"a nick nobody has", reply(16, "puff", "ghost: hello", ReplyTarget{Nick: "ghost"})},
		{"a picked message from another channel", reply(17, "reader", "hello", ReplyTarget{ID: elsewhere.ID})},
		{"no target", reply(18, "puff", "just talking", ReplyTarget{})},
	}
	for _, check := range unlinked {
		if stored := opened.say(t, check.draft)[0]; stored.Reply != nil {
			t.Errorf("%s: linked to %d, want no link", check.name, stored.Reply.To)
		}
	}
}

var oracleWords = []string{
	"hardlinks", "Hardlinks", "HARD", "hard", "links", "category", "save_path", "save path", "100%", "50%_off",
	"a_b", "axb", "ab", "ok", "x", "ratio", "freeleech", "tonight", "docker", "seed", "https://tracker.test/t/1",
}

func plainScan(messages []domain.Message, query Query, scope domain.BufferID) []domain.MessageID {
	var found []domain.MessageID
	for _, message := range slices.Backward(messages) {
		text := strings.ToLower(message.Text)
		keep := message.Kind.Conversational() && (scope == 0 || message.Buffer == scope)
		for _, term := range query.Terms {
			keep = keep && strings.Contains(text, strings.ToLower(term))
		}
		for _, words := range query.Words {
			keep = keep && wholeWords(words).MatchString(message.Text)
		}
		for _, term := range query.Excluded {
			keep = keep && !strings.Contains(text, strings.ToLower(term))
		}
		for _, words := range query.ExcludedWords {
			keep = keep && !wholeWords(words).MatchString(message.Text)
		}
		if len(query.From) > 0 {
			keep = keep && slices.Contains(query.From, domain.Fold(message.Nick))
		}
		if keep {
			found = append(found, message.ID)
		}
	}
	return found
}

func wholeWords(words string) *regexp.Regexp {
	pattern := regexp.QuoteMeta(words)
	if regexp.MustCompile(`^\w`).MatchString(words) {
		pattern = `\b` + pattern
	}
	if regexp.MustCompile(`\w$`).MatchString(words) {
		pattern += `\b`
	}
	return regexp.MustCompile(`(?i)` + pattern)
}

func TestSearchAgreesWithAPlainScan(t *testing.T) {
	opened := openRooms(t)
	random := rand.New(rand.NewPCG(21, 4))
	word := func() string { return oracleWords[random.IntN(len(oracleWords))] }
	var all []domain.Message
	drafts := make([]Draft, 0, 4000)
	for minute := range 4000 {
		buffer := opened.lounge
		if random.IntN(3) == 0 {
			buffer = opened.help
		}
		words := make([]string, 1+random.IntN(5))
		for index := range words {
			words[index] = word()
		}
		draft := line(buffer, minute, "nick"+strconv.Itoa(random.IntN(4)), strings.Join(words, " "))
		if random.IntN(15) == 0 {
			draft.Kind = domain.KindJoin
		}
		drafts = append(drafts, draft)
	}
	all = opened.say(t, drafts...)
	readers := map[string]*Reader{
		"the usual window of candidates":                      opened.reader,
		"a probe so small that common words go channel-first": {db: opened.store.reader, window: 3},
	}

	searches := 0
	for range 300 {
		parts := []string{word()}
		if random.IntN(3) == 0 {
			parts = append(parts, word())
		}
		if random.IntN(4) == 0 {
			parts = append(parts, "-"+word())
		}
		if random.IntN(4) == 0 {
			parts = append(parts, `-"`+word()+`"`)
		}
		if random.IntN(4) == 0 {
			parts = append(parts, "from:Nick"+strconv.Itoa(random.IntN(4)))
		}
		if random.IntN(6) == 0 {
			parts[0] = `"` + parts[0] + `"`
		}
		text := strings.Join(parts, " ")
		scope := []domain.BufferID{0, opened.lounge, opened.help}[random.IntN(3)]
		want := plainScan(all, ParseQuery(text, time.Now()), scope)

		for name, reader := range readers {
			var got []domain.MessageID
			before := domain.MessageID(0)
			for round := 0; ; round++ {
				result, err := reader.Search(t.Context(), SearchRequest{Text: text, Scope: scope, Before: before, Limit: 1 + random.IntN(60)})
				if err != nil {
					t.Fatalf("search %q: %v", text, err)
				}
				got = append(got, ids(result.Hits)...)
				if result.Next == 0 {
					break
				}
				if (before != 0 && result.Next >= before) || round > len(all) {
					t.Fatalf("search %q in %d: more results promised, but the next page starts at %d after %d", text, scope, result.Next, before)
				}
				before = result.Next
			}
			if !slices.Equal(got, want) {
				t.Fatalf("with %s, search %q in %d found %d lines, a plain scan finds %d\n got %v\nwant %v", name, text, scope, len(got), len(want), got, want)
			}
			searches++
		}
	}
	if searches == 0 {
		t.Fatal("no search ran, so the comparison proved nothing")
	}
}

func TestSearchWithNothingToLookForFindsNothing(t *testing.T) {
	opened := openRooms(t)
	opened.say(t, line(opened.lounge, 0, "zeph", "hardlinks only work inside one filesystem"))
	for _, text := range []string{"", "   ", "in:#lounge", "-hardlinks", `""`} {
		result, err := opened.reader.Search(t.Context(), SearchRequest{Text: text, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if !result.Empty || len(result.Hits) != 0 || result.Next != 0 {
			t.Errorf("search %q gave %d hits (empty=%v), want none: a query with no word and no narrowing filter matches nothing", text, len(result.Hits), result.Empty)
		}
	}
}

func TestSearchFilters(t *testing.T) {
	opened := openRooms(t)
	mention := line(opened.lounge, 3, "puff", "reader: see https://tracker.test/t/42 for hardlinks")
	mention.Highlight = true
	stored := opened.say(t,
		line(opened.lounge, 0, "zeph", "hardlinks only work inside one filesystem"),
		line(opened.help, 1, "zeph", "hardlinks need the same pool"),
		line(opened.lounge, 2, "puff", "what about reflinks"),
		mention,
		line(opened.lounge, 60*24*60, "zeph", "hardlinks again, two months later"),
	)
	cases := []struct {
		text string
		want []domain.MessageID
	}{
		{"hardlinks", []domain.MessageID{stored[4].ID, stored[3].ID, stored[1].ID, stored[0].ID}},
		{"hardlinks in:#help", []domain.MessageID{stored[1].ID}},
		{"hardlinks from:PUFF", []domain.MessageID{stored[3].ID}},
		{"from:puff", []domain.MessageID{stored[3].ID, stored[2].ID}},
		{"has:link", []domain.MessageID{stored[3].ID}},
		{"is:mention", []domain.MessageID{stored[3].ID}},
		{"hardlinks after:2026-02-15", []domain.MessageID{stored[4].ID}},
		{"hardlinks before:2026-02-15", []domain.MessageID{stored[3].ID, stored[1].ID, stored[0].ID}},
		{"hardlinks -pool -filesystem", []domain.MessageID{stored[4].ID, stored[3].ID}},
		{`hardlinks -"same pool" -"inside one"`, []domain.MessageID{stored[4].ID, stored[3].ID}},
		{`hardlinks -"one file"`, []domain.MessageID{stored[4].ID, stored[3].ID, stored[1].ID, stored[0].ID}},
		{`hardlinks -"ONE filesystem"`, []domain.MessageID{stored[4].ID, stored[3].ID, stored[1].ID}},
		{`from:zeph -"one file" -pool`, []domain.MessageID{stored[4].ID, stored[0].ID}},
		{`hardlinks -"" -"same`, []domain.MessageID{stored[4].ID, stored[3].ID, stored[0].ID}},
		{`"one filesystem"`, []domain.MessageID{stored[0].ID}},
		{`"one file"`, nil},
	}
	for _, check := range cases {
		result, err := opened.reader.Search(t.Context(), SearchRequest{Text: check.text, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(result.Hits); !slices.Equal(got, check.want) {
			t.Errorf("search %q found %v, want %v", check.text, got, check.want)
		}
	}
}

func TestQuotedWordsMatchOnlyWholeWords(t *testing.T) {
	opened := openRooms(t)
	stored := opened.say(t,
		line(opened.lounge, 0, "zeph", "hardlinks only work inside one filesystem"),
		line(opened.lounge, 1, "puff", "a hard link is fine"),
		line(opened.lounge, 2, "puff", "save_path is set"),
		line(opened.lounge, 3, "reader", "try c++ or go"),
		line(opened.lounge, 4, "reader", "Ratio: 2.0, smörgås for everyone"),
		line(opened.lounge, 5, "reader", "the naïve café, hard-linked"),
	)
	cases := []struct {
		text string
		want []domain.MessageID
	}{
		{`hard`, []domain.MessageID{stored[5].ID, stored[1].ID, stored[0].ID}},
		{`"hard"`, []domain.MessageID{stored[5].ID, stored[1].ID}},
		{`"link"`, []domain.MessageID{stored[1].ID}},
		{`"hard link"`, []domain.MessageID{stored[1].ID}},
		{`"hard link" fine`, []domain.MessageID{stored[1].ID}},
		{`"save"`, nil},
		{`"save_path"`, []domain.MessageID{stored[2].ID}},
		{`"c++"`, []domain.MessageID{stored[3].ID}},
		{`"c"`, []domain.MessageID{stored[3].ID}},
		{`"RATIO"`, []domain.MessageID{stored[4].ID}},
		{`"smör"`, nil},
		{`"café"`, []domain.MessageID{stored[5].ID}},
		{`"go" from:reader`, []domain.MessageID{stored[3].ID}},
		{`"go" from:puff`, nil},
	}
	for _, check := range cases {
		result, err := opened.reader.Search(t.Context(), SearchRequest{Text: check.text, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(result.Hits); !slices.Equal(got, check.want) {
			t.Errorf("search %s found %v, want %v", check.text, got, check.want)
		}
	}
}

func TestLiteralSearchSkipsLookalikesBeforeOfferingAnotherPage(t *testing.T) {
	opened := openRooms(t)
	stored := opened.say(t,
		line(opened.lounge, 0, "puff", "aaaaXbbbb"),
		line(opened.lounge, 1, "puff", "aaaa%bbbb"),
		line(opened.lounge, 2, "puff", "aaaabbbb"),
		line(opened.lounge, 3, "puff", "aaaa%bbbb"))
	var before domain.MessageID
	for _, index := range []int{3, 1} {
		result, err := opened.reader.Search(t.Context(), SearchRequest{Text: "aaaa%bbbb", Before: before, Limit: 1})
		if err != nil || len(result.Hits) != 1 || result.Hits[0].ID != stored[index].ID {
			t.Fatalf("search before %d got %v (%v), want %d", before, ids(result.Hits), err, stored[index].ID)
		}
		before = result.Next
	}
	if before != 0 {
		t.Fatalf("got another cursor %d with only a lookalike left", before)
	}
}

func TestAQuotedWordWithManyLookalikesStillFillsThePage(t *testing.T) {
	opened := openRooms(t)
	drafts := make([]Draft, 0, 3000)
	for minute := range 3000 {
		drafts = append(drafts, line(opened.lounge, minute, "puff", "the starting party "+strconv.Itoa(minute)))
	}
	drafts[10] = line(opened.lounge, 10, "zeph", "nice art")
	drafts[20] = line(opened.lounge, 20, "zeph", "art again")
	stored := opened.say(t, drafts...)
	result, err := opened.reader.Search(t.Context(), SearchRequest{Text: `"art"`, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ids(result.Hits), []domain.MessageID{stored[20].ID, stored[10].ID}; !slices.Equal(got, want) || result.Next != 0 {
		t.Fatalf("found %v with more promised from %d, want %v and nothing more", got, result.Next, want)
	}
}

func FuzzParseQuery(f *testing.F) {
	for _, seed := range []string{"", "hardlinks", `"two words" from:zeph -not`, "in:#lounge", "after:3d before:2026-01-01", "has:link is:mention", `word -"two words" -"`, "a_b 100%", `"unclosed`, "from:", "-", "::"} {
		f.Add(seed)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, input string) {
		query := ParseQuery(input, now)
		for _, term := range slices.Concat(query.Terms, query.Words, query.Excluded, query.ExcludedWords, query.From, query.In) {
			if term == "" {
				t.Fatalf("%q parsed to an empty word, which would match every line: %+v", input, query)
			}
		}
		if !query.Selective() && (len(query.Terms) > 0 || len(query.Words) > 0 || len(query.From) > 0) {
			t.Fatalf("%q has a word or a nick but counts as nothing to look for: %+v", input, query)
		}
		for _, scope := range []domain.BufferID{0, 7} {
			wanted := search{query: query, scope: scope, limit: 40}
			for _, plan := range []searchPlan{planScan, planTextIndex, planTimeIndex} {
				statement, args := wanted.statement(plan, 100)
				if marks := strings.Count(statement, "?"); statement == "" || marks != len(args) {
					t.Fatalf("%q built a statement with %d placeholders for %d values:\n%s", input, marks, len(args), statement)
				}
			}
		}
	})
}

func TestDeletingANetworkTakesItsHistoryAndSearchWithItAndLeavesTheOthers(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	other, err := opened.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "othernet", Address: "127.0.0.1:2", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, _, err := opened.store.EnsureBuffer(ctx, other.ID, "#elsewhere", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	opened.say(t, line(opened.lounge, 1, "zeph", "zebra crossing on testnet"), line(elsewhere.ID, 2, "zeph", "zebra crossing on othernet"))
	join := line(opened.help, 3, "zeph", "")
	join.Kind = domain.KindJoin
	opened.say(t, join)

	networks, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.store.DeleteNetwork(ctx, networks[0].ID); err != nil {
		t.Fatal(err)
	}
	result, err := opened.reader.Search(ctx, SearchRequest{Text: "zebra", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hits) != 1 || result.Hits[0].Buffer != elsewhere.ID {
		t.Fatalf("search found %+v after the delete, want only the line on the other network", result.Hits)
	}
	buffers, err := opened.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(buffers) != 1 || buffers[0].ID != elsewhere.ID {
		t.Fatalf("buffers after the delete are %+v, want only #elsewhere", buffers)
	}
	if _, err := opened.store.writer.ExecContext(ctx, `INSERT INTO messages_fts (messages_fts, rank) VALUES ('integrity-check', 1)`); err != nil {
		t.Fatalf("the text index is damaged after the delete: %v", err)
	}
	if err := opened.store.DeleteNetwork(ctx, networks[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting it twice gave %v, want not found", err)
	}
}

func TestAClosedChannelKeepsItsHistoryAndOpensAgain(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	opened.say(t, line(opened.lounge, 1, "zeph", "kept after leaving"))
	closed, err := opened.store.SetBufferClosed(ctx, opened.lounge, true)
	if err != nil {
		t.Fatal(err)
	}
	if !closed.Closed || closed.Newest == 0 {
		t.Fatalf("closed the channel as %+v, want it closed with its newest line kept", closed)
	}
	result, err := opened.reader.Search(ctx, SearchRequest{Text: "leaving", Limit: 20})
	if err != nil || len(result.Hits) != 1 {
		t.Fatalf("search in a closed channel found %d lines (%v), want the line", len(result.Hits), err)
	}
	reopened, err := opened.store.SetBufferClosed(ctx, opened.lounge, false)
	if err != nil || reopened.Closed {
		t.Fatalf("reopened the channel as %+v (%v), want it open", reopened, err)
	}
}

func TestAChannelJoinedWhileItsNetworkIsMutedIsMutedToo(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	networks, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	network := networks[0].ID
	if _, err := opened.store.MuteNetwork(ctx, network, true); err != nil {
		t.Fatal(err)
	}
	later, _, err := opened.store.EnsureBuffer(ctx, network, "#later", domain.BufferChannel, false)
	if err != nil || !later.Muted {
		t.Fatalf("a channel joined while the network is muted reads %+v (%v), want it muted", later, err)
	}
	saved, err := opened.store.Networks(ctx)
	if err != nil || !saved[0].Muted {
		t.Fatalf("the network reads %+v (%v), want the mute kept for the next start", saved, err)
	}
	resaved, err := opened.store.SaveNetwork(ctx, saved[0].Config)
	if err != nil || !resaved.Muted {
		t.Fatalf("saving the network again gave %+v (%v), want it still muted", resaved, err)
	}
	if _, err := opened.store.MuteNetwork(ctx, 999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("muting a network that does not exist gave %v, want not found", err)
	}
	if _, err := opened.store.MuteBuffer(ctx, 999, true, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("muting a buffer that does not exist gave %v, want not found", err)
	}
}

func TestAChatKeepsItsLinkPreviewChoice(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	networks, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	room, _, err := opened.store.EnsureBuffer(ctx, networks[0].ID, "#news", domain.BufferChannel, false)
	if err != nil || room.Previews != domain.PreviewsUsual {
		t.Fatalf("a new chat reads %+v (%v), want the usual previews", room, err)
	}
	for _, choice := range []domain.PreviewChoice{domain.PreviewsOff, domain.PreviewsOn, domain.PreviewsUsual} {
		changed, err := opened.store.ChoosePreviews(ctx, room.ID, choice)
		if err != nil || changed.Previews != choice {
			t.Fatalf("choosing %q gave %+v (%v)", choice, changed, err)
		}
		loaded, err := opened.reader.Buffer(ctx, room.ID)
		if err != nil || loaded.Previews != choice {
			t.Fatalf("after choosing %q the chat reads %+v (%v)", choice, loaded, err)
		}
	}
	if _, err := opened.store.ChoosePreviews(ctx, 999, domain.PreviewsOn); !errors.Is(err, ErrNotFound) {
		t.Errorf("choosing for a chat that does not exist gave %v, want not found", err)
	}
}

func TestUpdatingANetworkKeepsItsIDAndChangesItsSettings(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	networks, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed := networks[0]
	changed.Config.Nick = "renamed"
	changed.Config.AddInvite("Drone enter #x reader key", false)
	if err := opened.store.UpdateNetwork(ctx, changed, ""); err != nil {
		t.Fatal(err)
	}
	after, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].ID != changed.ID || after[0].Config.Nick != "renamed" || !slices.Equal(after[0].Config.Invites, changed.Config.Invites) || !after[0].Config.Secrets.Equal(changed.Config.Secrets) {
		t.Fatalf("after the update the store holds %+v, want the same network with the new nick and invite", after)
	}
	if err := opened.store.UpdateNetwork(ctx, domain.Network{ID: 999, Config: changed.Config}, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("updating a network that does not exist gave %v, want not found", err)
	}
}

func TestAColouredLineComesBackWithItsLookAndIsFoundByItsWords(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	look := []domain.Span{{Text: "NOW BROADCASTING!", Fg: "#fc7f00", Bold: true}, {Text: " [ Elsbeth ]"}}
	coloured := line(opened.lounge, 1, "Barney", "NOW BROADCASTING! [ Elsbeth ]")
	coloured.Style = look
	stored := opened.say(t, coloured, line(opened.lounge, 2, "silt", "plain words"))
	if !slices.Equal(stored[0].Style, look) || stored[1].Style != nil {
		t.Fatalf("the append gave back styles %+v and %+v", stored[0].Style, stored[1].Style)
	}
	page, err := opened.reader.Page(ctx, opened.lounge, Before(stored[1].ID+1), 10)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("got %+v, %v", page.Messages, err)
	}
	if !slices.Equal(page.Messages[0].Style, look) || page.Messages[1].Style != nil {
		t.Errorf("the page gives back styles %+v and %+v, want the colours on the announce line only", page.Messages[0].Style, page.Messages[1].Style)
	}
	found, err := opened.reader.Search(ctx, SearchRequest{Text: "broadcasting elsbeth", Limit: 10})
	if err != nil || len(found.Hits) != 1 || found.Hits[0].Text != coloured.Text || !slices.Equal(found.Hits[0].Style, look) {
		t.Fatalf("searching the words of the coloured line gave %+v, %v", found.Hits, err)
	}
}

func TestNetworksKeepTheOrderTheyAreGiven(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	names := func() []string {
		t.Helper()
		networks, err := opened.store.Networks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		listed := make([]string, 0, len(networks))
		for _, network := range networks {
			listed = append(listed, network.Config.Name)
		}
		return listed
	}
	second, err := opened.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "second", Address: "127.0.0.1:2", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := opened.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "third", Address: "127.0.0.1:3", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"testnet", "second", "third"}) {
		t.Fatalf("new networks are listed as %v, want each added at the end", got)
	}
	first, err := opened.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.store.OrderNetworks(ctx, []domain.NetworkID{third.ID, first[0].ID, second.ID}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"third", "testnet", "second"}) {
		t.Fatalf("after the reorder the networks are %v, want third, testnet, second", got)
	}
	if _, err := opened.store.SaveNetwork(ctx, second.Config); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "fourth", Address: "127.0.0.1:4", Nick: "reader"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"third", "testnet", "second", "fourth"}) {
		t.Fatalf("after saving one again and adding one, the networks are %v, want the saved one in its place and the new one last", got)
	}
	if err := opened.store.OrderNetworks(ctx, []domain.NetworkID{second.ID, 999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordering a network that does not exist gave %v, want not found", err)
	}
	if got := names(); !slices.Equal(got, []string{"third", "testnet", "second", "fourth"}) {
		t.Fatalf("a refused order left the networks as %v, want them untouched", got)
	}
}

func TestATopicIsKeptWithItsLookAndOnlyAChangeCounts(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	topic := domain.Topic{Text: "Be kind", Style: []domain.Span{{Text: "Be", Bold: true}, {Text: " kind"}}, By: "ops", At: 1_700_000_000_000}
	buffer, changed, err := opened.store.SetTopic(ctx, opened.lounge, topic)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || buffer.Topic.Text != "Be kind" || buffer.Topic.By != "ops" || buffer.Topic.At != topic.At || len(buffer.Topic.Style) != 2 || !buffer.Topic.Style[0].Bold {
		t.Fatalf("the first topic came back as %+v (changed %v), want it whole", buffer.Topic, changed)
	}
	if _, changed, err := opened.store.SetTopic(ctx, opened.lounge, topic); err != nil || changed {
		t.Fatalf("setting the same topic again reported a change (%v, %v)", changed, err)
	}
	listed, err := opened.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range listed {
		if entry.ID == opened.lounge && entry.Topic.Text != "Be kind" {
			t.Fatalf("the buffer list shows the topic as %+v", entry.Topic)
		}
		if entry.ID == opened.help && entry.Topic.Text != "" {
			t.Fatalf("a channel without a topic shows %+v", entry.Topic)
		}
	}
	cleared, changed, err := opened.store.SetTopic(ctx, opened.lounge, domain.Topic{})
	if err != nil || !changed || cleared.Topic.Text != "" || cleared.Topic.Style != nil || cleared.Topic.By != "" {
		t.Fatalf("clearing the topic gave %+v (changed %v, %v)", cleared.Topic, changed, err)
	}
	if _, _, err := opened.store.SetTopic(ctx, 999, topic); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a topic for a buffer that does not exist gave %v, want not found", err)
	}
}

func TestBufferMetaTracksTheRoomAndEffectiveMute(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	if _, err := opened.reader.BufferMeta(ctx, 987654); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown room returned %v", err)
	}
	first := opened.say(t, line(opened.help, 1, "ivy", "first"), line(opened.help, 2, "ivy", "second"))[0]
	if _, err := opened.store.SetRead(ctx, opened.help, domain.ReadChange{UpTo: first.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.store.ChoosePreviews(ctx, opened.help, domain.PreviewsOff); err != nil {
		t.Fatal(err)
	}
	room, err := opened.store.SetBufferClosed(ctx, opened.help, true)
	if err != nil {
		t.Fatal(err)
	}
	check := func(muted bool) {
		t.Helper()
		got, err := opened.reader.BufferMeta(ctx, opened.help)
		if err != nil || got.ID != opened.help || got.Network != room.Network || got.Kind != domain.BufferChannel ||
			got.Name != "#help" || !got.Closed || got.ReadUpTo != first.ID || got.Previews != domain.PreviewsOff || got.Muted != muted {
			t.Fatalf("room metadata %+v (%v), want %s with muted=%t", got, err, room.Name, muted)
		}
	}
	check(false)
	for _, until := range []time.Time{time.Now().Add(time.Hour), time.Now().Add(-time.Hour)} {
		if _, err := opened.store.MuteBuffer(ctx, opened.help, false, domain.UnixMilli(until.UnixMilli())); err != nil {
			t.Fatal(err)
		}
		check(until.After(time.Now()))
	}
	muted, err := opened.store.MuteNetwork(ctx, room.Network, true)
	if err != nil || len(muted) != 2 || !muted[0].Muted || !muted[1].Muted || muted[0].ID >= muted[1].ID {
		t.Fatalf("network mute returned %+v (%v)", muted, err)
	}
	check(true)
}

func TestUnreadCountsMatchTheLinesThemselves(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	random := rand.New(rand.NewPCG(5, 8))
	apart := 0
	for round := range 60 {
		var drafts []Draft
		for range 1 + random.IntN(12) {
			draft := line([]domain.BufferID{r.lounge, r.help}[random.IntN(2)], round, "ivy", "hello")
			switch random.IntN(6) {
			case 0:
				draft.Kind, draft.Text = domain.KindJoin, ""
			case 1:
				draft.Self = true
			case 2, 3:
				draft.Highlight = true
			}
			drafts = append(drafts, draft)
		}
		stored := r.say(t, drafts...)
		picked := stored[random.IntN(len(stored))]
		change := domain.ReadChange{UpTo: 1}
		switch random.IntN(6) {
		case 0:
			change = domain.ReadChange{UpTo: picked.ID}
		case 1:
			change = domain.ReadChange{MentionsUpTo: picked.ID}
		case 2, 3:
			change = domain.ReadChange{Mentions: []domain.MessageID{picked.ID}, UpTo: 1}
		}
		if _, err := r.store.SetRead(ctx, picked.Buffer, change); err != nil {
			t.Fatal(err)
		}
		rooms, err := r.reader.Buffers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, room := range rooms {
			messages, _, err := r.reader.Since(ctx, room.ReadUpTo, 2000)
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			for _, message := range messages {
				if message.Buffer != room.ID || message.Self || !message.Kind.Conversational() {
					continue
				}
				read, err := r.reader.MentionRead(ctx, message.ID)
				if err != nil {
					t.Fatal(err)
				}
				if read || (message.Highlight && message.ID <= room.MentionsUpTo) {
					apart++
					continue
				}
				want++
			}
			if room.Unread != want {
				t.Fatalf("round %d: %s has %d unread, want %d", round, room.Name, room.Unread, want)
			}
		}
	}
	if apart == 0 {
		t.Fatal("no mention was read apart from its room")
	}
}
