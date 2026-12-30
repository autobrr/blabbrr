package ircserver

import (
	"slices"
	"strings"
	"testing"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

const (
	typingLine   = "@+typing=active TAGMSG #lounge"
	reactionLine = "@+draft/react=:);+draft/reply=abc TAGMSG #lounge"
)

func tagDenials(messages []ircmsg.Message) []string {
	var found []string
	for _, message := range messages {
		if message.Command != "005" {
			continue
		}
		for _, token := range message.Params {
			if strings.HasPrefix(strings.TrimPrefix(token, "-"), "CLIENTTAGDENY") {
				found = append(found, token)
			}
		}
	}
	return found
}

func startWorldHearingTags(t *testing.T, options simnet.Options) (*world, chan string) {
	t.Helper()
	heard := make(chan string, 64)
	options.Received = func(line string) {
		if strings.Contains(line, "TAGMSG") {
			select {
			case heard <- line:
			default:
			}
		}
	}
	return startWorldOn(t, testLimits, options), heard
}

func TestANetworkWithoutMessageTagsDeniesTypingAndReactions(t *testing.T) {
	w, heard := startWorldHearingTags(t, simnet.Options{Lacks: []string{"message-tags"}})
	w.network.Hold("zeph")
	client := w.dial(t, "halloy")
	welcome := client.signInSASL("silt", w.token, "message-tags", "labeled-response", "batch")
	if got := tagDenials(welcome); !slices.Equal(got, []string{"CLIENTTAGDENY=*"}) {
		t.Errorf("the welcome denies client tags with %q: %s", got, render(welcome))
	}
	client.sync("ready")
	client.send(typingLine, reactionLine)
	client.send("ISON zeph")
	_, answers := client.expect("the ISON answer", func(message ircmsg.Message) bool {
		return message.Command == "303" || strings.HasPrefix(last(message), "Online: zeph")
	})
	if slices.ContainsFunc(answers, func(message ircmsg.Message) bool { return strings.Contains(last(message), "Unknown command") }) {
		t.Errorf("tags the network cannot carry were answered with %s", render(answers))
	}
	client.send("@label=t1;+typing=active TAGMSG #lounge")
	if ack := client.expectCommand("ACK"); tagOf(ack, "label") != "t1" {
		t.Errorf("a labeled TAGMSG was answered with %s", render([]ircmsg.Message{ack}))
	}
	if len(heard) > 0 {
		t.Errorf("the network got %q", <-heard)
	}
}

func TestANetworkWithMessageTagsTakesTypingAndReactions(t *testing.T) {
	w, heard := startWorldHearingTags(t, simnet.Options{LabelAll: true})
	client := w.dial(t, "halloy")
	welcome := client.signInSASL("silt", w.token, "message-tags")
	if got := tagDenials(welcome); len(got) > 0 {
		t.Errorf("the welcome denies client tags with %q", got)
	}
	client.send(typingLine)
	eventually(t, "the network to hear the typing", func() bool { return len(heard) > 0 })
	if line := <-heard; !strings.Contains(line, "+typing=active") {
		t.Errorf("the network got %q", line)
	}
}

func TestAnIRCClientHearsWhenTheNetworkStopsOrStartsTakingTags(t *testing.T) {
	w, _ := startWorldHearingTags(t, simnet.Options{})
	client := w.dial(t, "halloy")
	client.signInSASL("silt", w.token, "message-tags")
	expect := func(token string) {
		t.Helper()
		client.expect(token, func(message ircmsg.Message) bool {
			return slices.Contains(tagDenials([]ircmsg.Message{message}), token)
		})
	}
	w.network.Withdraw("message-tags")
	w.network.DropConnections()
	expect("CLIENTTAGDENY=*")
	w.network.Offer("message-tags")
	expect("-CLIENTTAGDENY")
}

func TestAnIRCClientSeesWhichTagsTheNetworkDenies(t *testing.T) {
	const denied = "CLIENTTAGDENY=*,-typing"
	w, heard := startWorldHearingTags(t, simnet.Options{Supports: []string{denied}})
	client := w.dial(t, "halloy")
	welcome := client.signInSASL("silt", w.token, "message-tags")
	if got := tagDenials(welcome); !slices.Equal(got, []string{denied}) {
		t.Errorf("the welcome denies client tags with %q", got)
	}
	client.send(typingLine)
	eventually(t, "the network to hear the typing", func() bool { return len(heard) > 0 })
}

func supportTokens(messages []ircmsg.Message) []string {
	var tokens []string
	for _, message := range messages {
		if message.Command == "005" {
			tokens = append(tokens, message.Params[1:len(message.Params)-1]...)
		}
	}
	return tokens
}

func TestAnIRCClientOnlyHearsSupportThatWorksThroughBlabbrr(t *testing.T) {
	for name, lacks := range map[string][]string{"labels": nil, "no labels": {"labeled-response"}} {
		t.Run(name, func(t *testing.T) { onlyHearsSupportThatWorks(t, lacks) })
	}
}

func onlyHearsSupportThatWorks(t *testing.T, lacks []string) {
	t.Helper()
	hidden := []string{"soju.im/FILEHOST=https://files.example.invalid/uploads", "SAFERATE", "soju.im/SAFERATE", "VAPID=key", "MONITOR=100", "WATCH=128", "MADEUP=1"}
	w := startWorldOn(t, testLimits, simnet.Options{
		LabelAll:        true,
		Lacks:           lacks,
		Supports:        append([]string{"NICKLEN=30"}, hidden...),
		FallbackReplies: map[string][]string{"VERSION": {":sim 351 reader sim-1 sim :", ":sim 005 reader SAFERATE :are supported by this server"}},
	})
	client := w.dial(t, "halloy")
	tokens := supportTokens(client.signInSASL("silt", w.token))
	if !slices.Contains(tokens, "NICKLEN=30") {
		t.Errorf("the welcome lacks NICKLEN=30: %q", tokens)
	}
	for _, token := range hidden {
		if slices.Contains(tokens, token) {
			t.Errorf("the welcome passes on %s", token)
		}
	}
	client.sync("ready")
	client.send("VERSION")
	client.expectCommand("351")
	client.send("ISON zeph")
	_, seen := client.expect("the ISON answer", func(message ircmsg.Message) bool { return message.Command == "303" })
	if has(seen, "005", nil) {
		t.Errorf("VERSION passed on %s", render(seen))
	}
}

func TestAnotherServersVersionAnswerLeavesTheNetworksSupportAlone(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{
		Lacks:    []string{"labeled-response"},
		Supports: []string{"NICKLEN=30"},
		FallbackReplies: map[string][]string{"VERSION": {
			":remote.test 351 reader remote-1 remote.test :", ":remote.test 005 reader NICKLEN=20 CLIENTTAGDENY=* :are supported by this server",
		}},
	})
	client := w.dial(t, "halloy")
	client.signInSASL("silt", w.token)
	client.sync("ready")
	client.send("VERSION remote.test")
	client.expectCommand("351")
	client.send("ISON zeph")
	client.expectCommand("303")
	tokens := w.chat.ServerSupport(w.id).Tokens
	if !slices.Contains(tokens, "NICKLEN=30") || slices.Contains(tokens, "CLIENTTAGDENY=*") {
		t.Errorf("the network now supports %q", tokens)
	}
}

func TestABouncerThatMovesToAnotherServerUpdatesTheSupport(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{
		Lacks:           []string{"labeled-response"},
		Supports:        []string{"NICKLEN=30"},
		FallbackReplies: map[string][]string{"XMOVE": {":second.test 005 reader NICKLEN=20 :are supported by this server"}},
	})
	client := w.dial(t, "halloy")
	client.signInSASL("silt", w.token)
	client.sync("ready")
	client.send("XMOVE")
	update := client.expectCommand("005")
	if !slices.Contains(update.Params, "NICKLEN=20") {
		t.Errorf("the update says %q", update.Params)
	}
}

func TestTagsStopAtASojuThatDeniesThemAll(t *testing.T) {
	w, heard := startWorldHearingTags(t, simnet.Options{LabelAll: true, Supports: []string{"CLIENTTAGDENY=*"}})
	client := w.dial(t, "irc")
	welcome := client.signInSASL("silt", w.token, "message-tags", "labeled-response", "batch")
	if got := tagDenials(welcome); !slices.Equal(got, []string{"CLIENTTAGDENY=*"}) {
		t.Errorf("the welcome denies client tags with %q", got)
	}
	client.send("@label=t1;+typing=active TAGMSG #lounge")
	client.expectCommand("ACK")
	if len(heard) > 0 {
		t.Errorf("the network got %q", <-heard)
	}
}

func TestAReconnectTellsIRCClientsWhatSupportChanged(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{Supports: []string{"NICKLEN=30", "AWAYLEN=200"}})
	client := w.dial(t, "halloy")
	client.signInSASL("silt", w.token)
	client.sync("ready")
	w.network.Support("NICKLEN=20", "SAFERATE")
	w.network.DropConnections()
	update, before := client.expect("the new support", func(message ircmsg.Message) bool { return message.Command == "005" })
	if got := supportTokens([]ircmsg.Message{update}); !slices.Equal(got, []string{"NICKLEN=20", "-AWAYLEN"}) {
		t.Errorf("the update says %q", got)
	}
	if has(before, "JOIN", func(message ircmsg.Message) bool { return message.HasTag("time") }) {
		t.Errorf("the update came after a rejoin: %s", render(before))
	}
	client.expectCommand("JOIN")
	if again := client.sync("later"); has(again, "005", nil) {
		t.Errorf("the update went out twice: %s", render(again))
	}
}

func TestAnIRCClientThatAttachedOfflineHearsTheRealSupport(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{Supports: []string{"NICKLEN=30"}})
	if _, err := w.chat.SetConnected(t.Context(), w.id, false); err != nil {
		t.Fatal(err)
	}
	client := w.dial(t, "halloy")
	if tokens := supportTokens(client.signInSASL("silt", w.token)); !slices.Contains(tokens, "CLIENTTAGDENY=*") {
		t.Errorf("the offline welcome says %q", tokens)
	}
	if _, err := w.chat.SetConnected(t.Context(), w.id, true); err != nil {
		t.Fatal(err)
	}
	update := client.expectCommand("005")
	for _, token := range []string{"NICKLEN=30", "-CLIENTTAGDENY"} {
		if !slices.Contains(update.Params, token) {
			t.Errorf("the update lacks %s: %q", token, update.Params)
		}
	}
}

func TestCommandsForFeaturesBlabbrrDoesNotOfferStayLocal(t *testing.T) {
	heard := make(chan string, 64)
	w := startWorldOn(t, testLimits, simnet.Options{LabelAll: true, Received: func(line string) {
		for _, command := range []string{"MONITOR", "WATCH", "METADATA", "REDACT", "WEBPUSH", "KNOCK"} {
			if strings.Contains(line, command+" ") {
				select {
				case heard <- command:
				default:
				}
			}
		}
	}})
	client := w.dial(t, "halloy")
	client.signInSASL("silt", w.token)
	for _, command := range []string{"MONITOR", "WATCH", "METADATA", "REDACT", "WEBPUSH"} {
		client.send(command + " + zeph")
		if refused := client.expectCommand("421"); refused.Source != serverName || !slices.Contains(refused.Params, command) {
			t.Errorf("%s was answered with %s", command, render([]ircmsg.Message{refused}))
		}
	}
	client.send("KNOCK #lounge")
	eventually(t, "the network to hear KNOCK", func() bool { return len(heard) > 0 })
	if first := <-heard; first != "KNOCK" {
		t.Errorf("the network heard %s", first)
	}
}
