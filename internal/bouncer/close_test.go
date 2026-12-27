package bouncer

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (c chat) says(t *testing.T, nick, text string) domain.Buffer {
	t.Helper()
	c.server.Say(nick, "reader", text)
	c.waitFor(t, text, func(event domain.Event) bool {
		line, ok := event.(domain.MessageAppended)
		return ok && line.Message.Text == text
	})
	return c.bufferNamed(t, nick)
}

func (c chat) closing(t *testing.T, rooms ...domain.Buffer) []domain.CloseOutcome {
	t.Helper()
	wanted := make([]domain.ChatState, len(rooms))
	for index, room := range rooms {
		wanted[index] = room.ChatState()
	}
	answers, err := c.bouncer.CloseChats(t.Context(), wanted)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := make([]domain.CloseOutcome, len(answers))
	for index, answer := range answers {
		outcomes[index] = answer.Outcome
	}
	return outcomes
}

func TestALineBeforeClosingKeepsTheChatAndALineAfterReopensIt(t *testing.T) {
	chat := startChat(t)
	stale := chat.says(t, "Zeph", "first line")
	current := chat.says(t, "Zeph", "second line")
	if got := chat.closing(t, stale); got[0] != domain.CloseChanged {
		t.Fatalf("closing with an older state answered %v", got)
	}
	if room := chat.bufferNamed(t, "Zeph"); room.Closed || room.Unread != 2 || room.ReadUpTo != 0 {
		t.Fatalf("the skipped chat is %+v", room)
	}
	if got := chat.closing(t, current); got[0] != domain.CloseDone {
		t.Fatalf("closing with the current state answered %v", got)
	}
	var room domain.Buffer
	chat.waitFor(t, "the closed chat", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		room = changed.Buffer
		return ok && room.ID == current.ID && room.Closed
	})
	chat.waitFor(t, "the read position", func(event domain.Event) bool {
		read, ok := event.(domain.ReadChanged)
		return ok && read.State.Buffer == current.ID && read.State.ReadUpTo == current.Newest && read.State.Unread == 0
	})
	if again := chat.says(t, "Zeph", "third line"); again.Closed || again.ID != current.ID || again.Unread != 1 {
		t.Fatalf("a line after closing left %+v", again)
	}
}

func TestARequestThatLeftBeforeItsTurnClosesNothing(t *testing.T) {
	chat := startChat(t)
	room := chat.says(t, "Zeph", "hello")
	busy, release := make(chan struct{}), make(chan struct{})
	if err := chat.bouncer.enqueue(t.Context(), func(context.Context) {
		close(busy)
		<-release
	}); err != nil {
		t.Fatal(err)
	}
	<-busy
	ctx, leave := context.WithCancel(t.Context())
	var waiting errgroup.Group
	waiting.Go(func() error {
		_, err := chat.bouncer.CloseChats(ctx, []domain.ChatState{room.ChatState()})
		return err
	})
	for len(chat.bouncer.ops) == 0 {
		select {
		case <-time.After(time.Millisecond):
		case <-t.Context().Done():
			t.Fatal("the request never waited")
		}
	}
	leave()
	if err := waiting.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("the request that left answered %v", err)
	}
	close(release)
	if after := chat.says(t, "Zeph", "still here"); after.Closed || after.Unread != 2 || after.StateVersion != room.StateVersion {
		t.Fatalf("the abandoned request changed the chat to %+v", after)
	}
}
