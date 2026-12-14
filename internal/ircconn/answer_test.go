package ircconn

import (
	"strconv"
	"testing"

	"github.com/ergochat/irc-go/ircmsg"
)

func TestWhoisKeepsOnlyWhatTheServerSaysAboutThatPerson(t *testing.T) {
	answer := whoisAnswer{found: Whois{Nick: "zeph"}}
	line := func(code string, params ...string) ircmsg.Message {
		return ircmsg.MakeMessage(nil, "irc.example", code, append([]string{"silt"}, params...)...)
	}
	for _, passing := range []ircmsg.Message{
		line("311", "mira", "mira", "host", "*", "Mira"),
		line("486", "Zeph", "You must log in with services to message this user"),
		line("NOTICE", "zeph", "hello"),
		line("311"),
	} {
		if answer.take(passing) || len(answer.found.Replies) != 0 {
			t.Fatalf("%s %v counted towards the answer: %+v", passing.Command, passing.Params, answer.found)
		}
	}
	for seat := range maxWhoisReplies + 6 {
		if answer.take(line("319", "Zeph", "#room"+strconv.Itoa(seat))) {
			t.Fatal("a line of channels ended the answer")
		}
	}
	if len(answer.found.Replies) != maxWhoisReplies || answer.found.Nick != "Zeph" || answer.found.Server != "irc.example" {
		t.Fatalf("the answer kept %d lines for %q from %q, want the first %d under the spelling of the server", len(answer.found.Replies), answer.found.Nick, answer.found.Server, maxWhoisReplies)
	}
	if !answer.take(line("318", "zeph", "End of /WHOIS list")) || answer.missing != "" {
		t.Fatalf("the end of the list did not end the answer, or left %q as a refusal", answer.missing)
	}
	gone := whoisAnswer{found: Whois{Nick: "nobody"}}
	if !gone.take(line("401", "nobody", " No such nick/channel ")) || gone.missing != "No such nick/channel" {
		t.Fatalf("a nick the server does not know left %q, want the reason of the server", gone.missing)
	}
}

func TestOnlyYourOwnNickChangeAnswersARename(t *testing.T) {
	from := func(source, command string, params ...string) ircmsg.Message {
		return ircmsg.MakeMessage(nil, source, command, params...)
	}
	answer := nickAnswer{asked: "Wanderer", before: "silt"}
	for _, passing := range []ircmsg.Message{
		from("zeph!z@host", "NICK", "wander"),
		from("silt!s@host", "NICK", "elsewhere"),
		from("silt!s@host", "NICK", ""),
		from("silt!s@host", "NICK"),
		from("irc.example", "401", "silt", "wanderer", "No such nick"),
		from("irc.example", "433"),
		from("irc.example", "433", "silt", "reader", "Nickname is already in use"),
		from("irc.example", "437", "silt", "#channel", "Nick/channel is temporarily unavailable"),
	} {
		if answer.take(passing) || answer.taken != "" || answer.refusal != "" {
			t.Fatalf("%s %v from %s answered the rename: %+v", passing.Command, passing.Params, passing.Source, answer)
		}
	}
	if !answer.take(from("SILT!s@host", "NICK", "wander")) || answer.taken != "wander" {
		t.Fatalf("your own change to a shortened nick left %+v, want wander taken", answer)
	}
	refused := nickAnswer{asked: "mira", before: "silt"}
	if !refused.take(from("irc.example", "433", "silt", "mira", " Nickname is already in use ")) || refused.refusal != "Nickname is already in use" {
		t.Fatalf("a nick in use left %+v, want the reason of the server", refused)
	}
	cut := nickAnswer{asked: "wandererofthewoods", before: "silt"}
	if !cut.take(from("irc.example", "433", "silt", "Wanderero", "Nickname is already in use")) || cut.refusal == "" {
		t.Fatalf("a refusal that names the nick as the server cut it left %+v", cut)
	}
	fast := nickAnswer{asked: "mira", before: "silt"}
	if !fast.take(from("irc.example", "438", "silt", "other", "Nick change too fast")) || fast.refusal != "Nick change too fast" {
		t.Fatalf("a refusal that names no nick left %+v", fast)
	}
	silent := nickAnswer{asked: "mira", before: "silt"}
	if !silent.take(from("irc.example", "432", "silt", "mira", " ")) || silent.refusal != "The server refused the nick" {
		t.Fatalf("a refusal without a reason left %+v", silent)
	}
}
