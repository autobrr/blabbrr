package ircserver

import (
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAnIRCClientCannotReplyToAnUnknownAudience(t *testing.T) {
	w := startWorld(t, testLimits)
	heard := make(chan simnet.Heard, 64)
	w.network.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		case <-t.Context().Done():
		}
	})
	client := w.dial(t, "goguma")
	client.signInSASL("silt", w.token, "draft/chathistory", "batch", "message-tags")
	client.expectCommand("366")
	lounge, err := w.store.Reader().BufferNamed(t.Context(), w.id, "#lounge")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.Append(t.Context(),
		history.Draft{Buffer: lounge.ID, Time: domain.UnixMilli(time.Now().Truncate(time.Second).UnixMilli()), Kind: domain.KindMessage, Nick: "zeph", Text: "erased", AudienceUnknown: true},
		history.Draft{Buffer: lounge.ID, Time: domain.UnixMilli(time.Now().UnixMilli()), Kind: domain.KindMessage, Nick: "zeph", Text: "known"}); err != nil {
		t.Fatal(err)
	}
	client.send("CHATHISTORY LATEST #lounge * 2")
	_, lines := client.readBatch("chathistory")
	erased, known := tagOf(lines[0], "msgid"), tagOf(lines[1], "msgid")
	for _, tag := range []string{"+draft/reply", "+reply"} {
		client.send("@" + tag + "=" + erased + " NOTICE #lounge :refused")
		client.send("@" + tag + "=" + erased + " PRIVMSG #lounge :refused")
		if answer := client.expectCommand("404"); !strings.HasSuffix(last(answer), "You can’t reply because soju didn’t save who could read this message. You can still write a new message.") {
			t.Errorf("the reply was refused with %q", last(answer))
		}
	}
	client.send("PRIVMSG #lounge :new")
	client.send("@+draft/reply=" + known + " PRIVMSG #lounge :yes")
	for _, want := range []string{"new", "yes"} {
		select {
		case got := <-heard:
			if got.Text != want {
				t.Errorf("the network heard %q, want %q", got.Text, want)
			}
		case <-time.After(waitLimit):
			t.Fatalf("the network never heard %q", want)
		}
	}
}
