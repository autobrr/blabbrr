package ircconn

import (
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
)

func TestAHiddenCommandTakesOtherWordsForItsEchoOnlyWhileItIsRecent(t *testing.T) {
	for _, row := range []struct {
		age  time.Duration
		want int
	}{{time.Second, 0}, {echoMemory - time.Second, 0}, {echoMemory + time.Second, -1}} {
		session := &Session{awaited: []*awaited{{command: "PRIVMSG", target: "#chat", payload: "the pass phrase", sent: time.Now().Add(-row.age), waiting: true, hidden: true}}}
		if got := session.claimedLocked("PRIVMSG", "#chat", "THE PASS PHRASE"); got != row.want {
			t.Errorf("%s after a hidden command, other words in the same chat matched entry %d, want %d", row.age, got, row.want)
		}
		if got := session.claimedLocked("PRIVMSG", "#chat", "the pass phrase"); got != 0 {
			t.Errorf("%s after a hidden command, its own words matched entry %d, want them hidden however late", row.age, got)
		}
		if got := session.claimedLocked("PRIVMSG", "#other", "THE PASS PHRASE"); got != -1 {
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
