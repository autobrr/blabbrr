package bouncer

import (
	"errors"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

func TestOpeningAChatSendsNothingAndClosingKeepsTheConversation(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	send := func(room domain.BufferID, text, tag string) Sent {
		t.Helper()
		sent, err := chat.bouncer.Send(ctx, SendRequest{Buffer: room, Text: text, ClientTag: tag})
		if err != nil {
			t.Fatal(err)
		}
		return sent
	}
	opened := send(chat.lounge, "/query Zeph", "first")
	room := opened.Opened
	if room == 0 || len(opened.Messages) != 0 || chat.bufferNamed(t, "Zeph").Newest != 0 {
		t.Fatalf("opening an empty private chat gave %+v", opened)
	}
	chat.server.Say("Zeph", "reader", "first line")
	chat.waitFor(t, "private message", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Buffer == room && line.Message.Text == "first line"
	})
	closeChat := func(tag string) {
		t.Helper()
		send(room, "/close", tag)
		closed := chat.bufferNamed(t, "Zeph")
		if !closed.Closed || closed.Newest == 0 || closed.ReadUpTo != closed.Newest || closed.Mentions != 0 {
			t.Fatalf("closed chat: %+v", closed)
		}
	}
	closeChat("close")
	if reopened := send(chat.status, "/QUERY zeph", "again"); reopened.Opened != room || len(reopened.Messages) != 0 || chat.bufferNamed(t, "Zeph").Closed {
		t.Fatalf("reopened chat: %+v, want the same chat %d", reopened, room)
	}
	closeChat("close-again")
	chat.server.Say("ZEPH", "reader", "second line")
	chat.waitFor(t, "a message reopening the chat", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Buffer == room && line.Message.Text == "second line"
	})
	if chat := chat.bufferNamed(t, "Zeph"); chat.Closed || chat.Unread != 1 || chat.Mentions != 1 {
		t.Fatalf("chat after incoming message: %+v", chat)
	}
	page, err := chat.reader.Page(ctx, room, history.Latest(), 10)
	if err != nil || len(page.Messages) != 2 || page.Messages[0].Text != "first line" || page.Messages[1].Text != "second line" {
		t.Fatalf("history after reopen: %+v, %v", page, err)
	}
}

func TestAPrivateChatInUseTellsWhenThePersonChangesNick(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	config := ircconn.Config{Address: chat.server.Addr(), Nick: "mira", Channels: []ircconn.Channel{{Name: "#lounge"}}, Timing: fastTiming}
	person := ircconn.Start(ctx, config, quietSink{})
	t.Cleanup(person.Stop)
	rename := func(from, to string) {
		t.Helper()
		if _, err := person.Rename(ctx, to); err != nil {
			t.Fatal(err)
		}
		chat.waitFor(t, "the new nick in the channel", func(event domain.Event) bool {
			line, ok := event.(domain.MessageAppended)
			return ok && line.Message.Buffer == chat.lounge && line.Message.Kind == domain.KindNick && line.Message.Nick == from && line.Message.Text == to
		})
	}
	chat.waitFor(t, "mira in the channel", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Kind == domain.KindJoin && line.Message.Nick == "mira"
	})
	if _, err := chat.bouncer.Send(ctx, SendRequest{Buffer: chat.lounge, Text: "/msg mira are you there?", ClientTag: "hello"}); err != nil {
		t.Fatal(err)
	}
	room := chat.bufferNamed(t, "mira").ID
	rename("mira", "mira_afk")
	rename("mira_afk", "mira")
	if _, err := chat.bouncer.Send(ctx, SendRequest{Buffer: room, Text: "/close", ClientTag: "close"}); err != nil {
		t.Fatal(err)
	}
	rename("mira", "mira_bed")
	page, err := chat.reader.Page(ctx, room, history.Latest(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, message := range page.Messages {
		got = append(got, message.Nick+" "+string(message.Kind)+" "+message.Text)
	}
	if want := []string{"reader message are you there?", "mira nick mira_afk", "mira_afk nick mira"}; !slices.Equal(got, want) {
		t.Fatalf("the private chat holds %q, want %q", got, want)
	}
	buffers, err := chat.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if buffer.Kind == domain.BufferQuery && (buffer.ID != room || !buffer.Closed || buffer.Unread != 0) {
			t.Fatalf("a nick change opened or marked a chat: %+v", buffer)
		}
	}
}

func TestAnOpenPrivateChatTellsNickChangesAfterARestart(t *testing.T) {
	chat := startChat(t)
	ctx := t.Context()
	for _, nick := range []string{"mira", "ivy"} {
		if _, err := chat.bouncer.Send(ctx, SendRequest{Buffer: chat.lounge, Text: "/query " + nick, ClientTag: nick}); err != nil {
			t.Fatal(err)
		}
	}
	open, closed := chat.bufferNamed(t, "mira").ID, chat.bufferNamed(t, "ivy").ID
	if _, err := chat.bouncer.Send(ctx, SendRequest{Buffer: closed, Text: "/close", ClientTag: "close"}); err != nil {
		t.Fatal(err)
	}
	chat.stop()
	reopened := restart(t, chat)
	_, events, err := reopened.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(events.Close)
	chat.events = events
	chat.waitFor(t, "the channel after the restart", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Buffer == chat.lounge && line.Message.Kind == domain.KindJoin && line.Message.Self
	})
	config := ircconn.Config{Address: chat.server.Addr(), Nick: "mira", Channels: []ircconn.Channel{{Name: "#lounge"}}, Timing: fastTiming}
	person := ircconn.Start(ctx, config, quietSink{})
	t.Cleanup(person.Stop)
	chat.waitFor(t, "mira in the channel", func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Kind == domain.KindJoin && line.Message.Nick == "mira"
	})
	for _, nick := range []string{"ivy", "mira"} {
		if _, err := person.Rename(ctx, nick); err != nil {
			t.Fatal(err)
		}
		chat.waitFor(t, "the change to "+nick+" in the private chat", func(event domain.Event) bool {
			line, ok := event.(domain.MessageAppended)
			return ok && line.Message.Buffer == open && line.Message.Kind == domain.KindNick && line.Message.Text == nick
		})
	}
	page, err := chat.reader.Page(ctx, closed, history.Latest(), 10)
	if err != nil {
		t.Fatal(err)
	}
	room, err := chat.reader.Buffer(ctx, closed)
	if err != nil {
		t.Fatal(err)
	}
	if !room.Closed || len(page.Messages) != 0 {
		t.Fatalf("a nick change reached the closed chat: %+v %+v", room, page.Messages)
	}
}

// quietSink is another person's client, which has nothing to show.
type quietSink struct{}

func (quietSink) Line(ircconn.Line)                 {}
func (quietSink) Status(ircconn.Status)             {}
func (quietSink) Members(string, domain.NickChange) {}
func (quietSink) Topic(string, domain.Topic)        {}
func (quietSink) Person(domain.PersonChange)        {}

func TestPrivateChatCommandsRejectOtherDestinations(t *testing.T) {
	for _, line := range []string{"/query", "/query #chat", "/query &local", "/query *", "/query a,b", "/query a\tb", "/query :bob", "/query bob\nother", "/close", "/msg Bob"} {
		if _, err := parseCommand(line, domain.Buffer{Kind: domain.BufferChannel, Name: "#chat"}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: got %v, want invalid command", line, err)
		}
	}
	if _, err := parseCommand("/close #other", domain.Buffer{Kind: domain.BufferQuery}); !errors.Is(err, ErrInvalid) {
		t.Errorf("closing another room: %v", err)
	}
}
