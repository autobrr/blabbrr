package history

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type mentionRooms struct {
	rooms
	network domain.NetworkID
	window  domain.BufferID
	chat    domain.BufferID
}

func openMentionRooms(t *testing.T) mentionRooms {
	t.Helper()
	opened := mentionRooms{rooms: openRooms(t)}
	lounge, err := opened.reader.Buffer(t.Context(), opened.lounge)
	if err != nil {
		t.Fatal(err)
	}
	opened.network = lounge.Network
	opened.window = opened.ensure(t, domain.ServerBufferName, domain.BufferServer).ID
	opened.chat = opened.ensure(t, "zeph", domain.BufferQuery).ID
	return opened
}

func (r mentionRooms) ensure(t *testing.T, name string, kind domain.BufferKind) domain.Buffer {
	t.Helper()
	buffer, _, err := r.store.EnsureBuffer(t.Context(), r.network, name, kind, false)
	if err != nil {
		t.Fatal(err)
	}
	return buffer
}

func (r mentionRooms) exclude(t *testing.T, buffer domain.BufferID, excluded bool) domain.Buffer {
	t.Helper()
	changed, _, err := r.store.ExcludeMentions(t.Context(), buffer, excluded)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func (r mentionRooms) read(t *testing.T, buffer domain.BufferID, change domain.ReadChange) domain.ReadState {
	t.Helper()
	state, err := r.store.SetRead(t.Context(), buffer, change)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func matching(buffer domain.BufferID, kind domain.MessageKind, text string) Draft {
	draft := line(buffer, 1, "zeph", text)
	draft.Kind, draft.Highlight = kind, true
	return draft
}

func invitation(buffer domain.BufferID) Draft {
	draft := matching(buffer, domain.KindNotice, "You are invited to #attic.")
	draft.Origin.Command = "INVITE"
	return draft
}

func (r mentionRooms) shows(t *testing.T, step string, unread int, want ...domain.Message) {
	t.Helper()
	ctx := t.Context()
	want = slices.Clone(want)
	slices.Reverse(want)
	listed, err := r.reader.Mentions(ctx, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	blank, err := r.reader.Search(ctx, SearchRequest{Text: "is:mention", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	worded, err := r.reader.Search(ctx, SearchRequest{Text: "is:mention invited", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	invited := slices.DeleteFunc(slices.Clone(want), func(message domain.Message) bool { return message.Text != "You are invited to #attic." })
	for name, got := range map[string][2][]domain.Message{"the list": {listed, want}, "is:mention": {blank.Hits, want}, "is:mention with text": {worded.Hits, invited}} {
		if !slices.Equal(ids(got[0]), ids(got[1])) {
			t.Fatalf("%s: %s has %v, want %v", step, name, ids(got[0]), ids(got[1]))
		}
	}
	replayed, _, err := r.reader.Since(ctx, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range replayed {
		expected := slices.Contains(ids(want), message.ID)
		if message.Highlight != expected {
			t.Fatalf("%s: line %d highlighted %t, want %t", step, message.ID, message.Highlight, expected)
		}
	}
	total, err := r.reader.UnreadMentions(ctx)
	if err != nil || total != unread {
		t.Fatalf("%s: %d unread mentions, want %d (%v)", step, total, unread, err)
	}
	buffers, err := r.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		total -= buffer.Mentions
	}
	if total != 0 {
		t.Fatalf("%s: the room counts differ from the total by %d", step, total)
	}
}

func TestNetworkNoticesCountAsMentionsOnlyWhileIncluded(t *testing.T) {
	r := openMentionRooms(t)
	stored := r.say(t,
		matching(r.window, domain.KindNotice, "reader: your ident is slow"),
		line(r.window, 1, "irc.test", "Welcome"),
		invitation(r.window),
		matching(r.lounge, domain.KindNotice, "reader: a channel notice"),
		matching(r.lounge, domain.KindMessage, "reader: hello"),
		matching(r.chat, domain.KindMessage, "hi"),
	)
	notice, invite, others := stored[0], stored[2], stored[3:]
	if notice.Highlight || !invite.Highlight || !others[0].Highlight {
		t.Fatalf("new lines were announced as %+v", stored)
	}
	r.shows(t, "by default", 4, append([]domain.Message{invite}, others...)...)
	window, err := r.reader.Buffer(t.Context(), r.window)
	if err != nil || !window.MentionsExcluded || window.Unread != 3 || window.Mentions != 1 {
		t.Fatalf("the network window %+v (%v)", window, err)
	}
	everywhere, err := r.reader.Search(t.Context(), SearchRequest{Text: "ident", Limit: 10})
	if err != nil || len(everywhere.Hits) != 1 || everywhere.Hits[0].Highlight {
		t.Fatalf("the notice is missing from search: %+v (%v)", everywhere, err)
	}

	included := r.exclude(t, r.window, false)
	if included.MentionsExcluded || included.Unread != 3 || included.Mentions != 2 || included.HistoryVersion != 1 || included.MentionsVersion != 1 ||
		included.ReadUpTo != window.ReadUpTo || included.ReadVersion != window.ReadVersion {
		t.Fatalf("including network notices gave %+v", included)
	}
	if included.MayAlert(notice) || !included.MayAlert(invite) {
		t.Fatal("including notices revived an old one or silenced an invitation")
	}
	r.shows(t, "included", 5, append([]domain.Message{notice, invite}, others...)...)
	if again := r.exclude(t, r.window, false); again.HistoryVersion != 1 || again.MentionsVersion != 1 {
		t.Fatalf("the same choice counted as a change: %+v", again)
	}
	fresh := r.say(t, matching(r.window, domain.KindNotice, "reader: a new notice"))
	if !fresh[0].Highlight || !included.MayAlert(fresh[0]) {
		t.Fatalf("a notice after the change does not count: %+v", fresh)
	}
	if excluded := r.exclude(t, r.window, true); excluded.MayAlert(fresh[0]) || excluded.Mentions != 1 {
		t.Fatalf("excluding notices gave %+v", excluded)
	}
	r.shows(t, "excluded again", 4, append([]domain.Message{invite}, others...)...)
}

func TestReadingAnInvitationLeavesEarlierHiddenNoticesUnread(t *testing.T) {
	r := openMentionRooms(t)
	stored := r.say(t,
		invitation(r.window),
		matching(r.window, domain.KindNotice, "reader: one"),
		invitation(r.window),
		matching(r.window, domain.KindNotice, "reader: two"),
		invitation(r.window),
	)
	first, notice, invite, second, later := stored[0], stored[1], stored[2], stored[3], stored[4]
	r.shows(t, "before reading", 3, first, invite, later)
	version := new(int64(0))
	for range 2 {
		state := r.read(t, r.window, domain.ReadChange{MentionsUpTo: second.ID, ReadVersion: version})
		if state.MentionsUpTo != first.ID || !slices.Equal(state.ReadMentions, []domain.MessageID{invite.ID}) || state.Mentions != 1 || state.Unread != 3 || state.ReadUpTo != 0 {
			t.Fatalf("marking mentions read gave %+v", state)
		}
	}
	r.exclude(t, r.window, false)
	r.shows(t, "after including", 3, stored...)
	r.exclude(t, r.window, true)
	r.read(t, r.window, domain.ReadChange{Mentions: []domain.MessageID{notice.ID}, ReadVersion: version})
	r.exclude(t, r.window, false)
	r.shows(t, "one notice read while hidden", 2, stored...)
	if state := r.read(t, r.window, domain.ReadChange{MentionsUpTo: later.ID, ReadVersion: version}); state.Mentions != 0 || state.Unread != 0 || state.MentionsUpTo != later.ID {
		t.Fatalf("reading every visible mention gave %+v", state)
	}

	r.exclude(t, r.window, true)
	stored = r.say(t, matching(r.window, domain.KindNotice, "reader: three"), invitation(r.window))
	r.read(t, r.window, domain.ReadChange{From: stored[0].ID})
	stale := r.read(t, r.window, domain.ReadChange{MentionsUpTo: stored[1].ID, ReadVersion: version})
	if stale.Mentions != 1 || stale.Unread != 2 {
		t.Fatalf("a late read undid marking unread: %+v", stale)
	}
	r.read(t, r.window, domain.ReadChange{UpTo: stored[0].ID})
	r.exclude(t, r.window, false)
	if window, err := r.reader.Buffer(t.Context(), r.window); err != nil || window.Mentions != 1 {
		t.Fatalf("a notice read in its window came back unread: %+v (%v)", window, err)
	}
}

func TestAnExcludedPrivateChatKeepsItsReadsAndComesBack(t *testing.T) {
	r := openMentionRooms(t)
	ctx := t.Context()
	before := r.say(t, matching(r.chat, domain.KindMessage, "hi"), matching(r.chat, domain.KindMessage, "are you there"))
	r.read(t, r.chat, domain.ReadChange{Mentions: []domain.MessageID{before[1].ID}})
	channel := r.say(t, matching(r.lounge, domain.KindMessage, "reader: hello"))
	excluded := r.exclude(t, r.chat, true)
	if !excluded.MentionsExcluded || excluded.Mentions != 0 || excluded.Unread != 1 {
		t.Fatalf("excluding the chat gave %+v", excluded)
	}
	during := r.say(t, matching(r.chat, domain.KindMessage, "one"), matching(r.chat, domain.KindMessage, "two"), matching(r.chat, domain.KindMessage, "three"))
	if during[0].Highlight {
		t.Fatalf("an excluded line was announced as a mention: %+v", during[0])
	}
	r.shows(t, "excluded", 1, channel...)
	r.read(t, r.chat, domain.ReadChange{Mentions: []domain.MessageID{during[1].ID}})
	if state := r.read(t, r.chat, domain.ReadChange{MentionsUpTo: during[2].ID}); state.Unread != 3 || state.ReadUpTo != 0 {
		t.Fatalf("reading mentions touched the excluded chat: %+v", state)
	}
	r.read(t, r.lounge, domain.ReadChange{MentionsUpTo: channel[0].ID})
	if _, err := r.store.CloseQuery(ctx, r.chat); err != nil {
		t.Fatal(err)
	}
	if reopened, err := r.store.SetBufferClosed(ctx, r.chat, false); err != nil || !reopened.MentionsExcluded {
		t.Fatalf("reopening forgot the choice: %+v (%v)", reopened, err)
	}
	r.read(t, r.chat, domain.ReadChange{From: during[0].ID})
	r.read(t, r.chat, domain.ReadChange{Mentions: []domain.MessageID{during[1].ID}})

	included := r.exclude(t, r.chat, false)
	if included.Mentions != 2 || included.Unread != 2 || slices.ContainsFunc(during, included.MayAlert) {
		t.Fatalf("including the chat gave %+v", included)
	}
	r.shows(t, "included again", 2, slices.Concat(before, channel, during)...)

	r.exclude(t, r.chat, true)
	if _, err := r.store.SetBufferClosed(ctx, r.chat, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.BeginDeletion(ctx, r.chat, SojuMark{}, 0); err != nil {
		t.Fatal(err)
	}
	if fresh := r.ensure(t, "zeph", domain.BufferQuery); fresh.ID == r.chat || fresh.MentionsExcluded || fresh.MentionsVersion != 0 {
		t.Fatalf("a new chat after deletion took the old choice: %+v", fresh)
	}
}

func TestAnExcludedPrivateChatKeepsItsProtectedLines(t *testing.T) {
	r := openMentionRooms(t)
	ctx := t.Context()
	r.exclude(t, r.chat, true)
	received := matching(r.chat, domain.KindMessage, "keep this")
	event := line(r.chat, 1, "zeph", "")
	event.Kind = domain.KindQuit
	stored := r.say(t, received, event)
	month := &Retention{Days: 30}
	later := time.Now().Add(31 * 24 * time.Hour)
	preview, err := r.reader.PreviewRetention(ctx, RetentionChange{Buffer: r.chat, Rule: month}, later)
	if err != nil || len(preview.Rooms) != 1 || preview.Rooms[0].Protected != 1 || preview.Rooms[0].Expiring != 1 {
		t.Fatalf("preview %+v (%v)", preview, err)
	}
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.chat, Rule: month}, 0, later); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, later)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs %+v (%v)", jobs, err)
	}
	batch, ok, err := jobs[0].Next(ctx)
	if err != nil || !ok {
		t.Fatalf("nothing expired (%v)", err)
	}
	expired, removed, err := r.store.PruneStep(ctx, batch, later)
	if err != nil || removed != 1 || expired.ExpiredThrough != stored[1].ID || expired.RemovedThrough != 0 {
		t.Fatalf("expired %d lines: %+v (%v)", removed, expired, err)
	}
	more := r.say(t, matching(r.chat, domain.KindMessage, "and this"))
	changed := r.exclude(t, r.chat, false)
	if changed.ExpiredThrough != more[0].ID || changed.RemovedThrough != stored[1].ID {
		t.Fatalf("older clients would keep stale mentions: %+v", changed)
	}
	r.shows(t, "included after expiry", 2, stored[0], more[0])
	if _, complete, err := r.reader.Since(ctx, stored[1].ID, 10); err != nil || !complete {
		t.Fatalf("changing the choice broke the replay (%v)", err)
	}
}

func TestSavedHistoryTakesTheDefaultChoicesOnUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	store := openStore(t, path, Options{})
	network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "testnet", Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	r := mentionRooms{rooms: rooms{store: store, reader: store.Reader()}, network: network.ID}
	r.window = r.ensure(t, domain.ServerBufferName, domain.BufferServer).ID
	r.chat = r.ensure(t, "zeph", domain.BufferQuery).ID
	r.lounge = r.ensure(t, "#lounge", domain.BufferChannel).ID
	stored := r.say(t, matching(r.window, domain.KindNotice, "reader: hello"), invitation(r.window),
		matching(r.chat, domain.KindMessage, "hi"), matching(r.lounge, domain.KindMessage, "reader: hello"))
	second, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "othernet", Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	expired, _, err := store.EnsureBuffer(ctx, second.ID, domain.ServerBufferName, domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `UPDATE buffers SET history_version = 4, expired_through = ? WHERE id = ?`, stored[0].ID, expired.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `ALTER TABLE buffers DROP COLUMN mentions_excluded; ALTER TABLE buffers DROP COLUMN mentions_version;
		ALTER TABLE buffers DROP COLUMN mentions_through; DELETE FROM migrations WHERE script='041_mention_choices.sql'`); err != nil {
		t.Fatal(err)
	}
	closeStore(t, store)

	r.store = openStore(t, path, Options{})
	r.reader = r.store.Reader()
	r.shows(t, "after the upgrade", 3, stored[1:]...)
	type versions struct {
		history, mentions int64
		expired, removed  domain.MessageID
	}
	newest := stored[len(stored)-1].ID
	for id, want := range map[domain.BufferID]versions{
		r.window: {history: 1, mentions: 1}, expired.ID: {history: 5, mentions: 1, expired: newest, removed: stored[0].ID}, r.chat: {}, r.lounge: {},
	} {
		room, err := r.reader.Buffer(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got := (versions{room.HistoryVersion, room.MentionsVersion, room.ExpiredThrough, room.RemovedThrough}); got != want {
			t.Fatalf("%s %s arrived with %+v, want %+v", room.Kind, room.Name, got, want)
		}
	}
	r.exclude(t, r.window, false)
	r.exclude(t, r.chat, true)
	closeStore(t, r.store)
	r.store = openStore(t, path, Options{})
	r.reader = r.store.Reader()
	r.shows(t, "after a restart", 3, stored[0], stored[1], stored[3])
}
