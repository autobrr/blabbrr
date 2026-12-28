package ircconn

import (
	"slices"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestOneTimeRetryDoesNotRepeatTheSuccessfulPrefix(t *testing.T) {
	s := &Session{onceSent: true}
	var sent, written []string
	s.config.OnceCommands = []domain.PreparedInvite{{ID: "c1", Command: "Gate first"}, {ID: "c3", Command: "Gate second"}}
	s.config.OnceSent = func(ids []string) { sent = append(sent, ids...) }
	s.config.BeginOnce = func() bool { return false }
	s.sendOnce(func(_, _ string) error { t.Fatal("the old connection wrote a command"); return nil })
	s.config.BeginOnce = func() bool { return true }
	first := true
	write := func(_, text string) error {
		if text == "second" && first {
			first = false
			return ErrOffline
		}
		written = append(written, text)
		return nil
	}
	s.sendOnce(write)
	if s.onceSent || !slices.Equal(sent, []string{"c1"}) {
		t.Fatal("partial success was lost")
	}
	s.onceSent = true
	s.sendOnce(write)
	if !s.onceSent || !slices.Equal(sent, []string{"c1", "c3"}) || !slices.Equal(written, []string{"first", "second"}) {
		t.Fatal("the retry did not send exactly the remaining command")
	}
}

func TestDelayedInviteEchoStaysPrivateAfterOtherMessages(t *testing.T) {
	s := &Session{}
	s.expectLocked(&awaited{command: "PRIVMSG", target: "Gate", payload: "enter disposable", hidden: true, private: true})
	s.expectLocked(&awaited{command: "PRIVMSG", target: "other", payload: "ordinary", hidden: true})
	for _, item := range s.awaited {
		item.sent = time.Now().Add(-2 * echoMemory)
	}
	s.expectLocked(&awaited{command: "PRIVMSG", target: "#chat", payload: "normal"})
	if len(s.awaited) != 2 || s.claimedLocked("PRIVMSG", "gate", "enter disposable", "") < 0 {
		t.Fatal("the next message discarded a pending private invite echo")
	}
	if s.claimedLocked("PRIVMSG", "gate", "other", "") >= 0 {
		t.Fatal("an unrelated message was hidden")
	}
	s.refusedAt("401", "gate")
	if s.claimedLocked("PRIVMSG", "gate", "enter disposable", "") < 0 {
		t.Fatal("an unrelated refusal exposed a late sign-in echo")
	}
	s.dropAwaitedLocked()
	if s.claimedLocked("PRIVMSG", "gate", "enter disposable", "") >= 0 {
		t.Fatal("a private expectation carried over to a replacement connection")
	}
}

func TestAHiddenCommandTakesOtherWordsForItsEchoOnlyWhileItIsRecent(t *testing.T) {
	for _, row := range []struct {
		age  time.Duration
		want int
	}{{time.Second, 0}, {echoMemory - time.Second, 0}, {echoMemory + time.Second, -1}} {
		session := &Session{awaited: []*awaited{{command: "PRIVMSG", target: "#chat", payload: "the pass phrase", sent: time.Now().Add(-row.age), waiting: true, hidden: true}}}
		if got := session.claimedLocked("PRIVMSG", "#chat", "THE PASS PHRASE", ""); got != row.want {
			t.Errorf("%s after a hidden command, other words in the same chat matched entry %d, want %d", row.age, got, row.want)
		}
		if got := session.claimedLocked("PRIVMSG", "#chat", "the pass phrase", ""); got != 0 {
			t.Errorf("%s after a hidden command, its own words matched entry %d, want them hidden however late", row.age, got)
		}
		if got := session.claimedLocked("PRIVMSG", "#other", "THE PASS PHRASE", ""); got != -1 {
			t.Errorf("%s after a hidden command, a line in another chat matched entry %d", row.age, got)
		}
	}
}

func TestAnAwayRefusalIsOneThatNamesTheCommand(t *testing.T) {
	for _, row := range []struct {
		command string
		params  []string
		want    string
	}{
		{"263", []string{"silt", "AWAY", "used recently"}, "used recently"},
		{"263", []string{"silt", "away", " "}, "The server refused the away message"},
		{"263", []string{"silt", "LIST", "used recently"}, ""},
		{"263", []string{"AWAY"}, ""},
		{"421", []string{"silt", "AWAY", "Unknown command"}, "Unknown command"},
		{"421", []string{"silt", "WHOIS", "Unknown command"}, ""},
		{"429", []string{"silt", "Too Many aways - Flood Protection activated"}, "Too Many aways - Flood Protection activated"},
		{"429", nil, ""},
		{"FAIL", []string{"AWAY", "RATE_LIMITED", "Slow down"}, "Slow down"},
		{"FAIL", []string{"NICK", "RATE_LIMITED", "Slow down"}, ""},
		{"306", []string{"silt", "AWAY"}, ""},
		{"NOTICE", []string{"AWAY", "AWAY"}, ""},
	} {
		reason, refused := awayRefusal(ircmsg.Message{Command: row.command, Params: row.params})
		if reason != row.want || refused != (row.want != "") {
			t.Errorf("%s %q reads as the refusal %q (%t), want %q", row.command, row.params, reason, refused, row.want)
		}
	}
}
