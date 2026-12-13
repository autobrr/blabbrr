package ircconn

import (
	"testing"
	"time"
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
