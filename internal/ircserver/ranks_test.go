package ircserver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func spoken(messages []ircmsg.Message, commands ...string) []string {
	var lines []string
	for _, message := range messages {
		if slices.Contains(commands, message.Command) && strings.HasSuffix(message.Params[0], "#lounge") {
			lines = append(lines, message.Nick()+" "+message.Command+" "+message.Params[0]+" "+last(message))
		}
	}
	return lines
}

func TestReplayedLinesKeepTheRankTheyWentTo(t *testing.T) {
	w := startWorld(t, testLimits)
	heard := make(chan simnet.Heard, 64)
	w.network.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		default:
		}
	})
	w.network.Join("zeph", "#lounge")

	live := w.dial(t, "weechat")
	live.signInSASL("silt", w.token, "echo-message", "message-tags", "draft/chathistory")
	live.expectCommand("366")
	live.sync("ready")
	w.network.Say("zeph", "#lounge", "hello all")
	w.network.Say("zeph", "@#lounge", "staff question")
	w.network.Say("zeph", "+#lounge", "voiced \x02question\x02")
	w.network.Say("zeph", "%#lounge", "\x01ACTION waves\x01")
	w.network.Notice("zeph", "@#lounge", "\x0304careful\x03 now")
	w.network.SetTopic("zeph", "#lounge", "@#lounge: ask them for help")
	_, delivered := live.expect("the topic", func(message ircmsg.Message) bool { return message.Command == "TOPIC" })
	live.send("PRIVMSG @#lounge :mine")
	delivered = append(delivered, live.expectCommand("PRIVMSG"))
	w.network.Say("zeph", "#lounge", "that is all")
	delivered = append(delivered, live.expectCommand("PRIVMSG"))
	want := []string{
		"zeph PRIVMSG #lounge hello all",
		"zeph PRIVMSG @#lounge staff question",
		"zeph PRIVMSG +#lounge voiced \x02question\x0f",
		"zeph PRIVMSG %#lounge \x01ACTION waves\x01",
		"zeph NOTICE @#lounge \x0304careful\x0f now",
		"reader PRIVMSG @#lounge mine",
		"zeph PRIVMSG #lounge that is all",
	}
	if got := spoken(delivered, "PRIVMSG", "NOTICE"); !slices.Equal(got, want) {
		t.Fatalf("live delivery gave\n%q, want\n%q", got, want)
	}

	asking := w.dial(t, "goguma")
	asking.signInSASL("silt", w.token, "draft/chathistory", "draft/event-playback", "batch", "message-tags")
	asking.expectCommand("366")
	asking.send("CHATHISTORY LATEST #lounge * 50")
	_, lines := asking.readBatch("chathistory")
	if got := spoken(lines, "PRIVMSG", "NOTICE"); !slices.Equal(got, want) {
		t.Errorf("CHATHISTORY gave\n%q, want\n%q", got, want)
	}
	if got := spoken(lines, "TOPIC"); !slices.Equal(got, []string{"zeph TOPIC #lounge @#lounge: ask them for help"}) {
		t.Errorf("CHATHISTORY gave the topic %q", got)
	}

	waiting := w.dial(t, "irssi")
	waiting.signInPass("silt", w.token, "server-time", "batch")
	waiting.expectCommand("366")
	_, backlog := waiting.readBatch("chathistory")
	if got := spoken(backlog, "PRIVMSG", "NOTICE"); !slices.Equal(got, want) {
		t.Errorf("the backlog gave\n%q, want\n%q", got, want)
	}

	for text, recipient := range map[string]string{"staff question": "@#lounge", "voiced \x02question\x0f": "+#lounge", "hello all": "#lounge"} {
		index := slices.IndexFunc(lines, func(message ircmsg.Message) bool { return strings.HasSuffix(last(message), text) })
		if index < 0 {
			t.Fatalf("%q is missing from the history", text)
		}
		asking.send("@+draft/reply=" + tagOf(lines[index], "msgid") + " PRIVMSG " + lines[index].Params[0] + " :answer to " + text)
		deadline := time.After(waitLimit)
		for answered := false; !answered; {
			select {
			case line := <-heard:
				if line.Text != "answer to "+text {
					continue
				}
				answered = true
				if line.Target != recipient {
					t.Errorf("the answer to %q went to %q, want %q", text, line.Target, recipient)
				}
			case <-deadline:
				t.Fatalf("the network never heard the answer to %q", text)
			}
		}
	}
}
