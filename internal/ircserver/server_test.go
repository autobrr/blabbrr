package ircserver

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestSASLSignsInWithThePasswordOrAnIRCTokenAndReplaysTheNetwork(t *testing.T) {
	w := startWorld(t, testLimits)
	for name, login := range map[string][2]string{
		"password":         {"silt", password},
		"token":            {"silt", w.token},
		"token to network": {"silt/simnet", w.token},
	} {
		t.Run(name, func(t *testing.T) {
			client := w.dial(t, "weechat")
			welcome := client.signInSASL(login[0], login[1], "multi-prefix", "userhost-in-names", "server-time")
			if !has(welcome, "001", func(message ircmsg.Message) bool { return message.Params[0] == "reader" }) {
				t.Fatalf("the welcome does not give the network nick: %s", render(welcome))
			}
			if !has(welcome, "005", func(message ircmsg.Message) bool {
				return slices.Contains(message.Params, "NETWORK=Simnet") && slices.Contains(message.Params, "PREFIX=(qaohv)~&@%+")
			}) {
				t.Fatalf("the welcome does not pass on the network's ISUPPORT: %s", render(welcome))
			}
			if !has(welcome, "375", nil) || !has(welcome, "372", nil) {
				t.Fatalf("the welcome has no message of the day: %s", render(welcome))
			}
			join := client.expectCommand("JOIN")
			if join.Params[0] != "#lounge" || len(join.Params) != 1 || join.Nick() != "reader" {
				t.Fatalf("the replayed JOIN is %s, want #lounge", render([]ircmsg.Message{join}))
			}
			topic := client.expectCommand("332")
			if last(topic) != "keep it \x02friendly\x0f" {
				t.Fatalf("the topic came back as %q", last(topic))
			}
			if by := client.expectCommand("333"); by.Params[2] != "zeph" {
				t.Fatalf("the topic setter came back as %s", render([]ircmsg.Message{by}))
			}
			names := client.expectCommand("353")
			if !slices.ContainsFunc(strings.Fields(last(names)), func(name string) bool { return strings.HasPrefix(name, "reader") }) {
				t.Fatalf("NAMES left out the network nick: %q", last(names))
			}
			client.expectCommand("366")
			client.send("QUIT :bye")
			if seen := client.closed(); !has(seen, "ERROR", nil) {
				t.Fatalf("QUIT did not end with ERROR: %s", render(seen))
			}
		})
	}
}

func TestPASSSignsInWithEitherSecretAndNamesTheNetworkInTheUserName(t *testing.T) {
	w := startWorld(t, testLimits)
	for name, login := range map[string][2]string{
		"password":         {"silt", password},
		"token to network": {"silt/simnet", w.token},
	} {
		t.Run(name, func(t *testing.T) {
			client := w.dial(t, "irssi")
			welcome := client.signInPass(login[0], login[1])
			if !has(welcome, "001", nil) {
				t.Fatalf("no welcome: %s", render(welcome))
			}
			if join := client.expectCommand("JOIN"); join.Params[0] != "#lounge" || len(join.Params) != 1 {
				t.Fatalf("the replayed JOIN is %s, want a plain JOIN", render([]ircmsg.Message{join}))
			}
		})
	}
}

func TestSignInRefusesWrongSecretsUnknownNetworksAndDisabledUsers(t *testing.T) {
	w := startWorld(t, testLimits)
	t.Run("wrong password", func(t *testing.T) {
		client := w.dial(t, "irssi")
		client.send("PASS :not it", "NICK irssi", "USER silt 0 * :irssi")
		seen := client.closed()
		if !has(seen, "464", nil) || !has(seen, "ERROR", nil) || has(seen, "001", nil) {
			t.Fatalf("a wrong password got %s, want 464 and ERROR", render(seen))
		}
	})
	t.Run("no password", func(t *testing.T) {
		client := w.dial(t, "irssi")
		client.send("NICK irssi", "USER silt 0 * :irssi")
		if seen := client.closed(); !has(seen, "464", nil) || has(seen, "001", nil) {
			t.Fatalf("no password got %s, want 464", render(seen))
		}
	})
	t.Run("SASL with a wrong token", func(t *testing.T) {
		client := w.dial(t, "weechat")
		client.send("CAP LS 302", "NICK weechat", "USER weechat 0 * :weechat", "CAP REQ :sasl", "AUTHENTICATE PLAIN")
		client.expectCommand("AUTHENTICATE")
		client.send("AUTHENTICATE " + b64("\x00silt\x00"+w.token+"x"))
		failed := client.expectCommand("904")
		if !strings.Contains(last(failed), "Password incorrect") {
			t.Fatalf("904 said %q", last(failed))
		}
		client.send("CAP END")
		if seen := client.closed(); !has(seen, "464", nil) || has(seen, "001", nil) {
			t.Fatalf("after a failed SASL sign-in the client got %s", render(seen))
		}
	})
	t.Run("unknown network", func(t *testing.T) {
		client := w.dial(t, "irssi")
		client.send("PASS :"+w.token, "NICK irssi", "USER silt/libera 0 * :irssi")
		seen := client.closed()
		if !has(seen, "ERROR", func(message ircmsg.Message) bool {
			return strings.Contains(last(message), `unknown network "libera"`) && strings.Contains(last(message), "simnet")
		}) {
			t.Fatalf("an unknown network got %s, want an ERROR naming the networks", render(seen))
		}
	})
	t.Run("another user's chat", func(t *testing.T) {
		client := w.dial(t, "irssi")
		client.send("PASS :ivy's password", "NICK irssi", "USER ivy 0 * :irssi")
		if seen := client.closed(); !has(seen, "ERROR", nil) || has(seen, "001", nil) {
			t.Fatalf("a user without a chat got %s", render(seen))
		}
	})
	t.Run("disabled user", func(t *testing.T) {
		if err := w.accounts.SetDisabled(t.Context(), "silt", true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.accounts.SetDisabled(context.WithoutCancel(t.Context()), "silt", false) })
		client := w.dial(t, "irssi")
		client.send("PASS :"+w.token, "NICK irssi", "USER silt 0 * :irssi")
		if seen := client.closed(); !has(seen, "464", nil) || has(seen, "001", nil) {
			t.Fatalf("a disabled user got %s, want 464", render(seen))
		}
	})
}

func TestRegistrationTimesOutAndQuietClientsArePinged(t *testing.T) {
	limits := testLimits
	limits.registration = 200 * time.Millisecond
	limits.idle = 200 * time.Millisecond
	w := startWorld(t, limits)

	silent := w.dial(t, "silent")
	if seen := silent.closed(); !has(seen, "ERROR", func(message ircmsg.Message) bool { return strings.Contains(last(message), "timed out") }) {
		t.Fatalf("a client that never registered got %s", render(seen))
	}

	sleepy := w.dial(t, "sleepy")
	sleepy.send("PASS :"+w.token, "NICK sleepy", "USER silt 0 * :sleepy")
	sleepy.expectCommand("376")
	ping := sleepy.expectCommand("PING")
	sleepy.send("PONG :" + last(ping))
	sleepy.expectCommand("PING")
	if seen := sleepy.closed(); !has(seen, "ERROR", func(message ircmsg.Message) bool { return strings.Contains(last(message), "ping timeout") }) {
		t.Fatalf("a client that stopped answering got %s", render(seen))
	}
}

func TestCapabilitiesAreNegotiatedAndUnknownOnesRefused(t *testing.T) {
	w := startWorld(t, testLimits)
	client := w.dial(t, "halloy")
	client.send("CAP LS 302")
	ls := client.expectCommand("CAP")
	offered := strings.Fields(last(ls))
	for _, want := range []string{"sasl=PLAIN", "multi-prefix", "userhost-in-names", "server-time", "message-tags", "echo-message", "account-tag", "cap-notify"} {
		if !slices.Contains(offered, want) {
			t.Errorf("CAP LS 302 left out %s: %v", want, offered)
		}
	}
	// blabbrr passes on the account, away and host changes of other people
	// and the account and real name of each JOIN.
	for _, notifying := range []string{"extended-join", "account-notify", "away-notify", "chghost"} {
		if !slices.Contains(offered, notifying) {
			t.Errorf("CAP LS 302 left out %s: %v", notifying, offered)
		}
		client.send("CAP REQ :" + notifying)
		if ack := client.expectCommand("CAP"); ack.Params[1] != "ACK" {
			t.Fatalf("%s got %s, want ACK", notifying, render([]ircmsg.Message{ack}))
		}
		client.send("CAP REQ :-" + notifying)
		if ack := client.expectCommand("CAP"); ack.Params[1] != "ACK" {
			t.Fatalf("giving up %s got %s, want ACK", notifying, render([]ircmsg.Message{ack}))
		}
	}
	client.send("CAP REQ :echo-message bogus")
	if nak := client.expectCommand("CAP"); nak.Params[1] != "NAK" {
		t.Fatalf("an unknown capability got %s, want NAK", render([]ircmsg.Message{nak}))
	}
	client.send("CAP REQ :echo-message server-time")
	if ack := client.expectCommand("CAP"); ack.Params[1] != "ACK" {
		t.Fatalf("known capabilities got %s, want ACK", render([]ircmsg.Message{ack}))
	}
	client.send("PASS :"+w.token, "NICK halloy", "USER silt 0 * :halloy")
	if seen := client.sync("held"); has(seen, "001", nil) {
		t.Fatalf("the welcome came before CAP END: %s", render(seen))
	}
	client.send("CAP END")
	client.expectCommand("376")
	client.send("CAP LIST")
	if list := client.expectCommand("CAP"); last(list) != "echo-message server-time" {
		t.Fatalf("CAP LIST gave %q", last(list))
	}
	client.send("USER again 0 * :x")
	client.expectCommand("462")
}

func TestTwoIRCClientsAndTheWebClientShareOneNetwork(t *testing.T) {
	w := startWorld(t, testLimits)
	ctx := t.Context()
	heard := make(chan simnet.Heard, 64)
	w.network.OnHeard(func(h simnet.Heard) {
		select {
		case heard <- h:
		default:
		}
	})
	networkHeard := func(text string) simnet.Heard {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case got := <-heard:
				if got.Text == text {
					return got
				}
			case <-deadline:
				t.Fatalf("the network never heard %q", text)
			}
		}
	}
	w.network.Join("zeph", "#lounge")

	watching, unwatch := context.WithCancel(ctx)
	defer unwatch()
	_, web, err := w.chat.Watch(watching)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(web.Close)
	webSaw := func(what string, match func(domain.Message) bool) domain.Message {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case event := <-web.Events():
				if appended, ok := event.(domain.MessageAppended); ok && match(appended.Message) {
					return appended.Message
				}
			case <-deadline:
				t.Fatalf("the web client never saw %s", what)
			}
		}
	}

	weechat := w.dial(t, "weechat")
	weechat.signInSASL("silt/simnet", w.token, "echo-message", "message-tags", "server-time")
	irssi := w.dial(t, "irssi")
	irssi.signInPass("silt", password)
	weechat.sync("ready")
	irssi.sync("ready")

	// A message from weechat reaches the network, its own echo, irssi and
	// the web client.
	weechat.send("PRIVMSG #lounge :hello from weechat")
	echo, _ := weechat.expect("its own echo", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" })
	if last(echo) != "hello from weechat" || echo.Nick() != "reader" || !echo.HasTag("msgid") || !echo.HasTag("time") {
		t.Fatalf("the echo is %s", render([]ircmsg.Message{echo}))
	}
	if copied := irssi.expectCommand("PRIVMSG"); last(copied) != "hello from weechat" || copied.Params[0] != "#lounge" || copied.HasTag("msgid") {
		t.Fatalf("irssi got %s", render([]ircmsg.Message{copied}))
	}
	webSaw("the message", func(m domain.Message) bool { return m.Self && m.Text == "hello from weechat" })
	if got := networkHeard("hello from weechat"); got.From != "reader" || got.Target != "#lounge" {
		t.Fatalf("the network heard %+v", got)
	}

	// irssi did not ask for echo-message, so it does not see its own line.
	irssi.send("PRIVMSG #lounge :\x01ACTION waves\x01")
	if action := weechat.expectCommand("PRIVMSG"); last(action) != "\x01ACTION waves\x01" {
		t.Fatalf("weechat got the action as %q", last(action))
	}
	if seen := irssi.sync("no echo"); has(seen, "PRIVMSG", nil) {
		t.Fatalf("irssi saw its own line without echo-message: %s", render(seen))
	}
	webSaw("the action", func(m domain.Message) bool { return m.Kind == domain.KindAction && m.Text == "waves" })

	irssi.send("NOTICE zeph :psst")
	if notice := weechat.expectCommand("NOTICE"); notice.Params[0] != "zeph" || last(notice) != "psst" {
		t.Fatalf("weechat got the notice as %s", render([]ircmsg.Message{notice}))
	}

	// Lines from the network reach both clients with their origin.
	w.network.Say("zeph", "#lounge", "hi \x0304there\x03")
	for _, client := range []*ircClient{weechat, irssi} {
		line, _ := client.expect("zeph's line", func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && message.Nick() == "zeph" })
		if line.Source != "zeph!zeph@zeph.sim" || last(line) != "hi \x0304there\x0f" {
			t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{line}))
		}
	}

	// A message to the ops names its real target, without the note that the
	// web client shows.
	w.network.Say("zeph", "@#lounge", "ops only")
	irssi.send("PRIVMSG @#lounge :got it")
	for _, client := range []*ircClient{weechat, irssi} {
		line := client.expectCommand("PRIVMSG")
		if line.Params[0] != "@#lounge" || last(line) != "ops only" {
			t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{line}))
		}
	}
	if line := weechat.expectCommand("PRIVMSG"); line.Params[0] != "@#lounge" || last(line) != "got it" {
		t.Fatalf("weechat got %s", render([]ircmsg.Message{line}))
	}
	webSaw("the answer to the ops", func(m domain.Message) bool { return m.Self && m.Text == "@#lounge: got it" })

	// Joining, the topic, nick changes and parting reach every client.
	weechat.send("JOIN #elsewhere")
	for _, client := range []*ircClient{weechat, irssi} {
		if join := client.expectCommand("JOIN"); join.Params[0] != "#elsewhere" {
			t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{join}))
		}
		if names := client.expectCommand("353"); !strings.Contains(last(names), "reader") {
			t.Fatalf("%s got names %q", client.name, last(names))
		}
		client.expectCommand("366")
	}
	irssi.send("TOPIC #elsewhere :fresh topic")
	for _, client := range []*ircClient{weechat, irssi} {
		if topic := client.expectCommand("TOPIC"); topic.Params[0] != "#elsewhere" || last(topic) != "fresh topic" {
			t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{topic}))
		}
	}
	weechat.send("NICK reader2")
	for _, client := range []*ircClient{weechat, irssi} {
		if nick := client.expectCommand("NICK"); nick.Nick() != "reader" || last(nick) != "reader2" {
			t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{nick}))
		}
	}
	irssi.send("PART #elsewhere :done")
	for _, client := range []*ircClient{weechat, irssi} {
		if part := client.expectCommand("PART"); part.Params[0] != "#elsewhere" || part.Nick() != "reader2" {
			t.Fatalf("%s got %s", client.name, render([]ircmsg.Message{part}))
		}
	}

	// A raw command answers only the client that asked.
	weechat.send("WHOIS zeph")
	if whois := weechat.expectCommand("311"); whois.Params[0] != "reader2" || whois.Params[1] != "zeph" {
		t.Fatalf("WHOIS answered %s", render([]ircmsg.Message{whois}))
	}
	weechat.expectCommand("318")
	if seen := irssi.sync("after whois"); has(seen, "311", nil) || has(seen, "318", nil) {
		t.Fatalf("irssi saw weechat's WHOIS answer: %s", render(seen))
	}

	// QUIT detaches weechat only. The network and irssi stay.
	weechat.send("QUIT :later")
	if seen := weechat.closed(); !has(seen, "ERROR", nil) {
		t.Fatalf("QUIT ended with %s", render(seen))
	}
	irssi.send("PRIVMSG #lounge :still here")
	webSaw("the line after QUIT", func(m domain.Message) bool { return m.Self && m.Text == "still here" })
	networkHeard("still here")
	statuses, err := w.chat.Networks(ctx)
	if err != nil || statuses[0].Phase != domain.PhaseReady {
		t.Fatalf("the network after QUIT is %+v %v", statuses, err)
	}
}

func TestAutoAwayFollowsTheLastIRCClient(t *testing.T) {
	w := startWorld(t, testLimits)
	if err := w.chat.SetAutoAway(t.Context(), domain.AutoAway{Enabled: true, Message: "detached", Delay: 1}); err != nil {
		t.Fatal(err)
	}
	away := func() string { return w.network.AwayOf("reader") }
	eventually(t, "auto away with nobody attached", func() bool { return away() == "detached" })

	client := w.dial(t, "irssi")
	client.signInPass("silt", w.token)
	eventually(t, "auto away cleared by the IRC client", func() bool { return away() == "" })
	client.send("QUIT")
	client.closed()
	eventually(t, "auto away once the IRC client left", func() bool { return away() == "detached" })

	again := w.dial(t, "irssi")
	again.signInPass("silt", w.token)
	eventually(t, "auto away cleared again", func() bool { return away() == "" })

	again.send("AWAY :lunch")
	if marked := again.expectCommand("306"); marked.Params[0] != "reader" {
		t.Fatalf("AWAY answered %s", render([]ircmsg.Message{marked}))
	}
	eventually(t, "your own away message", func() bool { return away() == "lunch" })
	later := w.dial(t, "weechat")
	welcome := later.signInPass("silt", w.token)
	later.expectCommand("366")
	if seen := later.sync("away"); !has(seen, "306", nil) {
		t.Fatalf("a client that attached while away was not told: %s %s", render(welcome), render(seen))
	}
}

func TestChooseNeedsANameOnlyWhenThereAreSeveralNetworks(t *testing.T) {
	one := []domain.NetworkStatus{{ID: 1, Name: "Libera"}}
	two := append(slices.Clone(one), domain.NetworkStatus{ID: 2, Name: "OFTC"})
	if got, err := choose(one, "", false); err != nil || got.ID != 1 {
		t.Fatalf("one network gave %+v %v", got, err)
	}
	if got, err := choose(two, "oftc", true); err != nil || got.ID != 2 {
		t.Fatalf("a named network gave %+v %v", got, err)
	}
	if _, err := choose(two, "", false); !errors.Is(err, errChooseNetwork) || !strings.Contains(err.Error(), "Libera, OFTC") {
		t.Fatalf("two networks without a name gave %v", err)
	}
	if _, err := choose(nil, "", false); !errors.Is(err, errNoNetwork) {
		t.Fatalf("no network gave %v", err)
	}
}

func TestPlainReadsTheLoginAndRefusesActingAsSomeoneElse(t *testing.T) {
	for _, valid := range []struct{ message, login string }{
		{"\x00silt/simnet\x00secret", "silt/simnet"},
		{"silt\x00silt\x00secret", "silt"},
		{"silt\x00\x00secret", "silt"},
	} {
		if login, secret, err := plain(b64(valid.message)); err != nil || login != valid.login || secret != "secret" {
			t.Errorf("%q gave %q %q %v", valid.message, login, secret, err)
		}
	}
	for _, invalid := range []string{"ivy\x00silt\x00secret", "silt\x00secret", "\x00silt\x00"} {
		if _, _, err := plain(b64(invalid)); err == nil {
			t.Errorf("%q was accepted", invalid)
		}
	}
	if _, _, err := plain("not base64!"); err == nil {
		t.Error("a message that is not base64 was accepted")
	}
}

func b64(text string) string {
	return base64.StdEncoding.EncodeToString([]byte(text))
}

func TestRawAnswersReachTheClientFromANetworkWithoutLabels(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{Lacks: []string{"labeled-response"}})
	w.network.Join("zeph", "#lounge")
	client := w.dial(t, "irssi")
	client.signInPass("silt", w.token)
	client.send("WHOIS zeph")
	if whois := client.expectCommand("311"); whois.Params[1] != "zeph" {
		t.Fatalf("WHOIS answered %s", render([]ircmsg.Message{whois}))
	}
	client.expectCommand("318")
	client.send("BOGUS")
	if unknown := client.expectCommand("421"); unknown.Params[1] != "BOGUS" {
		t.Fatalf("an unknown command answered %s", render([]ircmsg.Message{unknown}))
	}
}

func TestLookupsHoldUpNeitherAMessageNorAPing(t *testing.T) {
	timing := fastTiming
	timing.SendInterval = 50 * time.Millisecond
	w := startWorldTimed(t, testLimits, simnet.Options{LabelAll: true}, timing)
	client := w.dial(t, "irssi")
	client.signInPass("silt", w.token, "echo-message")
	const lookups = 20
	for range lookups {
		client.send("MODE #lounge")
	}
	client.send("PRIVMSG #lounge :hello", "PING :lag")
	sent, ponged := false, false
	_, seen := client.expect("the message and the PONG", func(message ircmsg.Message) bool {
		sent = sent || message.Command == "PRIVMSG" && last(message) == "hello"
		ponged = ponged || message.Command == "PONG"
		return sent && ponged
	})
	before := 0
	for _, message := range seen {
		if message.Command == "324" {
			before++
		}
	}
	if before > lookups/2 {
		t.Fatalf("the message and the PONG came after %d of %d lookups", before, lookups)
	}
	for range lookups - before {
		client.expectCommand("324")
	}
}

func TestAWaitingLookupKeepsItsLabel(t *testing.T) {
	timing := fastTiming
	timing.SendInterval = 50 * time.Millisecond
	w := startWorldTimed(t, testLimits, simnet.Options{LabelAll: true}, timing)
	client := w.dial(t, "irssi")
	client.signInPass("silt", w.token, "labeled-response", "batch", "message-tags")
	for range 10 {
		client.send("@label=early MODE #lounge")
	}
	client.send("@label=late MODE #lounge", "CAP REQ :-labeled-response")
	client.expect("the answer to the last lookup", func(message ircmsg.Message) bool {
		_, label := message.GetTag("label")
		return label == "late"
	})
}

func TestASlowClientIsDroppedInsteadOfHoldingUpTheChat(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	limits := testLimits
	limits.queue = 256
	c := newClient(t.Context(), near, limits, zerolog.Nop())
	defer c.close()
	for range 64 {
		c.notice("nobody reads this")
	}
	select {
	case <-c.ctx.Done():
	case <-time.After(waitLimit):
		t.Fatal("a client that stopped reading was kept")
	}
}

// A client on 40 channels of 1500 people gets some 8000 lines at once, far
// more than a connection takes before the client starts to read.
func TestAClientCatchesUpWithTheMembersOfManyLargeChannels(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	c := newClient(t.Context(), near, defaultLimits, zerolog.Nop())
	c.out.allow(defaultLimits.attachedQueue)
	const lines = 8000
	names := strings.Repeat("person00001!~user01@host-81-2-69-142.example.net ", 8)
	for i := range lines {
		c.reply("353", "=", "#room"+strconv.Itoa(i), names)
	}
	go c.close()
	reader := bufio.NewScanner(far)
	got := 0
	for reader.Scan() {
		if want := "#room" + strconv.Itoa(got) + " "; !strings.Contains(reader.Text(), want) {
			t.Fatalf("line %d is %q, want %s", got, reader.Text(), want)
		}
		got++
	}
	if got != lines {
		t.Fatalf("the client got %d of %d lines", got, lines)
	}
}

func TestAClientThatStopsReadingIsReportedOnce(t *testing.T) {
	out := newOutbox(8)
	var accepted []bool
	for _, line := range []string{"12345678", "9", "10"} {
		accepted = append(accepted, out.add([]byte(line)))
	}
	batch, _ := out.take(nil)
	if !slices.Equal(accepted, []bool{true, false, true}) || string(batch) != "12345678" {
		t.Fatalf("the lines were accepted as %v and %q went out", accepted, batch)
	}
}

func TestTheListenerNeedsAllThreeSettingsAndServesTLS(t *testing.T) {
	if err := (Config{}).Serve(t.Context(), Parts{}); err != nil {
		t.Fatalf("an unset listener gave %v", err)
	}
	if err := (Config{Listen: "127.0.0.1:0"}).Serve(t.Context(), Parts{}); err == nil {
		t.Fatal("a listener without a certificate started")
	}
	w := startWorld(t, testLimits)
	dir := t.TempDir()
	certificate, err := simnet.Certificate(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filepath.Join(dir, "irc.crt"), filepath.Join(dir, "irc.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600); err != nil {
		t.Fatal(err)
	}
	reserved, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	parts := Parts{Accounts: w.accounts, Log: zerolog.Nop(), Chat: func(context.Context, string) (*bouncer.Bouncer, error) { return w.chat, nil }}
	go func() {
		err := Config{Listen: address, Cert: certFile, Key: keyFile}.Serve(ctx, parts)
		select {
		case served <- err:
		default:
		}
	}()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	var conn *tls.Conn
	eventually(t, "the TLS listener", func() bool {
		dialer := &tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}} //nolint:gosec // G402: the test trusts its own throwaway certificate
		dialed, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			conn = dialed.(*tls.Conn)
		}
		return err == nil
	})
	client := &ircClient{t: t, name: "tls", conn: conn, reader: bufio.NewReader(conn)}
	defer conn.Close()
	if welcome := client.signInPass("silt", w.token); !has(welcome, "001", nil) {
		t.Fatalf("no welcome over TLS: %s", render(welcome))
	}
}
