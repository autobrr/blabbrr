package ircserver

import (
	"bufio"
	"context"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func tokenID(t *testing.T, accounts *auth.Accounts, name string) string {
	t.Helper()
	tokens, err := accounts.IRCTokens(t.Context(), "silt")
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(tokens, func(token control.IRCToken) bool { return token.Name == name })
	if index < 0 {
		t.Fatalf("silt has no IRC token %q: %+v", name, tokens)
	}
	return tokens[index].ID
}

func endedForSignIn(t *testing.T, client *ircClient, what string) {
	t.Helper()
	if seen := client.closed(); !has(seen, "ERROR", func(message ircmsg.Message) bool { return strings.Contains(last(message), "no longer works") }) {
		t.Fatalf("after %s the client got %s, want an ERROR", what, render(seen))
	}
}

func TestARevokedSignInEndsTheIRCConnection(t *testing.T) {
	limits := testLimits
	// Only the signal from the accounts can end these clients in time.
	limits.recheck = time.Hour
	w := startWorld(t, limits)
	ctx := t.Context()
	_, phoneSecret, err := w.accounts.IssueIRCToken(ctx, "silt", "phone")
	if err != nil {
		t.Fatal(err)
	}
	weechat := w.dial(t, "weechat")
	weechat.signInPass("silt", w.token)
	phone := w.dial(t, "phone")
	phone.signInPass("silt", phoneSecret)
	irssi := w.dial(t, "irssi")
	irssi.signInPass("silt", password)

	if err := w.accounts.RevokeIRCToken(ctx, "silt", tokenID(t, w.accounts, "weechat")); err != nil {
		t.Fatal(err)
	}
	endedForSignIn(t, weechat, "revoking its token")
	phone.sync("after the revocation")
	irssi.sync("after the revocation")

	if _, err := w.accounts.ResetPassword(ctx, "silt", "a brand new password"); err != nil {
		t.Fatal(err)
	}
	endedForSignIn(t, irssi, "a password reset")
	// IRC tokens outlive password changes.
	phone.sync("after the reset")

	if err := w.accounts.SetDisabled(ctx, "silt", true); err != nil {
		t.Fatal(err)
	}
	endedForSignIn(t, phone, "disabling the user")
}

func TestARevocationFromAnotherProcessEndsTheConnectionAtTheNextCheck(t *testing.T) {
	limits := testLimits
	limits.recheck = 100 * time.Millisecond
	w := startWorld(t, limits)
	weechat := w.dial(t, "weechat")
	weechat.signInPass("silt", w.token)
	weechat.sync("signed in")
	// The command line opens the control store with accounts of its own, so
	// this server hears nothing of the change.
	elsewhere := auth.New(w.control, auth.Options{})
	if err := elsewhere.RevokeIRCToken(t.Context(), "silt", tokenID(t, elsewhere, "weechat")); err != nil {
		t.Fatal(err)
	}
	endedForSignIn(t, weechat, "a revocation from another process")
}

func TestChannelActivityReachesClientsWhenHistorySkipsIt(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	skip := history.EventRule{"join": "skip", "part": "skip", "quit": "skip", "nick": "skip", "mode": "skip", "topic": "skip", "kick": "skip"}
	if err := w.chat.SetLogging(ctx, history.LoggingChange{Rule: skip}); err != nil {
		t.Fatal(err)
	}
	client := w.dial(t, "irssi")
	client.signInPass("silt", password)
	client.expectCommand("366")

	w.network.Join("zeph", "#lounge")
	if join, _ := client.expect("zeph's JOIN", func(message ircmsg.Message) bool { return message.Command == "JOIN" }); join.Nick() != "zeph" || join.Params[0] != "#lounge" {
		t.Fatalf("got %s", render([]ircmsg.Message{join}))
	}
	w.network.Mode("reader", "#lounge", "+v", "zeph")
	if mode := client.expectCommand("MODE"); !slices.Equal(mode.Params, []string{"#lounge", "+v", "zeph"}) {
		t.Fatalf("got %s", render([]ircmsg.Message{mode}))
	}
	w.network.SetTopic("zeph", "#lounge", "quiet topic")
	if topic := client.expectCommand("TOPIC"); last(topic) != "quiet topic" {
		t.Fatalf("got %s", render([]ircmsg.Message{topic}))
	}
	w.network.Part("zeph", "#lounge", "later")
	if part := client.expectCommand("PART"); part.Nick() != "zeph" || last(part) != "later" {
		t.Fatalf("got %s", render([]ircmsg.Message{part}))
	}

	// The client's own JOIN still opens the channel with its members.
	client.send("JOIN #elsewhere")
	if join := client.expectCommand("JOIN"); join.Params[0] != "#elsewhere" || join.Nick() != "reader" {
		t.Fatalf("got %s", render([]ircmsg.Message{join}))
	}
	if names := client.expectCommand("353"); !strings.Contains(last(names), "reader") {
		t.Fatalf("got names %q", last(names))
	}
	client.expectCommand("366")
	client.send("PART #elsewhere")
	if part := client.expectCommand("PART"); part.Params[0] != "#elsewhere" || part.Nick() != "reader" {
		t.Fatalf("got %s", render([]ircmsg.Message{part}))
	}
}

// members follows the member list of one channel through the lines a client
// gets.
func members(channel string, lines []ircmsg.Message, into map[string]bool) {
	for _, line := range lines {
		switch {
		case line.Command == "353" && len(line.Params) >= 4 && line.Params[2] == channel:
			for name := range strings.FieldsSeq(last(line)) {
				nick, _, _ := strings.Cut(strings.TrimLeft(name, "~&@%+"), "!")
				into[nick] = true
			}
		case line.Command == "JOIN" && line.Params[0] == channel:
			into[line.Nick()] = true
		case line.Command == "PART" && line.Params[0] == channel:
			delete(into, line.Nick())
		}
	}
}

func TestAClientRejoinsItsChannelsAfterTheNetworkReconnects(t *testing.T) {
	w := startWorld(t, testLimits)
	w.network.Join("zeph", "#lounge")
	client := w.dial(t, "irssi")
	client.signInPass("silt", password)
	client.expectCommand("366")
	client.sync("ready")

	w.network.DropConnections()
	part, _ := client.expect("the PART for the lost connection", func(message ircmsg.Message) bool { return message.Command == "PART" })
	if part.Params[0] != "#lounge" || part.Nick() != "reader" || !strings.Contains(last(part), "Disconnected") {
		t.Fatalf("the lost connection gave %s", render([]ircmsg.Message{part}))
	}
	// zeph leaves while blabbrr is away or rejoining. The client must not keep
	// zeph in the channel either way.
	w.network.Part("zeph", "#lounge", "gone")
	join, before := client.expect("the JOIN after reconnecting", func(message ircmsg.Message) bool {
		return message.Command == "JOIN" && message.Nick() == "reader"
	})
	if join.Params[0] != "#lounge" {
		t.Fatalf("the rejoin is %s", render([]ircmsg.Message{join}))
	}
	if has(before, "353", nil) {
		t.Fatalf("names came before the rejoin: %s", render(before))
	}
	_, lines := client.expect("the fresh member list", func(message ircmsg.Message) bool { return message.Command == "366" })
	if !has(lines, "353", nil) {
		t.Fatalf("the rejoin came without names: %s", render(lines))
	}
	// A PONG from blabbrr can arrive before the network's PART.
	w.network.Join("ivy", "#lounge")
	_, later := client.expect("the next join from the network", func(m ircmsg.Message) bool {
		return m.Command == "JOIN" && m.Nick() == "ivy" && len(m.Params) != 0 && m.Params[0] == "#lounge"
	})
	lines = append(lines, later...)
	present := map[string]bool{"reader": true}
	members("#lounge", lines, present)
	if present["zeph"] || !present["reader"] {
		t.Fatalf("after reconnecting the client holds %v from %s", present, render(lines))
	}
}

func TestNamesWaitForTheNetworksMemberList(t *testing.T) {
	w := startWorld(t, testLimits)
	w.network.Join("zeph", "#elsewhere")
	client := w.dial(t, "irssi")
	client.signInPass("silt", password)
	client.expectCommand("366")
	w.network.HoldNames()
	client.send("JOIN #elsewhere")
	if join := client.expectCommand("JOIN"); join.Params[0] != "#elsewhere" {
		t.Fatalf("got %s", render([]ircmsg.Message{join}))
	}
	if seen := client.sync("held"); has(seen, "366", nil) {
		t.Fatalf("NAMES ended before the network sent its list: %s", render(seen))
	}
	// The network stays quiet past the wait, so the client gets what is
	// known and then the full list once it arrives.
	known, _ := client.expect("the names known so far", func(message ircmsg.Message) bool { return message.Command == "353" })
	if fields := strings.Fields(last(known)); !slices.Contains(fields, "reader") || slices.Contains(fields, "zeph") {
		t.Fatalf("the early names are %q", last(known))
	}
	client.expectCommand("366")
	w.network.ReleaseNames()
	full, _ := client.expect("the full names", func(message ircmsg.Message) bool { return message.Command == "353" })
	if fields := strings.Fields(last(full)); !slices.Contains(fields, "reader") || !slices.Contains(fields, "zeph") {
		t.Fatalf("the full names are %q", last(full))
	}
	client.expectCommand("366")
}

func TestCAPENDAbortsSASLAndCAPLSReadsTheVersionAsANumber(t *testing.T) {
	w := startWorld(t, testLimits)
	client := w.dial(t, "halloy")
	for version, values := range map[string]bool{"1000": true, "31": false} {
		client.send("CAP LS " + version)
		offered := strings.Fields(last(client.expectCommand("CAP")))
		if got := slices.Contains(offered, "sasl=PLAIN"); got != values {
			t.Fatalf("CAP LS %s offered %v", version, offered)
		}
	}
	client.send("CAP REQ :sasl")
	client.expectCommand("CAP")
	client.send("AUTHENTICATE PLAIN")
	client.expectCommand("AUTHENTICATE")
	client.send("PASS :"+w.token, "NICK halloy", "USER silt 0 * :halloy", "CAP END")
	_, seen := client.expect("the welcome", func(message ircmsg.Message) bool { return message.Command == "001" })
	if !has(seen, "906", nil) {
		t.Fatalf("CAP END during SASL gave %s, want 906", render(seen))
	}
}

func TestAClientsReplyKeepsItsTarget(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	heard := make(chan simnet.Heard, 64)
	w.network.OnHeard(func(h simnet.Heard) {
		select {
		case heard <- h:
		default:
		}
	})
	w.network.Join("zeph", "#lounge")
	watching, unwatch := context.WithCancel(ctx)
	defer unwatch()
	_, web, err := w.chat.Watch(watching)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(web.Close)
	webSaw := func(text string) domain.Message {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case event := <-web.Events():
				if appended, ok := event.(domain.MessageAppended); ok && appended.Message.Text == text {
					return appended.Message
				}
			case <-deadline:
				t.Fatalf("the web client never saw %q", text)
			}
		}
	}
	weechat := w.dial(t, "weechat")
	weechat.signInSASL("silt", w.token, "echo-message", "message-tags")
	weechat.sync("ready")

	w.network.Say("zeph", "#lounge", "question?")
	asked, _ := weechat.expect("zeph's question", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && message.Nick() == "zeph" })
	present, msgid := asked.GetTag("msgid")
	if !present || msgid == "" {
		t.Fatalf("zeph's line has no msgid: %s", render([]ircmsg.Message{asked}))
	}
	question := webSaw("question?")

	weechat.send("@+draft/reply=" + msgid + " PRIVMSG #lounge :answer")
	echo, _ := weechat.expect("the echo", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && message.Nick() == "reader" })
	if _, reply := echo.GetTag("+draft/reply"); reply != msgid {
		t.Fatalf("the echo is %s, want +draft/reply=%s", render([]ircmsg.Message{echo}), msgid)
	}
	if answer := webSaw("answer"); answer.Reply == nil || answer.Reply.To != question.ID {
		t.Fatalf("the stored answer replies to %+v, want message %d", answer.Reply, question.ID)
	}
	deadline := time.After(waitLimit)
	for {
		select {
		case got := <-heard:
			if got.Text != "answer" {
				continue
			}
			if got.Tags["+draft/reply"] != msgid {
				t.Fatalf("the network heard tags %v", got.Tags)
			}
			return
		case <-deadline:
			t.Fatal("the network never heard the answer")
		}
	}
}

func TestKeepTagNeedsEachTagsCapability(t *testing.T) {
	for _, test := range []struct {
		tag   string
		caps  []string
		wants bool
	}{
		{"time", []string{"message-tags"}, false},
		{"time", []string{"server-time"}, true},
		{"account", []string{"message-tags"}, false},
		{"account", []string{"account-tag"}, true},
		{"msgid", []string{"server-time", "account-tag"}, false},
		{"msgid", []string{"message-tags"}, true},
		{"+draft/reply", []string{"message-tags"}, true},
	} {
		known := make(caps)
		for _, name := range test.caps {
			known[name] = true
		}
		if got := keepTag(test.tag, known); got != test.wants {
			t.Errorf("keepTag(%q) with %v = %v, want %v", test.tag, test.caps, got, test.wants)
		}
	}
}

// pipeClient is a client whose lines the test reads from the other end of a
// pipe.
func pipeClient(t *testing.T) (*attached, func() ircmsg.Message) {
	t.Helper()
	ours, theirs := net.Pipe()
	t.Cleanup(func() { _ = theirs.Close() })
	c := newClient(t.Context(), ours, testLimits, zerolog.Nop())
	t.Cleanup(c.cancel)
	c.setNick("renamed")
	a := &attached{c: c, tagPrefix: "irc-test-", selfUser: "~reader@reader.sim", buffers: make(map[domain.BufferID]domain.Buffer), joined: make(map[string]string), pending: make(map[domain.BufferID]time.Time), partial: make(map[domain.BufferID]bool), replayed: make(map[domain.BufferID]domain.MessageID)}
	a.watch = &networkWatch{c: c}
	reader := bufio.NewReader(theirs)
	next := func() ircmsg.Message {
		t.Helper()
		if err := theirs.SetReadDeadline(time.Now().Add(waitLimit)); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		message, err := ircmsg.ParseLine(strings.TrimRight(line, "\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	return a, next
}

func TestOwnLinesKeepTheirNickAndSharedLinesGoOutOnce(t *testing.T) {
	a, next := pipeClient(t)
	lounge := domain.Buffer{ID: 1, Network: 1, Kind: domain.BufferChannel, Name: "#lounge"}
	a.buffers[lounge.ID] = lounge

	a.message(domain.Message{Buffer: lounge.ID, Kind: domain.KindMessage, Nick: "reader", Text: "before the rename", Self: true}, lounge)
	if line := next(); line.Source != "reader!~reader@reader.sim" || last(line) != "before the rename" {
		t.Fatalf("an older own line went out as %s", render([]ircmsg.Message{line}))
	}

	a.event(domain.ActivityUnlogged{Message: domain.Message{Buffer: lounge.ID, Kind: domain.KindJoin, Nick: "zeph", Origin: domain.Origin{User: "zeph@zeph.sim"}}})
	if line := next(); line.Command != "JOIN" || line.Source != "zeph!zeph@zeph.sim" {
		t.Fatalf("an unlogged JOIN went out as %s", render([]ircmsg.Message{line}))
	}

	quit := func(nick string) domain.Message {
		return domain.Message{Buffer: lounge.ID, Kind: domain.KindQuit, Nick: nick, Text: "bye", Time: 1000}
	}
	// Two quits reported in two shared channels, interleaved.
	for _, nick := range []string{"ada", "bryn", "ada", "bryn"} {
		a.message(quit(nick), lounge)
	}
	for _, nick := range []string{"c0", "c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9", "c10", "c11", "c12", "c13", "c14", "c15"} {
		a.message(quit(nick), lounge)
	}
	// ada's line is long forgotten, so a fresh one goes out again.
	a.message(quit("ada"), lounge)
	var got []string
	for range 19 {
		line := next()
		if line.Command != "QUIT" {
			t.Fatalf("got %s", render([]ircmsg.Message{line}))
		}
		got = append(got, line.Nick())
	}
	if got[0] != "ada" || got[1] != "bryn" || got[2] != "c0" || got[18] != "ada" {
		t.Fatalf("the quits went out as %v", got)
	}
}

func TestADeletedChannelPartsTheClientAndARejoinStartsAfresh(t *testing.T) {
	w := startWorld(t, testLimits)
	client := w.dial(t, "irssi")
	client.signInPass("silt", password)
	client.expectCommand("366")
	client.sync("ready")

	buffers, err := w.store.Reader().Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(buffers, func(b domain.Buffer) bool { return b.Name == "#lounge" })
	if at < 0 {
		t.Fatal("no #lounge")
	}
	if err := w.chat.DeleteConversation(t.Context(), buffers[at].ID); err != nil {
		t.Fatal(err)
	}
	part, _ := client.expect("the PART for the deleted channel", func(message ircmsg.Message) bool { return message.Command == "PART" })
	if part.Params[0] != "#lounge" || part.Nick() != "reader" {
		t.Fatalf("the deletion gave %s", render([]ircmsg.Message{part}))
	}

	client.send("JOIN #lounge")
	join, _ := client.expect("the JOIN after rejoining", func(message ircmsg.Message) bool {
		return message.Command == "JOIN" && message.Nick() == "reader"
	})
	if join.Params[0] != "#lounge" {
		t.Fatalf("the rejoin is %s", render([]ircmsg.Message{join}))
	}
	_, lines := client.expect("the member list after rejoining", func(message ircmsg.Message) bool { return message.Command == "366" })
	if !has(lines, "353", nil) {
		t.Fatalf("the rejoin came without names: %s", render(lines))
	}
}
