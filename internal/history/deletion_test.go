package history

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (r rooms) deleteAll(t *testing.T) int {
	t.Helper()
	steps := 0
	for {
		more, err := r.store.DeleteStep(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			return steps
		}
		steps++
	}
}

func (r rooms) closeChannel(t *testing.T, id domain.BufferID) {
	t.Helper()
	if _, err := r.store.SetBufferClosed(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingAConversationRemovesEverythingTiedToIt(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for i := range 700 {
		d := line(r.lounge, i, "ivy", fmt.Sprintf("lounge secret %03d", i))
		d.Highlight = i%50 == 0
		drafts = append(drafts, d, line(r.help, i, "ivy", fmt.Sprintf("help kept %03d", i)))
	}
	drafts[len(drafts)-2].ClientTag = "lounge-send"
	stored := r.say(t, drafts...)
	sealForTest(t, r, r.lounge, stored[1000].ID)
	var blocks int
	if err := r.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM history_blocks WHERE buffer_id=?`, r.lounge).Scan(&blocks); err != nil || blocks < 2 {
		t.Fatal("fixture not compressed", blocks, err)
	}
	if err := r.store.Bookmark(ctx, stored[1300].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Bookmark(ctx, stored[1301].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.SetRead(ctx, r.lounge, domain.ReadChange{UpTo: stored[1200].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.ChoosePreviews(ctx, r.lounge, domain.PreviewsOff); err != nil {
		t.Fatal(err)
	}
	logging, err := r.store.SetLogging(ctx, LoggingChange{Buffer: r.lounge, Rule: EventRule{"join": "skip"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Days: 30}}, 0, firstMoment); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `INSERT INTO relays (buffer_id,nick_folded,shape) VALUES (?,'relay','<%s> %s')`, r.lounge); err != nil {
		t.Fatal(err)
	}

	for _, text := range []string{"lounge secret 001", "lounge secret 650"} {
		if hits := archiveHits(t, r, SearchRequest{Text: text, Limit: 40}); len(hits) != 1 {
			t.Fatal("fixture cannot find", text, len(hits))
		}
	}
	if sent, err := r.reader.ByClientTag(ctx, "lounge-send"); err != nil || len(sent) != 1 {
		t.Fatal("fixture cannot find its send", sent, err)
	}
	if n, err := r.reader.DeletionSize(ctx, r.lounge); err != nil || n != 700 {
		t.Fatal(n, err)
	}
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); !errors.Is(err, ErrDeleteOpen) {
		t.Fatal("deleted an open conversation:", err)
	}
	r.closeChannel(t, r.lounge)
	gone, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0)
	if err != nil || gone.ID != r.lounge || gone.Name != "#lounge" {
		t.Fatal(gone, err)
	}
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted the same conversation twice:", err)
	}
	if err := r.store.SetChannelType(ctx, r.lounge, "chat"); !errors.Is(err, ErrNotFound) {
		t.Fatal("changed the type of a deleted conversation:", err)
	}
	if _, err := r.store.SetLogging(ctx, LoggingChange{Revision: logging.Revision, Buffer: r.lounge, Rule: EventRule{"part": "skip"}}); !errors.Is(err, ErrNotFound) {
		t.Fatal("changed the event logging of a deleted conversation:", err)
	}

	// Before any history is removed, nothing of the conversation is readable.
	visible := func(stage string) {
		t.Helper()
		buffers, err := r.reader.Buffers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range buffers {
			if b.ID == r.lounge {
				t.Fatal(stage, "listed the deleted conversation")
			}
		}
		if _, err := r.reader.Page(ctx, r.lounge, Latest(), 50); stage == "hidden" && !errors.Is(err, ErrNotFound) {
			t.Fatal(stage, "paged the deleted conversation:", err)
		}
		if _, err := r.reader.BufferMeta(ctx, r.lounge); !errors.Is(err, ErrNotFound) {
			t.Fatal(stage, err)
		}
		if _, err := r.reader.Buffer(ctx, r.lounge); !errors.Is(err, ErrNotFound) {
			t.Fatal(stage, err)
		}
		if _, err := r.reader.BufferNamed(ctx, gone.Network, "#LOUNGE"); !errors.Is(err, ErrNotFound) {
			t.Fatal(stage, "found the deleted conversation by name:", err)
		}
		for _, text := range []string{"lounge secret 001", "lounge secret 650"} {
			hits := archiveHits(t, r, SearchRequest{Text: text, Limit: 40})
			if len(hits) != 0 {
				t.Fatal(stage, "found", text, "in search")
			}
		}
		if sent, err := r.reader.ByClientTag(ctx, "lounge-send"); err != nil || len(sent) != 0 {
			t.Fatal(stage, "matched a send in the deleted conversation", sent, err)
		}
		unflagged, err := r.reader.Unflagged(ctx, 2000)
		if err != nil || slices.ContainsFunc(unflagged, func(m domain.Message) bool { return m.Buffer == r.lounge }) {
			t.Fatal(stage, "previewed mention words in the deleted conversation", err)
		}
		mentions, err := r.reader.Mentions(ctx, 0, 100)
		if err != nil || len(mentions) != 0 {
			t.Fatal(stage, len(mentions), err)
		}
		bookmarks, err := r.reader.Bookmarks(ctx)
		if err != nil || len(bookmarks) != 1 || bookmarks[0] != stored[1301].ID {
			t.Fatal(stage, bookmarks, err)
		}
		replay, _, err := r.reader.Since(ctx, 0, 2000)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range replay {
			if m.Buffer == r.lounge {
				t.Fatal(stage, "replayed", m.ID)
			}
		}
		if _, err := r.reader.Message(ctx, stored[0].ID); !errors.Is(err, ErrNotFound) {
			t.Fatal(stage, err)
		}
		report, err := r.reader.Storage(ctx, nil)
		if err != nil || report.Deleting != map[string]int{"hidden": 1, "removed": 0}[stage] {
			t.Fatal(stage, report.Deleting, err)
		}
		for _, room := range report.Rooms {
			if room.ID == r.lounge {
				t.Fatal(stage, "listed the deleted conversation in Storage")
			}
		}
		if _, found := report.Logging.Rooms[r.lounge]; found {
			t.Fatal(stage, "kept the event rule")
		}
	}
	visible("hidden")

	if steps := r.deleteAll(t); steps < 3 {
		t.Fatal("removed a large conversation in", steps, "steps")
	}
	visible("removed")
	for table, query := range map[string]string{
		"buffers":        `SELECT count(*) FROM buffers WHERE id=?`,
		"message_log":    `SELECT count(*) FROM message_log WHERE buffer_id=?`,
		"history_blocks": `SELECT count(*) FROM history_blocks WHERE buffer_id=?`,
		"relays":         `SELECT count(*) FROM relays WHERE buffer_id=?`,
	} {
		var n int
		if err := r.store.writer.QueryRowContext(ctx, query, r.lounge).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	page, err := r.reader.Page(ctx, r.help, Latest(), 50)
	if err != nil || len(page.Messages) != 50 || page.Messages[49].Text != "help kept 699" {
		t.Fatal("changed another conversation", err)
	}
	if hits := archiveHits(t, r, SearchRequest{Text: "help kept 650", Limit: 40}); len(hits) != 1 {
		t.Fatal(len(hits))
	}
}

func TestJoiningADeletedChannelStartsANewConversation(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	network, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	r.say(t, line(r.lounge, 0, "ivy", "old line"))
	r.closeChannel(t, r.lounge)
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); err != nil {
		t.Fatal(err)
	}
	// The name is free before the old history is gone.
	again, created, err := r.store.EnsureBuffer(ctx, network.Network, "#Lounge", domain.BufferChannel, false)
	if err != nil || !created || again.ID == r.lounge {
		t.Fatal(again, created, err)
	}
	r.say(t, line(again.ID, 1, "ivy", "new line"))
	r.deleteAll(t)
	page, err := r.reader.Page(ctx, again.ID, Latest(), 50)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "new line" || page.HasOlder {
		t.Fatal(page, err)
	}
}

func TestDeletionRefusesSavedAndGrantedChannelsAndServers(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	room, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	networks, err := r.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := networks[0]
	saved.Config.Channels = []domain.ChannelConfig{{Name: "#LOUNGE"}}
	if err := r.store.UpdateNetwork(ctx, saved, ""); err != nil {
		t.Fatal(err)
	}
	r.closeChannel(t, r.lounge)
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); !errors.Is(err, ErrDeleteOpen) {
		t.Fatal("deleted a saved channel:", err)
	}
	saved.Config.Channels = nil
	if err := r.store.UpdateNetwork(ctx, saved, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `INSERT INTO autobrr_grants (network_id,verifier,channels) VALUES (?,zeroblob(32),'["#Lounge"]')`, room.Network); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); !errors.Is(err, ErrDeleteOpen) {
		t.Fatal("deleted a channel that autobrr reads:", err)
	}
	server, _, err := r.store.EnsureBuffer(ctx, room.Network, domain.ServerBufferName, domain.BufferServer, false)
	if err != nil {
		t.Fatal(err)
	}
	r.closeChannel(t, server.ID)
	if _, err := r.store.BeginDeletion(ctx, server.ID, SojuMark{}, 0); !errors.Is(err, ErrDeleteKind) {
		t.Fatal("deleted the server conversation:", err)
	}
	if n, err := r.reader.DeletionSize(ctx, r.help); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err := r.reader.DeletionSize(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestEventCleanupSkipsADeletedConversation(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	event := line(r.lounge, 1, "ivy", "joins")
	event.Kind = "join"
	r.say(t, event, event)
	plan := r.cleanup(t, CleanupRequest{Kinds: []domain.MessageKind{"join"}})
	batch, ok, err := plan.Next(ctx)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	r.closeChannel(t, r.lounge)
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); err != nil {
		t.Fatal(err)
	}
	if _, removed, err := r.store.CleanEvents(ctx, batch); err != nil || removed != 0 {
		t.Fatal("cleanup stopped on a deleted conversation:", removed, err)
	}
	if steps := r.deleteAll(t); steps == 0 {
		t.Fatal("left the deletion nothing to do")
	}
}

// Removing a compressed block makes SQLite look for messages that still point
// at it. Without an index that look reads all of message_log while chat waits.
func TestRemovingABlockLooksUpItsMessagesByIndex(t *testing.T) {
	r := openRooms(t)
	var id, parent, unused int
	var plan string
	if err := r.store.writer.QueryRowContext(t.Context(), `EXPLAIN QUERY PLAN SELECT 1 FROM message_log WHERE block_id=?`, 1).Scan(&id, &parent, &unused, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "messages_archived") {
		t.Fatal("the block lookup reads", plan)
	}
}

// A grant that commits after the deletion first looked must not be revoked
// by the save that drops the channel: the save itself looks again.
func TestDroppingAChannelForDeletionKeepsAGrantIssuedMeanwhile(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	networks, err := r.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	network := networks[0]
	network.Config.Channels = []domain.ChannelConfig{{Name: "#lounge"}, {Name: "#help"}}
	if err := r.store.UpdateNetwork(ctx, network, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, `INSERT INTO autobrr_grants (network_id,verifier,channels) VALUES (?,zeroblob(32),'["#lounge","#help"]')`, network.ID); err != nil {
		t.Fatal(err)
	}
	network.Config.Channels = network.Config.Channels[1:]
	err = r.store.UpdateNetwork(ctx, network, "")
	warning, ok := errors.AsType[*AutobrrRevocationError](err)
	if !ok {
		t.Fatal("dropped a channel that autobrr reads:", err)
	}
	if granted, err := r.reader.AutobrrChannels(ctx, network.ID); err != nil || len(granted) != 2 {
		t.Fatal("the grant changed:", granted, err)
	}
	if err := r.store.UpdateNetwork(ctx, network, warning.Revision); err != nil {
		t.Fatal(err)
	}
	if granted, err := r.reader.AutobrrChannels(ctx, network.ID); err != nil || len(granted) != 0 {
		t.Fatal("a confirmed save did not revoke the grant of a dropped channel:", granted, err)
	}
}

func TestADeletedConversationIsHiddenFromReadsThatAlreadyKnowIt(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	secret := line(r.lounge, 0, "ivy", "lounge secret")
	secret.MsgID = "lounge-1"
	kept := line(r.help, 1, "ivy", "help kept")
	kept.MsgID = "help-1"
	r.say(t, secret, kept)
	lines := func(room domain.BufferID) int {
		t.Helper()
		messages, err := r.reader.Range(ctx, room, Span{}, 10, true, true)
		if err != nil {
			t.Fatal(err)
		}
		return len(messages)
	}
	if before := lines(r.lounge); before != 1 {
		t.Fatal(before)
	}
	r.closeChannel(t, r.lounge)
	if _, err := r.store.BeginDeletion(ctx, r.lounge, SojuMark{}, 0); err != nil {
		t.Fatal(err)
	}
	if hidden, visible := lines(r.lounge), lines(r.help); hidden != 0 || visible != 1 {
		t.Error("lines of the deleted and the kept conversation", hidden, visible)
	}
	if id, err := r.reader.ByMsgID(ctx, r.lounge, "lounge-1"); !errors.Is(err, ErrNotFound) {
		t.Error("found a deleted message", id, err)
	}
	if _, err := r.reader.ByMsgID(ctx, r.help, "help-1"); err != nil {
		t.Error(err)
	}
}

func TestAReplyNeverShowsAMessageOfAnotherConversation(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	stored := r.say(t, line(r.lounge, 0, "ivy", "lounge secret"), line(r.help, 1, "sky", "help kept"))
	if _, err := r.store.writer.ExecContext(ctx, `UPDATE message_log SET reply_to=?,reply_kind='explicit' WHERE id=?`, stored[0].ID, stored[1].ID); err != nil {
		t.Fatal(err)
	}
	message, err := r.reader.Message(ctx, stored[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if reply := message.Reply; reply != nil && (!reply.Unavailable || reply.Nick != "" || reply.Snippet != "" || reply.Body != "") {
		t.Fatalf("%+v", *reply)
	}
}
