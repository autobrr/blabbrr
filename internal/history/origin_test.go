package history

import (
	"fmt"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func originFixture(room domain.BufferID, count int) []Draft {
	drafts := make([]Draft, 0, count)
	for n := range count {
		draft := line(room, n, "ivy", fmt.Sprintf("line %d with enough words to compress well", n))
		draft.MsgID = fmt.Sprintf("msg-%d", n)
		draft.Origin = domain.Origin{User: "~ivy@ivy.example", Account: "ivyacct", ReplyTo: fmt.Sprintf("msg-%d", max(n-1, 0))}
		switch n % 4 {
		case 1:
			draft.Kind, draft.Origin.Command = domain.KindNotice, "NOTICE"
		case 2:
			draft.Origin.Command = "PRIVMSG"
		case 3:
			draft.Nick, draft.Origin = "irc.example.net", domain.Origin{Command: "303"}
			draft.Kind = domain.KindNotice
		}
		drafts = append(drafts, draft)
	}
	return drafts
}

func wantOrigin(draft Draft) domain.Origin {
	want := draft.Origin
	if want.Command == "" {
		want.Command = draft.Kind.Command()
	}
	return want
}

func TestIRCOriginSurvivesCompressionIntoHistoryBlocks(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	drafts := originFixture(r.lounge, 300)
	stored := r.say(t, drafts...)
	for index, message := range stored {
		if message.Origin != wantOrigin(drafts[index]) || message.MsgID != drafts[index].MsgID {
			t.Fatalf("appended %d carries %+v %q, want %+v %q", index, message.Origin, message.MsgID, wantOrigin(drafts[index]), drafts[index].MsgID)
		}
	}
	var spelled int
	if err := r.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM message_log WHERE command IS NOT NULL`).Scan(&spelled); err != nil {
		t.Fatal(err)
	}
	if spelled != 75 {
		t.Fatalf("%d rows spell out their command, want only the 75 whose command the kind does not imply", spelled)
	}

	sealForTest(t, r, r.lounge, stored[len(stored)-1].ID)
	var sealed int
	if err := r.store.writer.QueryRowContext(ctx, `SELECT count(*) FROM message_log WHERE block_id IS NOT NULL`).Scan(&sealed); err != nil || sealed == 0 {
		t.Fatalf("%d rows were compressed (%v), want the fixture in history blocks", sealed, err)
	}
	read := func(message domain.Message, index int) {
		t.Helper()
		if message.Origin != wantOrigin(drafts[index]) || message.MsgID != drafts[index].MsgID || message.Text != drafts[index].Text {
			t.Fatalf("read %d as %+v %q %q, want %+v %q %q", index, message.Origin, message.MsgID, message.Text, wantOrigin(drafts[index]), drafts[index].MsgID, drafts[index].Text)
		}
	}
	for index, message := range stored {
		single, err := r.reader.Message(ctx, message.ID)
		if err != nil {
			t.Fatal(err)
		}
		read(single, index)
	}
	page, err := r.reader.Page(ctx, r.lounge, After(stored[99].ID), 100)
	if err != nil {
		t.Fatal(err)
	}
	for offset, message := range page.Messages {
		read(message, 100+offset)
	}
}

func TestLinesStoredBeforeOriginsReadTheCommandOfTheirKind(t *testing.T) {
	r := openRooms(t)
	stored := r.say(t, line(r.lounge, 0, "ivy", "hello"), Draft{Buffer: r.lounge, Time: 1, Kind: domain.KindJoin, Nick: "ivy"})
	if _, err := r.store.writer.ExecContext(t.Context(), `UPDATE message_log SET userhost = NULL, account = NULL, command = NULL, reply_msgid = NULL`); err != nil {
		t.Fatal(err)
	}
	for index, want := range []string{"PRIVMSG", "JOIN"} {
		message, err := r.reader.Message(t.Context(), stored[index].ID)
		if err != nil {
			t.Fatal(err)
		}
		if message.Origin != (domain.Origin{Command: want}) {
			t.Fatalf("an old %s line reads %+v, want only the command %s", message.Kind, message.Origin, want)
		}
	}
}

func TestTheAutoAwayDefaultIsSaved(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	if got, err := r.store.AutoAway(ctx); err != nil || got != (domain.AutoAway{}) {
		t.Fatalf("a new account has auto away %+v (%v), want it off", got, err)
	}
	want := domain.AutoAway{Enabled: true, Message: "on the train", Delay: 45}
	if err := r.store.SaveAutoAway(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveAutoAway(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, err := r.store.AutoAway(ctx); err != nil || got != want {
		t.Fatalf("auto away = %+v (%v), want %+v", got, err, want)
	}
}
