package ircserver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// lounge returns the stored #lounge buffer.
func (w *world) lounge(t *testing.T) domain.Buffer {
	t.Helper()
	buffer, err := w.store.Reader().BufferNamed(t.Context(), w.id, "#lounge")
	if err != nil {
		t.Fatal(err)
	}
	return buffer
}

// seed has zeph, signed in as zeph, say count lines to a target, a few
// milliseconds apart so each has its own time, and returns them as stored.
// Line n says "line <n>". zeph must be in a channel target already.
func (w *world) seed(t *testing.T, target string, count int) []domain.Message {
	t.Helper()
	w.network.SignIn("zeph", "zeph")
	for n := 1; n <= count; n++ {
		w.network.Say("zeph", target, fmt.Sprintf("line %d %s", n, strings.Repeat("and the river keeps running ", 6)))
		select {
		case <-time.After(3 * time.Millisecond):
		case <-t.Context().Done():
			t.Fatal("the test ended while seeding")
		}
	}
	stored := make([]domain.Message, 0, count)
	for len(stored) < count {
		event := w.waitFor(t, "zeph's lines", func(event domain.Event) bool {
			appended, ok := event.(domain.MessageAppended)
			return ok && appended.Message.Kind == domain.KindMessage && appended.Message.Nick == "zeph" && strings.HasPrefix(appended.Message.Text, "line ")
		})
		stored = append(stored, event.(domain.MessageAppended).Message)
	}
	return stored
}

// readBatch reads the lines of the next batch of a kind, up to its end,
// and returns its opening line and the lines in it.
func (c *ircClient) readBatch(kind string) (ircmsg.Message, []ircmsg.Message) {
	c.t.Helper()
	start, _ := c.expect("a "+kind+" batch", func(message ircmsg.Message) bool {
		return message.Command == "BATCH" && strings.HasPrefix(message.Params[0], "+") && len(message.Params) > 1 && message.Params[1] == kind
	})
	ref := strings.TrimPrefix(start.Params[0], "+")
	// Batches opened inside this one may hold lines too.
	open := map[string]bool{ref: true}
	var inside []ircmsg.Message
	for {
		message, ok := c.next(waitLimit)
		if !ok {
			c.t.Fatalf("%s: the %s batch never ended; it got %s", c.name, kind, render(inside))
		}
		if message.Command == "BATCH" && message.Params[0] == "-"+ref {
			return start, inside
		}
		if _, batch := message.GetTag("batch"); !open[batch] {
			c.t.Fatalf("%s: a line in the %s batch is outside it: %s", c.name, kind, render([]ircmsg.Message{message}))
		}
		if message.Command == "BATCH" && strings.HasPrefix(message.Params[0], "+") {
			open[strings.TrimPrefix(message.Params[0], "+")] = true
		}
		inside = append(inside, message)
	}
}

// texts returns the line numbers the PRIVMSG lines carry.
func texts(messages []ircmsg.Message) []int {
	var numbers []int
	for _, message := range messages {
		if message.Command != "PRIVMSG" {
			continue
		}
		fields := strings.Fields(last(message))
		for i, field := range fields {
			if field == "line" && i+1 < len(fields) {
				n, _ := strconv.Atoi(fields[i+1])
				numbers = append(numbers, n)
				break
			}
		}
	}
	return numbers
}

func tagOf(message ircmsg.Message, name string) string {
	_, value := message.GetTag(name)
	return value
}

// A client keeps its buddy list with MONITOR when the server offers it, and
// asks with ISON when it does not. Only the second one works through blabbrr.
func TestABuddyListAsksWithISON(t *testing.T) {
	w := startWorld(t, testLimits)
	w.network.Hold("zeph")
	client := w.dial(t, "hexchat")
	welcome := client.signInSASL("silt", w.token)
	if !has(welcome, "005", func(message ircmsg.Message) bool { return slices.Contains(message.Params, "WHOX") }) {
		t.Fatalf("the welcome lacks what the network supports: %s", render(welcome))
	}
	if has(welcome, "005", func(message ircmsg.Message) bool { return slices.Contains(message.Params, "MONITOR=100") }) {
		t.Fatalf("the welcome offers MONITOR: %s", render(welcome))
	}
	client.sync("ready")
	client.send("ISON zeph nobody")
	if online := client.expectCommand("303"); last(online) != "zeph" {
		t.Fatalf("ISON answered %s", render([]ircmsg.Message{online}))
	}
}

func TestChatHistoryReadsLiveAndSealedLinesAlike(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	lounge := w.lounge(t)
	w.network.Join("zeph", "#lounge")
	stored := w.seed(t, "#lounge", 12)
	sealed, err := w.store.Seal(ctx, history.SealRequest{Buffer: lounge.ID, Through: stored[5].ID, Cutoff: time.Now().Add(time.Hour)})
	if err != nil || sealed.Records == 0 {
		t.Fatalf("sealing the first lines gave %+v: %v", sealed, err)
	}
	stamp := func(n int) string { return formatTime(stored[n-1].Time) }
	msgid := func(n int) string { return stored[n-1].MsgID }

	client := w.dial(t, "goguma")
	welcome := client.signInSASL("silt", w.token, "draft/chathistory", "batch", "server-time", "message-tags", "account-tag", "labeled-response")
	if !has(welcome, "005", func(message ircmsg.Message) bool {
		return slices.Contains(message.Params, "CHATHISTORY=200") && slices.Contains(message.Params, "MSGREFTYPES=timestamp,msgid")
	}) {
		t.Fatalf("the welcome does not offer CHATHISTORY: %s", render(welcome))
	}
	client.expectCommand("366")
	if seen := client.sync("no backlog"); has(seen, "PRIVMSG", nil) {
		t.Fatalf("a client with draft/chathistory got a backlog: %s", render(seen))
	}

	for _, tc := range []struct {
		name    string
		command string
		want    []int
	}{
		{"latest", "CHATHISTORY LATEST #lounge * 3", []int{10, 11, 12}},
		{"latest after a time", "CHATHISTORY LATEST #lounge timestamp=" + stamp(9) + " 10", []int{10, 11, 12}},
		{"before a msgid across sealed and live lines", "CHATHISTORY BEFORE #lounge msgid=" + msgid(9) + " 4", []int{5, 6, 7, 8}},
		{"after a time inside the sealed block", "CHATHISTORY AFTER #lounge timestamp=" + stamp(2) + " 3", []int{3, 4, 5}},
		{"around a msgid", "CHATHISTORY AROUND #lounge msgid=" + msgid(5) + " 3", []int{4, 5, 6}},
		{"between a msgid and a time", "CHATHISTORY BETWEEN #lounge msgid=" + msgid(3) + " timestamp=" + stamp(8) + " 10", []int{4, 5, 6, 7}},
		{"between, newest first", "CHATHISTORY BETWEEN #lounge msgid=" + msgid(11) + " msgid=" + msgid(1) + " 2", []int{9, 10}},
		{"an unknown conversation", "CHATHISTORY LATEST #nowhere * 10", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.send(tc.command)
			start, lines := client.readBatch("chathistory")
			if got := texts(lines); !slices.Equal(got, tc.want) {
				t.Fatalf("%s gave lines %v, want %v: %s", tc.command, got, tc.want, render(lines))
			}
			if target := strings.Fields(tc.command)[2]; last(start) != target {
				t.Fatalf("the batch names %q, want %q", last(start), target)
			}
			for _, line := range lines {
				if !line.HasTag("time") || !line.HasTag("msgid") || tagOf(line, "account") != "zeph" || line.Source != "zeph!zeph@zeph.sim" || line.Params[0] != "#lounge" {
					t.Fatalf("a history line lacks its origin: %s", render([]ircmsg.Message{line}))
				}
			}
		})
	}

	client.send("CHATHISTORY LATEST #lounge * 1")
	if _, newest := client.readBatch("chathistory"); tagOf(newest[0], "msgid") != msgid(12) || tagOf(newest[0], "time") != stamp(12) {
		t.Fatalf("line 12 came as %s", render(newest))
	}

	client.send("CHATHISTORY TARGETS timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(-3*time.Hour).UnixMilli())) + " timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())) + " 10")
	_, targets := client.readBatch("draft/chathistory-targets")
	if len(targets) != 1 || targets[0].Params[1] != "#lounge" || targets[0].Params[2] != stamp(12) {
		t.Fatalf("TARGETS gave %s", render(targets))
	}

	for command, code := range map[string]string{
		"CHATHISTORY BEFORE #lounge msgid=nothing 5":                          "INVALID_MSGREFTOKEN",
		"CHATHISTORY SIDEWAYS #lounge * 5":                                    "INVALID_PARAMS",
		"CHATHISTORY BEFORE #lounge":                                          "INVALID_PARAMS",
		"CHATHISTORY":                                                         "INVALID_PARAMS",
		"CHATHISTORY BEFORE #lounge yesterday 5":                              "INVALID_PARAMS",
		"CHATHISTORY LATEST #lounge * many":                                   "INVALID_PARAMS",
		"CHATHISTORY TARGETS msgid=" + msgid(1) + " msgid=" + msgid(2) + " 5": "INVALID_PARAMS",
	} {
		client.send(command)
		fail := client.expectCommand("FAIL")
		if fail.Params[0] != "CHATHISTORY" || fail.Params[1] != code {
			t.Errorf("%s answered %s, want FAIL CHATHISTORY %s", command, render([]ircmsg.Message{fail}), code)
		}
	}

	// A labeled request gets its history batch inside a labeled-response
	// batch.
	client.send("@label=h1 CHATHISTORY LATEST #lounge * 2")
	outer, lines := client.readBatch("labeled-response")
	if tagOf(outer, "label") != "h1" {
		t.Fatalf("the labeled-response batch is %s", render([]ircmsg.Message{outer}))
	}
	if len(lines) != 4 || lines[0].Command != "BATCH" || lines[0].Params[1] != "chathistory" || !slices.Equal(texts(lines), []int{11, 12}) {
		t.Fatalf("the labeled answer holds %s", render(lines))
	}
	inner := strings.TrimPrefix(lines[0].Params[0], "+")
	if tagOf(lines[1], "batch") != inner || tagOf(lines[2], "batch") != inner || lines[3].Params[0] != "-"+inner {
		t.Fatalf("the history batch is not nested: %s", render(lines))
	}
}

func TestLinesWithoutAMsgidGetOneFromBlabbrr(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{Lacks: []string{"message-tags"}})
	w.network.Join("zeph", "#lounge")
	stored := w.seed(t, "#lounge", 3)
	if stored[0].MsgID != "" {
		t.Fatalf("the network gave a msgid: %+v", stored[0])
	}
	client := w.dial(t, "goguma")
	client.signInSASL("silt", w.token, "draft/chathistory", "batch", "message-tags")
	client.expectCommand("366")
	w.network.Say("zeph", "#lounge", "live line")
	live := client.expectCommand("PRIVMSG")
	client.send("CHATHISTORY LATEST #lounge * 1")
	_, newest := client.readBatch("chathistory")
	given := tagOf(newest[0], "msgid")
	if given != tagOf(live, "msgid") || !strings.HasPrefix(given, msgidPrefix) {
		t.Fatalf("the live line has msgid %q and its history %q", tagOf(live, "msgid"), given)
	}
	client.send("CHATHISTORY BEFORE #lounge msgid=" + given + " 2")
	if _, lines := client.readBatch("chathistory"); !slices.Equal(texts(lines), []int{2, 3}) {
		t.Fatalf("BEFORE blabbrr's own msgid gave %s", render(lines))
	}
	client.send("CHATHISTORY BEFORE #lounge msgid=" + msgidPrefix + "999999 2")
	if fail := client.expectCommand("FAIL"); fail.Params[1] != "INVALID_MSGREFTOKEN" {
		t.Fatalf("an unknown msgid of blabbrr's answered %s", render([]ircmsg.Message{fail}))
	}
}

func TestEventPlaybackAddsJoinsToHistory(t *testing.T) {
	w := startWorld(t, testLimits)
	w.network.Join("zeph", "#lounge")
	w.waitFor(t, "zeph's join", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Kind == domain.KindJoin && appended.Message.Nick == "zeph"
	})
	plain := w.dial(t, "senpai")
	plain.signInSASL("silt", w.token, "draft/chathistory", "batch")
	plain.send("CHATHISTORY LATEST #lounge * 10")
	if _, lines := plain.readBatch("chathistory"); has(lines, "JOIN", nil) {
		t.Fatalf("history without draft/event-playback has joins: %s", render(lines))
	}
	playback := w.dial(t, "goguma")
	playback.signInSASL("silt", w.token, "draft/chathistory", "draft/event-playback", "batch")
	playback.send("CHATHISTORY LATEST #lounge * 10")
	if _, lines := playback.readBatch("chathistory"); !has(lines, "JOIN", func(message ircmsg.Message) bool { return message.Nick() == "zeph" }) {
		t.Fatalf("history with draft/event-playback lacks zeph's join: %s", render(lines))
	}
}

func TestClientsWithoutChatHistoryGetARecentBacklog(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	w.network.Join("zeph", "#lounge")
	stored := w.seed(t, "#lounge", 60)
	unread := w.seed(t, "reader", 2)
	if _, err := w.chat.SetRead(ctx, unread[0].Buffer, domain.ReadChange{UpTo: unread[0].ID}); err != nil {
		t.Fatal(err)
	}

	t.Run("plain", func(t *testing.T) {
		client := w.dial(t, "irssi")
		client.signInPass("silt", w.token)
		client.expectCommand("366")
		seen := client.sync("backlog")
		numbers := texts(seen)
		if len(numbers) != 50+1 || numbers[0] != 11 || numbers[49] != 60 || numbers[50] != 2 {
			t.Fatalf("the backlog has lines %v", numbers)
		}
		first := seen[slices.IndexFunc(seen, func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" })]
		want := "[" + time.UnixMilli(int64(stored[10].Time)).UTC().Format("2006-01-02 15:04") + " UTC] line 11"
		if !strings.HasPrefix(last(first), want) || first.HasTag("time") {
			t.Fatalf("a backlog line without server-time is %s, want it to start with %q", render([]ircmsg.Message{first}), want)
		}
		if has(seen, "BATCH", nil) {
			t.Fatalf("a client without batch got a batch: %s", render(seen))
		}
		private := seen[len(seen)-1]
		if private.Command != "PRIVMSG" || private.Params[0] != "irssi" && private.Params[0] != "reader" || private.Nick() != "zeph" {
			t.Fatalf("the unread private line came as %s", render([]ircmsg.Message{private}))
		}
	})

	t.Run("server-time and batch", func(t *testing.T) {
		client := w.dial(t, "weechat")
		client.signInSASL("silt", w.token, "server-time", "batch")
		client.expectCommand("366")
		start, lines := client.readBatch("chathistory")
		if last(start) != "#lounge" || len(lines) != 50 || !lines[0].HasTag("time") || strings.HasPrefix(last(lines[0]), "[") {
			t.Fatalf("the backlog batch is %s with %s", render([]ircmsg.Message{start}), render(lines))
		}
		client.readBatch("chathistory")
		// A line that arrives afterwards comes once.
		w.network.Say("zeph", "#lounge", "fresh")
		line, _ := client.expect("the fresh line", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" })
		if last(line) != "fresh" {
			t.Fatalf("after the backlog came %s", render([]ircmsg.Message{line}))
		}
		if seen := client.sync("once"); has(seen, "PRIVMSG", nil) {
			t.Fatalf("a line came twice: %s", render(seen))
		}
	})
}

func TestBouncerNetworksListsBindsAndFollowsNetworks(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	if err := w.chat.SetAutoAway(ctx, domain.AutoAway{Enabled: true, Message: "detached", Delay: 1}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "auto away with nobody attached", func() bool { return w.network.AwayOf("reader") == "detached" })

	netID := strconv.FormatInt(int64(w.id), 10)
	port := w.network.Addr()[strings.LastIndex(w.network.Addr(), ":")+1:]
	wantAttrs := "name=simnet;state=connected;host=127.0.0.1;port=" + port + ";tls=0;nickname=reader"

	manager := w.dial(t, "goguma")
	welcome := manager.signInSASL("silt", w.token, "soju.im/bouncer-networks", "soju.im/bouncer-networks-notify", "batch", "labeled-response", "draft/chathistory")
	if has(welcome, "005", func(message ircmsg.Message) bool {
		return slices.ContainsFunc(message.Params, func(token string) bool { return strings.HasPrefix(token, "BOUNCER_NETID") })
	}) {
		t.Fatalf("an unbound connection has a network ID: %s", render(welcome))
	}
	// An unbound connection has no channels.
	if !has(welcome, "005", func(message ircmsg.Message) bool { return slices.Contains(message.Params, "CHANTYPES=") }) || has(welcome, "005", func(message ircmsg.Message) bool {
		return slices.ContainsFunc(message.Params, func(token string) bool {
			return strings.HasPrefix(token, "PREFIX=") || strings.HasPrefix(token, "CHANMODES=") || strings.HasPrefix(token, "CHANTYPES=#")
		})
	}) {
		t.Fatalf("an unbound connection supports channels: %s", render(welcome))
	}
	// bouncer-networks-notify lists every network right after the MOTD.
	if _, initial := manager.readBatch("soju.im/bouncer-networks"); len(initial) != 1 || initial[0].Params[1] != netID || initial[0].Params[2] != wantAttrs {
		t.Fatalf("the networks after the MOTD are %s, want %s %s", render(initial), netID, wantAttrs)
	}
	manager.send("CHATHISTORY TARGETS timestamp=" + formatTime(0) + " timestamp=" + formatTime(domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())) + " 10")
	if _, targets := manager.readBatch("draft/chathistory-targets"); len(targets) != 0 {
		t.Fatalf("an unbound connection has history targets: %s", render(targets))
	}
	if seen := manager.sync("unbound"); has(seen, "JOIN", nil) {
		t.Fatalf("an unbound connection joined channels: %s", render(seen))
	}
	if w.network.AwayOf("reader") != "detached" {
		t.Fatal("an unbound connection counted as present on the network")
	}

	manager.send("BOUNCER LISTNETWORKS")
	_, listed := manager.readBatch("soju.im/bouncer-networks")
	if len(listed) != 1 || listed[0].Params[1] != netID || listed[0].Params[2] != wantAttrs {
		t.Fatalf("LISTNETWORKS gave %s, want %s %s", render(listed), netID, wantAttrs)
	}

	added, err := w.chat.AddNetwork(ctx, domain.NetworkConfig{Name: "elsewhere", Address: "127.0.0.1:1", Nick: "silt", TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	addedID := strconv.FormatInt(int64(added.ID), 10)
	isAdded := func(message ircmsg.Message) bool {
		return message.Command == "BOUNCER" && message.Params[0] == "NETWORK" && message.Params[1] == addedID
	}
	news, _ := manager.expect("the new network", isAdded)
	if attrs := news.Params[2]; !strings.HasPrefix(attrs, "name=elsewhere;state=") || !strings.Contains(attrs, ";port=1;tls=1;nickname=silt") {
		t.Fatalf("the new network came as %s", render([]ircmsg.Message{news}))
	}

	if _, err := w.chat.EditNetwork(ctx, added.ID, bouncer.NetworkEdit{Name: "renamed", Address: "127.0.0.1:1", TLS: true, Nick: "silt"}); err != nil {
		t.Fatal(err)
	}
	renamed, _ := manager.expect("the rename", func(message ircmsg.Message) bool {
		return isAdded(message) && strings.Contains(message.Params[2], "name=renamed")
	})
	if strings.Contains(renamed.Params[2], "host=") {
		t.Fatalf("the rename repeated attributes that did not change: %s", render([]ircmsg.Message{renamed}))
	}
	// A network that is off still tells of a change to where it connects.
	if _, err := w.chat.SetConnected(ctx, added.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := w.chat.EditNetwork(ctx, added.ID, bouncer.NetworkEdit{Name: "renamed", Address: "127.0.0.1:1", TLS: false, Nick: "silt"}); err != nil {
		t.Fatal(err)
	}
	manager.expect("plain text on the disabled network", func(message ircmsg.Message) bool {
		return isAdded(message) && strings.Contains(message.Params[2], "tls=0")
	})

	// A second client binds to the first network during registration.
	bound := w.dial(t, "goguma-simnet")
	bound.send("CAP LS 302", "NICK goguma", "USER goguma 0 * :goguma", "CAP REQ :sasl soju.im/bouncer-networks", "AUTHENTICATE PLAIN")
	bound.expectCommand("AUTHENTICATE")
	bound.send("AUTHENTICATE "+b64("\x00silt\x00"+w.token), "BOUNCER BIND "+netID, "CAP END")
	_, seen := bound.expect("the welcome", func(message ircmsg.Message) bool { return message.Command == "376" })
	if !has(seen, "005", func(message ircmsg.Message) bool { return slices.Contains(message.Params, "BOUNCER_NETID="+netID) }) {
		t.Fatalf("a bound connection lacks BOUNCER_NETID: %s", render(seen))
	}
	if join := bound.expectCommand("JOIN"); join.Params[0] != "#lounge" {
		t.Fatalf("a bound connection got %s", render([]ircmsg.Message{join}))
	}
	if seen := bound.sync("no network list"); has(seen, "BOUNCER", nil) {
		t.Fatalf("a client without bouncer-networks-notify got the networks: %s", render(seen))
	}
	eventually(t, "the bound client counted as present", func() bool { return w.network.AwayOf("reader") == "" })
	bound.send("BOUNCER BIND " + netID)
	if fail := bound.expectCommand("FAIL"); fail.Params[1] != "REGISTRATION_IS_COMPLETED" {
		t.Fatalf("BIND after registration answered %s", render([]ircmsg.Message{fail}))
	}

	if err := w.chat.RemoveNetwork(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	// State changes of the unreachable network may come first.
	manager.expect("the removal", func(message ircmsg.Message) bool { return isAdded(message) && message.Params[2] == "*" })
	if seen := manager.sync("removed"); has(seen, "BOUNCER", isAdded) {
		t.Fatalf("a removed network changed again: %s", render(seen))
	}

	manager.send("JOIN #lounge")
	if refused := manager.expectCommand("421"); refused.Params[1] != "JOIN" {
		t.Fatalf("an unbound JOIN answered %s", render([]ircmsg.Message{refused}))
	}

	t.Run("unknown network ID", func(t *testing.T) {
		client := w.dial(t, "goguma")
		client.send("PASS :"+w.token, "BOUNCER BIND 999", "NICK goguma", "USER silt 0 * :goguma")
		seen := client.closed()
		if !has(seen, "FAIL", func(message ircmsg.Message) bool { return message.Params[1] == "INVALID_NETID" }) || has(seen, "001", nil) {
			t.Fatalf("an unknown network ID got %s", render(seen))
		}
	})
	t.Run("empty network ID", func(t *testing.T) {
		client := w.dial(t, "goguma")
		client.send("PASS :"+w.token, "BOUNCER BIND :", "NICK goguma", "USER silt 0 * :goguma")
		seen := client.closed()
		if !has(seen, "FAIL", func(message ircmsg.Message) bool { return message.Params[1] == "INVALID_NETID" }) || has(seen, "001", nil) {
			t.Fatalf("an empty network ID got %s", render(seen))
		}
	})
	t.Run("user/network still binds without the capability", func(t *testing.T) {
		client := w.dial(t, "irssi")
		client.signInPass("silt/simnet", w.token)
		client.expectCommand("JOIN")
	})
}

func TestMarkReadSyncsWithTheWebClientAndOtherIRCClients(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	lounge := w.lounge(t)
	w.network.Join("zeph", "#lounge")
	stored := w.seed(t, "#lounge", 3)

	first := w.dial(t, "senpai")
	first.signInSASL("silt", w.token, "draft/read-marker", "draft/chathistory")
	if marker, _ := first.expect("the read marker", func(message ircmsg.Message) bool { return message.Command == "MARKREAD" }); len(marker.Params) != 2 || last(marker) != "*" {
		t.Fatalf("an unread channel came with %s", render([]ircmsg.Message{marker}))
	}
	first.expectCommand("366")
	second := w.dial(t, "goguma")
	second.signInSASL("silt", w.token, "draft/read-marker", "draft/chathistory")
	second.expectCommand("366")

	first.send("MARKREAD #lounge timestamp=" + formatTime(stored[1].Time))
	if marker := first.expectCommand("MARKREAD"); marker.Params[0] != "#lounge" || last(marker) != "timestamp="+formatTime(stored[1].Time) {
		t.Fatalf("MARKREAD answered %s", render([]ircmsg.Message{marker}))
	}
	w.waitFor(t, "the read state", func(event domain.Event) bool {
		changed, ok := event.(domain.ReadChanged)
		return ok && changed.State.Buffer == lounge.ID && changed.State.ReadUpTo == stored[1].ID
	})
	if marker := second.expectCommand("MARKREAD"); last(marker) != "timestamp="+formatTime(stored[1].Time) {
		t.Fatalf("the other IRC client got %s", render([]ircmsg.Message{marker}))
	}
	if seen := first.sync("one answer"); has(seen, "MARKREAD", nil) {
		t.Fatalf("the client that moved the marker heard of it twice: %s", render(seen))
	}

	// Reading in the web client moves the marker of both IRC clients.
	if _, err := w.chat.SetRead(ctx, lounge.ID, domain.ReadChange{UpTo: stored[2].ID}); err != nil {
		t.Fatal(err)
	}
	for _, client := range []*ircClient{first, second} {
		if marker := client.expectCommand("MARKREAD"); last(marker) != "timestamp="+formatTime(stored[2].Time) {
			t.Fatalf("%s got %s after the web client read", client.name, render([]ircmsg.Message{marker}))
		}
	}

	// The marker never moves back, and a query gives it.
	first.send("MARKREAD #lounge timestamp=" + formatTime(stored[0].Time))
	if marker := first.expectCommand("MARKREAD"); last(marker) != "timestamp="+formatTime(stored[2].Time) {
		t.Fatalf("an older timestamp answered %s", render([]ircmsg.Message{marker}))
	}
	second.send("MARKREAD #LOUNGE")
	if marker := second.expectCommand("MARKREAD"); marker.Params[0] != "#LOUNGE" || last(marker) != "timestamp="+formatTime(stored[2].Time) {
		t.Fatalf("a query answered %s", render([]ircmsg.Message{marker}))
	}
	// Leaving and joining again brings the marker again, although it did
	// not move.
	second.send("PART #lounge")
	second.expect("the part", func(message ircmsg.Message) bool { return message.Command == "PART" && message.Nick() == "reader" })
	second.send("JOIN #lounge")
	_, joined := second.expect("the names after joining again", func(message ircmsg.Message) bool { return message.Command == "366" })
	if !has(joined, "MARKREAD", func(message ircmsg.Message) bool { return last(message) == "timestamp="+formatTime(stored[2].Time) }) {
		t.Fatalf("joining again came without the read marker: %s", render(joined))
	}
	// A conversation blabbrr has not seen has nothing read, but a marker
	// cannot move there.
	second.send("MARKREAD nobody")
	if marker := second.expectCommand("MARKREAD"); marker.Params[0] != "nobody" || len(marker.Params) != 2 || last(marker) != "*" {
		t.Fatalf("a query for a new conversation answered %s", render([]ircmsg.Message{marker}))
	}
	for command, code := range map[string]string{
		"MARKREAD #lounge yesterday":                   "INVALID_PARAMS",
		"MARKREAD #nowhere timestamp=" + formatTime(1): "INVALID_PARAMS",
		"MARKREAD": "NEED_MORE_PARAMS",
	} {
		second.send(command)
		if fail := second.expectCommand("FAIL"); fail.Params[0] != "MARKREAD" || fail.Params[1] != code {
			t.Errorf("%s answered %s, want %s", command, render([]ircmsg.Message{fail}), code)
		}
	}
}

// pushStore keeps no devices, so notifications reach only listeners.
type pushStore struct{ listed chan struct{} }

func (pushStore) KeepPushKeys(_ context.Context, candidate domain.PushKeys) (domain.PushKeys, error) {
	return candidate, nil
}
func (s pushStore) PushDevices(context.Context) ([]domain.PushDevice, error) {
	select {
	case s.listed <- struct{}{}:
	default:
	}
	return nil, nil
}
func (pushStore) SavePushDevice(context.Context, domain.PushDevice, domain.UnixMilli, int) error {
	return nil
}
func (pushStore) DropPushDevice(context.Context, string, string) error   { return nil }
func (pushStore) DropSessionPushDevices(context.Context, string) error   { return nil }
func (pushStore) RenewPushSession(context.Context, string, string) error { return nil }
func (pushStore) TrimPushDevices(context.Context, int) error             { return nil }

func TestMarkReadFromAnIRCClientHoldsBackThePhoneButNotTheDesktop(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	const hold = 600 * time.Millisecond
	phone := pushStore{listed: make(chan struct{}, 4)}
	notifier, err := push.New(ctx, phone, w.store.Reader(), zerolog.Nop(), push.Options{
		Hold:         hold,
		CheckSession: func(context.Context, string) (bool, error) { return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	notes, stopListening := notifier.Listen()
	defer stopListening()
	runCtx, stop := context.WithCancel(ctx)
	var ran sync.WaitGroup
	ran.Go(func() {
		if err := notifier.Run(runCtx, func(context.Context) (push.Feed, error) { return w.hub.Subscribe(1024), nil }); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() {
		stop()
		ran.Wait()
	})
	select {
	case <-phone.listed:
	case <-time.After(waitLimit):
		t.Fatal("the notifier never looked for phones to confirm")
	}

	client := w.dial(t, "senpai")
	client.signInSASL("silt", w.token, "draft/read-marker", "draft/chathistory", "server-time")
	client.expectCommand("366")
	w.network.Join("zeph", "#lounge")
	mention := func(text string) ircmsg.Message {
		t.Helper()
		w.network.Say("zeph", "#lounge", text)
		line, _ := client.expect(text, func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && last(message) == text })
		return line
	}

	desktop := func(text string) {
		t.Helper()
		select {
		case note := <-notes:
			if !strings.Contains(note.Body, text) {
				t.Fatalf("the desktop alert says %+v, want %q", note, text)
			}
		case <-time.After(waitLimit):
			t.Fatalf("the desktop never alerted for %q", text)
		}
	}

	read := mention("reader: are you there?")
	desktop("are you there?")
	select {
	case <-phone.listed:
		t.Fatal("the phone was notified before the hold ended")
	default:
	}
	client.send("MARKREAD #lounge timestamp=" + tagOf(read, "time"))
	client.expectCommand("MARKREAD")
	select {
	case <-phone.listed:
		t.Fatal("a mention read in an IRC client still reached the phone")
	case <-time.After(3 * hold):
	}

	mention("reader: still there?")
	desktop("still there?")
	select {
	case <-phone.listed:
	case <-time.After(waitLimit):
		t.Fatal("an unread mention never reached the phone")
	}
}

func TestLabeledResponsesWrapEachAnswer(t *testing.T) {
	w := startWorld(t, testLimits)
	w.network.Join("zeph", "#lounge")
	client := w.dial(t, "goguma")
	client.signInSASL("silt", w.token, "labeled-response", "batch", "echo-message", "message-tags")
	client.expectCommand("366")
	client.sync("ready")

	client.send("@label=one PING :hello")
	if pong := client.expectCommand("PONG"); tagOf(pong, "label") != "one" || last(pong) != "hello" {
		t.Fatalf("a single reply came as %s", render([]ircmsg.Message{pong}))
	}
	client.send("@label=two PONG :nothing")
	if ack := client.expectCommand("ACK"); tagOf(ack, "label") != "two" {
		t.Fatalf("a command without output came as %s", render([]ircmsg.Message{ack}))
	}
	client.send("@label=three WHOIS zeph")
	start, lines := client.readBatch("labeled-response")
	if tagOf(start, "label") != "three" || !has(lines, "311", nil) || !has(lines, "318", nil) {
		t.Fatalf("WHOIS came as %s %s", render([]ircmsg.Message{start}), render(lines))
	}
	client.send("@label=four PRIVMSG #lounge :labeled hello")
	echo := client.expectCommand("PRIVMSG")
	if tagOf(echo, "label") != "four" || last(echo) != "labeled hello" || !echo.HasTag("msgid") {
		t.Fatalf("the labeled echo came as %s", render([]ircmsg.Message{echo}))
	}
	if seen := client.sync("one echo"); has(seen, "PRIVMSG", nil) || has(seen, "ACK", nil) {
		t.Fatalf("the labeled message was answered twice: %s", render(seen))
	}
	client.send("@label=five JOIN")
	if missing := client.expectCommand("461"); tagOf(missing, "label") != "five" {
		t.Fatalf("an error came as %s", render([]ircmsg.Message{missing}))
	}
	client.send("@label=six BOUNCER LISTNETWORKS")
	outer, inner := client.readBatch("labeled-response")
	if tagOf(outer, "label") != "six" || !has(inner, "BOUNCER", nil) {
		t.Fatalf("LISTNETWORKS came as %s %s", render([]ircmsg.Message{outer}), render(inner))
	}

	// Turning labeled-response off still labels the answer to that request.
	client.send("@label=eight CAP REQ :-labeled-response")
	if ack := client.expectCommand("CAP"); tagOf(ack, "label") != "eight" || ack.Params[1] != "ACK" {
		t.Fatalf("the CAP REQ that turned labels off came as %s", render([]ircmsg.Message{ack}))
	}
	client.send("@label=nine PING :after")
	if pong := client.expectCommand("PONG"); pong.HasTag("label") {
		t.Fatalf("a label came after turning them off: %s", render([]ircmsg.Message{pong}))
	}

	// Without the capability a label changes nothing.
	plain := w.dial(t, "irssi")
	plain.signInPass("silt", w.token, "message-tags")
	plain.expectCommand("366")
	plain.send("@label=seven PING :x")
	if pong := plain.expectCommand("PONG"); pong.HasTag("label") {
		t.Fatalf("a client without labeled-response got %s", render([]ircmsg.Message{pong}))
	}
}

// put appends lines straight to history, without events, at the given
// times. Line n of the drafts says "line <n>".
func (w *world) put(t *testing.T, buffer domain.BufferID, drafts ...history.Draft) []domain.Message {
	t.Helper()
	for i := range drafts {
		drafts[i].Buffer = buffer
		drafts[i].Kind = cmp.Or(drafts[i].Kind, domain.KindMessage)
		drafts[i].Nick = cmp.Or(drafts[i].Nick, "zeph")
	}
	stored, err := w.store.Append(t.Context(), drafts...)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func numbered(n int, at domain.UnixMilli) history.Draft {
	return history.Draft{Time: at, Text: fmt.Sprintf("line %d", n)}
}

// unreadState returns a buffer with its unread count, which only the full
// buffer list carries.
func (w *world) unreadState(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	buffers, err := w.store.Reader().Buffers(ctx)
	if err != nil {
		return domain.Buffer{}, err
	}
	for _, buffer := range buffers {
		if buffer.ID == id {
			return buffer, nil
		}
	}
	return domain.Buffer{}, fmt.Errorf("no buffer %d", id)
}

// The network gives each line its own time, so a line stored later can be
// older than one stored before it.
func TestHistoryAndReadMarkersFollowTimesOutOfOrder(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	lounge := w.lounge(t)
	base := domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())
	const minute = 60_000
	// Line 1 at base, line 2 two minutes later, then line 3 one minute
	// later.
	stored := w.put(t, lounge.ID, numbered(1, base), numbered(2, base+2*minute), numbered(3, base+minute))
	half := formatTime(base + minute + minute/2)

	client := w.dial(t, "goguma")
	client.signInSASL("silt", w.token, "draft/chathistory", "draft/read-marker", "batch", "server-time", "message-tags")
	client.expectCommand("366")
	for command, want := range map[string][]int{
		"CHATHISTORY BEFORE #lounge timestamp=" + half + " 10":                                       {1, 3},
		"CHATHISTORY AFTER #lounge timestamp=" + half + " 10":                                        {2},
		"CHATHISTORY LATEST #lounge timestamp=" + half + " 10":                                       {2},
		"CHATHISTORY BETWEEN #lounge timestamp=" + formatTime(base-1) + " timestamp=" + half + " 10": {1, 3},
		"CHATHISTORY BETWEEN #lounge timestamp=" + half + " timestamp=" + formatTime(base-1) + " 10": {1, 3},
		"CHATHISTORY BETWEEN #lounge msgid=" + msgID(stored[0]) + " timestamp=" + half + " 10":       {3},
		"CHATHISTORY AROUND #lounge timestamp=" + formatTime(base+2*minute) + " 10":                  {1, 3, 2},
		"CHATHISTORY BEFORE #lounge timestamp=" + formatTime(base+minute) + " 10":                    {1},
		"CHATHISTORY AFTER #lounge timestamp=" + formatTime(base+minute) + " 10":                     {2},
	} {
		client.send(command)
		if _, lines := client.readBatch("chathistory"); !slices.Equal(texts(lines), want) {
			t.Errorf("%s gave lines %v, want %v", command, texts(lines), want)
		}
	}

	// Reading through line 3 cannot mark line 2 read, which is newer but
	// stored before it.
	client.send("MARKREAD #lounge timestamp=" + formatTime(stored[2].Time))
	marker := client.expectCommand("MARKREAD")
	state, err := w.unreadState(ctx, lounge.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.ReadUpTo < stored[0].ID || state.ReadUpTo >= stored[1].ID || state.Unread != 2 {
		t.Fatalf("reading through line 3 left the marker at %d with %d unread, want it between %d and %d with 2 unread",
			state.ReadUpTo, state.Unread, stored[0].ID, stored[1].ID)
	}
	if at, err := w.chat.MessageTime(ctx, state.ReadUpTo); err != nil || last(marker) != "timestamp="+formatTime(at) {
		t.Fatalf("MARKREAD answered %s, want the marker's own time: %v", render([]ircmsg.Message{marker}), err)
	}
	client.send("MARKREAD #lounge timestamp=" + formatTime(stored[1].Time))
	client.expectCommand("MARKREAD")
	if state, err := w.unreadState(ctx, lounge.ID); err != nil || state.ReadUpTo != stored[2].ID || state.Unread != 0 {
		t.Fatalf("reading through line 2 left %+v: %v", state, err)
	}
}

func TestChatHistoryChecksLimitsMomentsAndNames(t *testing.T) {
	w := startWorld(t, testLimits)
	lounge := w.lounge(t)
	base := domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli())
	plain := w.put(t, lounge.ID, numbered(1, base))[0]
	// An upstream msgid shaped like blabbrr's own, naming no stored line.
	ghost := numbered(2, base+1)
	ghost.MsgID = msgidPrefix + "999999"
	w.put(t, lounge.ID, ghost)
	upstream := numbered(3, base+2)
	upstream.MsgID = "up-3"
	third := w.put(t, lounge.ID, upstream)[0]
	// An upstream msgid shaped like blabbrr's own for line 3, which has a
	// msgid of its own.
	shadow := numbered(4, base+3)
	shadow.MsgID = msgidPrefix + strconv.FormatInt(int64(third.ID), 10)
	fourth := w.put(t, lounge.ID, shadow)[0]

	client := w.dial(t, "goguma")
	client.signInSASL("silt", w.token, "draft/chathistory", "draft/read-marker", "batch", "server-time", "message-tags")
	client.expectCommand("366")

	client.send("CHATHISTORY LATEST #lounge * 0")
	if fail := client.expectCommand("FAIL"); fail.Params[1] != "INVALID_PARAMS" {
		t.Fatalf("a zero limit answered %s", render([]ircmsg.Message{fail}))
	}
	client.send("CHATHISTORY LATEST #LOUNGE * 10")
	if start, lines := client.readBatch("chathistory"); last(start) != "#lounge" || !slices.Equal(texts(lines), []int{1, 2, 3, 4}) {
		t.Fatalf("LATEST #LOUNGE came as %s with %v", render([]ircmsg.Message{start}), texts(lines))
	}

	epoch := "timestamp=1970-01-01T00:00:00.000Z"
	client.send("CHATHISTORY AFTER #lounge " + epoch + " 2")
	if _, lines := client.readBatch("chathistory"); !slices.Equal(texts(lines), []int{1, 2}) {
		t.Fatalf("AFTER the epoch gave %v", texts(lines))
	}
	client.send("CHATHISTORY TARGETS " + epoch + " timestamp=" + formatTime(base+minuteLater) + " 10")
	if _, lines := client.readBatch("draft/chathistory-targets"); !has(lines, "CHATHISTORY", func(message ircmsg.Message) bool { return message.Params[1] == "#lounge" }) {
		t.Fatalf("TARGETS from the epoch gave %s", render(lines))
	}
	// Clients like Halloy fuzz an epoch start bound to 1969-12-31T23:59:59.999Z.
	client.send("CHATHISTORY TARGETS timestamp=1969-12-31T23:59:59.999Z timestamp=" + formatTime(base+minuteLater) + " 10")
	if _, lines := client.readBatch("draft/chathistory-targets"); !has(lines, "CHATHISTORY", func(message ircmsg.Message) bool { return message.Params[1] == "#lounge" }) {
		t.Fatalf("TARGETS from before the epoch gave %s", render(lines))
	}

	for command, want := range map[string][]int{
		// The stored upstream msgid wins over blabbrr's reading of it.
		"CHATHISTORY BEFORE #lounge msgid=" + ghost.MsgID + " 10":  {1},
		"CHATHISTORY BEFORE #lounge msgid=" + shadow.MsgID + " 10": {1, 2, 3},
		// blabbrr's own msgid names a line that arrived without one.
		"CHATHISTORY AFTER #lounge msgid=" + msgID(plain) + " 10": {2, 3, 4},
	} {
		client.send(command)
		if _, lines := client.readBatch("chathistory"); !slices.Equal(texts(lines), want) {
			t.Errorf("%s gave lines %v, want %v", command, texts(lines), want)
		}
	}
	// Line 4 has a msgid of its own, so blabbrr never gave it one.
	client.send("CHATHISTORY BEFORE #lounge msgid=" + msgidPrefix + strconv.FormatInt(int64(fourth.ID), 10) + " 10")
	if fail := client.expectCommand("FAIL"); fail.Params[1] != "INVALID_MSGREFTOKEN" {
		t.Fatalf("a made-up msgid for a line with its own answered %s", render([]ircmsg.Message{fail}))
	}
}

const minuteLater = 60_000

// The unread private lines start at the read marker even when its line is
// gone, and a long run of them ends with a notice instead of disappearing.
func TestUnreadPrivateBacklogStartsAtTheReadMarker(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	read := w.seed(t, "reader", 1)[0]
	// The marker points at a line this conversation does not have, as it
	// does once its own line expired.
	gone := w.put(t, w.lounge(t).ID, history.Draft{Time: read.Time + 1, Text: "elsewhere"})[0]
	base := domain.UnixMilli(time.Now().UnixMilli())
	var drafts []history.Draft
	for n := 2; n <= bouncer.HistoryLimit+6; n++ {
		drafts = append(drafts, numbered(n, base+domain.UnixMilli(n)))
	}
	w.put(t, read.Buffer, drafts...)
	if state, err := w.chat.SetRead(ctx, read.Buffer, domain.ReadChange{UpTo: gone.ID}); err != nil || state.ReadUpTo != gone.ID {
		t.Fatalf("the read marker is %+v: %v", state, err)
	}

	client := w.dial(t, "irssi")
	client.signInPass("silt", w.token)
	client.expectCommand("366")
	seen := client.sync("backlog")
	var private []ircmsg.Message
	for _, message := range seen {
		if message.Command == "PRIVMSG" && !domain.IsChannelName(message.Params[0]) {
			private = append(private, message)
		}
	}
	numbers := texts(private)
	if len(numbers) != bouncer.HistoryLimit || numbers[0] != 2 || numbers[len(numbers)-1] != bouncer.HistoryLimit+1 {
		t.Fatalf("the unread private lines are %v", numbers)
	}
	if !has(seen, "NOTICE", func(message ircmsg.Message) bool {
		return strings.Contains(last(message), "More unread messages with zeph")
	}) {
		t.Fatalf("the cut-off backlog came without a notice: %s", render(seen[len(seen)-3:]))
	}
}

// fakeClient is a client with no connection whose queued lines tests read.
func fakeClient(t *testing.T, enabled ...string) *client {
	t.Helper()
	c := &client{log: zerolog.Nop(), ctx: t.Context(), cancel: func() {}, queue: make(chan []byte, 64), caps: make(caps), nick: "silt"}
	for _, name := range enabled {
		c.caps[name] = true
	}
	return c
}

func queued(t *testing.T, c *client) []ircmsg.Message {
	t.Helper()
	var lines []ircmsg.Message
	for {
		select {
		case line := <-c.queue:
			message, err := ircmsg.ParseLine(strings.TrimRight(string(line), "\r\n"))
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, message)
		default:
			return lines
		}
	}
}

// A marker that arrives during the client's MARKREAD, or right after it,
// goes out after the answer, even when the answer waits for its label.
func TestMarkReadAnswersBeforeLaterMarkers(t *testing.T) {
	c := fakeClient(t, "labeled-response", "batch", "message-tags", "draft/read-marker")
	a := &attached{c: c, markers: make(map[string]*marker)}
	out := c.respond(ircmsg.MakeMessage(map[string]string{"label": "mark"}, "", "MARKREAD", "#lounge", "timestamp=x"))
	a.holdMarkers("#lounge")
	a.pushMarker("#lounge", 2000)
	a.answerMarker("#lounge", new(domain.UnixMilli(1000)), out, nil)
	a.pushMarker("#lounge", 3000)
	out.flush()
	lines := queued(t, c)
	var stamps []string
	for _, line := range lines {
		if line.Command == "MARKREAD" {
			stamps = append(stamps, last(line))
		}
	}
	want := []string{"timestamp=" + formatTime(1000), "timestamp=" + formatTime(2000), "timestamp=" + formatTime(3000)}
	if !slices.Equal(stamps, want) || tagOf(lines[0], "label") != "mark" {
		t.Fatalf("the markers went out as %s, want %v with the first labeled", render(lines), want)
	}
}

// A labeled raw command keeps the replies that come before its answer goes
// out and drops the ones after, which could no longer carry the label.
func TestLabeledAnswersDropLateReplies(t *testing.T) {
	c := fakeClient(t, "labeled-response", "batch")
	out := c.respond(ircmsg.MakeMessage(map[string]string{"label": "who"}, "", "WHOIS", "zeph"))
	out.within(ircmsg.MakeMessage(nil, serverName, "311", "silt", "zeph"))
	out.fail("WHOIS", "TIMEOUT", "The network did not answer in time")
	out.flush()
	out.within(ircmsg.MakeMessage(nil, serverName, "318", "silt", "zeph"))
	out.flush()
	lines := queued(t, c)
	if len(lines) != 4 || tagOf(lines[0], "label") != "who" || lines[1].Command != "311" || lines[2].Command != "FAIL" || lines[3].Command != "BATCH" {
		t.Fatalf("the labeled answer went out as %s", render(lines))
	}

	unlabeled := fakeClient(t)
	direct := unlabeled.respond(ircmsg.MakeMessage(nil, "", "WHOIS", "zeph"))
	direct.flush()
	direct.within(ircmsg.MakeMessage(nil, serverName, "318", "silt", "zeph"))
	if lines := queued(t, unlabeled); len(lines) != 1 || lines[0].Command != "318" {
		t.Fatalf("an unlabeled late reply went out as %s", render(lines))
	}
}

// A join stored after the client attached comes through even when the
// backlog already sent newer lines of the channel.
func TestBacklogKeepsLaterJoins(t *testing.T) {
	c := fakeClient(t)
	lounge := domain.Buffer{ID: 7, Name: "#lounge", Kind: domain.BufferChannel}
	a := &attached{
		c:        c,
		markers:  make(map[string]*marker),
		buffers:  map[domain.BufferID]domain.Buffer{lounge.ID: lounge},
		joined:   map[string]string{"#lounge": "#lounge"},
		partial:  make(map[domain.BufferID]bool),
		pending:  make(map[domain.BufferID]time.Time),
		replayed: map[domain.BufferID]domain.MessageID{lounge.ID: 20},
	}
	a.appended(domain.Message{ID: 12, Buffer: lounge.ID, Kind: domain.KindJoin, Nick: "ivy"})
	a.appended(domain.Message{ID: 15, Buffer: lounge.ID, Kind: domain.KindMessage, Nick: "zeph", Text: "in the backlog"})
	a.appended(domain.Message{ID: 21, Buffer: lounge.ID, Kind: domain.KindMessage, Nick: "zeph", Text: "new"})
	lines := queued(t, c)
	if len(lines) != 2 || lines[0].Command != "JOIN" || lines[0].Nick() != "ivy" || last(lines[1]) != "new" {
		t.Fatalf("after the backlog came %s", render(lines))
	}
}

// A network blabbrr has no name, host or nick for yet leaves those
// attributes out, since one without a value says it was removed.
func TestNetworkAttributesLeaveOutWhatIsNotKnown(t *testing.T) {
	attrs := formatAttrs(networkAttrs(bouncer.NetworkSummary{Status: domain.NetworkStatus{ID: 3, Phase: domain.PhaseConnecting}}))
	if attrs != "state=connecting;tls=0" {
		t.Fatalf("a network with nothing known yet came as %q", attrs)
	}
	named := formatAttrs(networkAttrs(bouncer.NetworkSummary{Status: domain.NetworkStatus{ID: 3, Name: "libera", Nick: "silt", Phase: domain.PhaseReady}, Host: "irc.libera.chat"}))
	if named != "name=libera;state=connected;host=irc.libera.chat;tls=0;nickname=silt" {
		t.Fatalf("a known network came as %q", named)
	}
	// Losing a nick later tells the client it was removed.
	if diff := formatAttrs(changedAttrs(map[string]string{"nickname": "silt", "state": "connected"}, map[string]string{"state": "connected"})); diff != "nickname" {
		t.Fatalf("a lost nick came as %q", diff)
	}
}

// A labeled answer holds back no more than its first line. From the second
// line on it goes out in an open labeled-response batch, so a huge answer
// is never gathered in memory.
func TestLabeledAnswersStreamAfterTheFirstLine(t *testing.T) {
	c := fakeClient(t, "labeled-response", "batch", "message-tags")
	out := c.respond(ircmsg.MakeMessage(map[string]string{"label": "list"}, "", "LIST"))
	out.reply("321", "Channel", "Users Name")
	if lines := queued(t, c); len(lines) != 0 {
		t.Fatalf("the first line went out before the answer was known to have more: %s", render(lines))
	}
	for i := range 40 {
		out.reply("322", "#room"+strconv.Itoa(i), "1", "")
		lines := queued(t, c)
		want := 1
		if i == 0 {
			want = 3
		}
		if len(lines) != want {
			t.Fatalf("after line %d of the answer %s went out", i+2, render(lines))
		}
		if i == 0 && (lines[0].Command != "BATCH" || tagOf(lines[0], "label") != "list" || lines[0].Params[1] != "labeled-response" || lines[1].Command != "321") {
			t.Fatalf("the answer started as %s", render(lines))
		}
	}
	out.reply("323", "End of /LIST")
	out.flush()
	lines := queued(t, c)
	if len(lines) != 2 || lines[0].Command != "323" || lines[1].Command != "BATCH" || !strings.HasPrefix(lines[1].Params[0], "-") {
		t.Fatalf("the answer ended as %s", render(lines))
	}
	// A line after the answer goes out on its own.
	out.within(ircmsg.MakeMessage(nil, serverName, "322", "silt", "#late", "1", ""))
	if lines := queued(t, c); len(lines) != 0 {
		t.Fatalf("a late line went out as %s", render(lines))
	}
}

// A connection that manages networks without binding to one also ends
// once its sign-in stops working.
func TestARevokedSignInEndsAnUnboundConnection(t *testing.T) {
	limits := testLimits
	limits.recheck = time.Hour
	w := startWorld(t, limits)
	manager := w.dial(t, "goguma")
	manager.signInSASL("silt", w.token, "soju.im/bouncer-networks", "batch")
	manager.sync("unbound")
	if err := w.accounts.RevokeIRCToken(t.Context(), "silt", tokenID(t, w.accounts, "weechat")); err != nil {
		t.Fatal(err)
	}
	endedForSignIn(t, manager, "revoking its token")
}
