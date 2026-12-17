package bouncer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
	"github.com/s0up4200/blabbrr/internal/fish"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const roomSecret = "s3cr3t-Key!"

var roomKey = domain.CipherKey{Secret: roomSecret, Mode: domain.CipherCBC}

func overhear(server *simnet.Server) <-chan simnet.Heard {
	heard := make(chan simnet.Heard, 256)
	server.OnHeard(func(said simnet.Heard) {
		select {
		case heard <- said:
		default:
		}
	})
	return heard
}

func nextHeard(t *testing.T, heard <-chan simnet.Heard, what string) simnet.Heard {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	select {
	case said := <-heard:
		return said
	case <-deadline.C:
		t.Fatalf("timed out waiting for %s on the wire", what)
		return simnet.Heard{}
	}
}

func cipherFor(t *testing.T, key domain.CipherKey) *fish.Cipher {
	t.Helper()
	cipher, err := fish.New(key.Secret, key.Mode == domain.CipherCBC)
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func sealedWith(t *testing.T, key domain.CipherKey, text string) string {
	t.Helper()
	sealed, err := cipherFor(t, key).Seal(text)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func openedWith(t *testing.T, key domain.CipherKey, text string) string {
	t.Helper()
	opened, err := cipherFor(t, key).Open(text)
	if err != nil {
		t.Fatalf("%q does not open with the key: %v", text, err)
	}
	return opened
}

func (c chat) waitForLine(t *testing.T, what string, buffer domain.BufferID, match func(domain.Message) bool) domain.Message {
	t.Helper()
	event := c.waitFor(t, what, func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Buffer == buffer && match(appended.Message)
	})
	return event.(domain.MessageAppended).Message
}

func (c chat) waitForCipher(t *testing.T, what string, buffer domain.BufferID, mode domain.CipherMode) {
	t.Helper()
	c.waitFor(t, what, func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == buffer && changed.Buffer.Cipher == mode
	})
}

func TestAMessageWrittenUnderAKeyIsNotSentInTheClearOnceTheKeyIsGone(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	heard := overhear(started.server)
	lounge := started.bufferNamed(t, "#lounge")
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	started.command(t, lounge.ID, "/delkey")
	for _, text := range []string{"written under the key", "/me wrote under the key"} {
		if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: text, ClientTag: "sealed-" + strconv.Itoa(len(text)), Sealed: true}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "the Blowfish key of #lounge was removed after this message was written") {
			t.Fatalf("%q written under a key that is gone gave %v, want it refused", text, err)
		}
	}
	if _, err := started.bouncer.SetConnected(ctx, lounge.Network, false); err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: "written while away", ClientTag: "sealed-away", Sealed: true}); !errors.Is(err, ErrOffline) {
		t.Fatalf("a message written under a key for a network that is not connected gave %v, want it held as offline", err)
	}
	if _, err := started.bouncer.SetConnected(ctx, lounge.Network, true); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "the network ready again", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady
	})
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: "under the key again", ClientTag: "sealed-again", Sealed: true}); err != nil {
		t.Fatal(err)
	}
	if line := nextHeard(t, heard, "the line under the key again"); openedWith(t, roomKey, line.Text) != "under the key again" {
		t.Fatalf("the wire carried %+v", line)
	}
}

func TestAnEncryptedTopicThatWaitedBehindANewKeyIsKeptReadable(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	lounge := started.bufferNamed(t, "#lounge")
	sealed := sealedWith(t, roomKey, "the plan")
	started.server.SetTopic("zeph", "#lounge", sealed)
	started.waitFor(t, "the sealed topic, unread", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == lounge.ID && changed.Buffer.Topic.Text == sealed
	})
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	started.waitFor(t, "the topic read with the new key", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == lounge.ID && changed.Buffer.Topic.Text == "the plan"
	})
	started.server.Part("reader", "#lounge", "")
	started.waitFor(t, "own part of #lounge", ownLine(domain.KindPart, lounge.ID))
	generation, err := perform(ctx, started.bouncer, func(context.Context) (uint64, error) {
		running, err := started.bouncer.running(lounge.Network)
		if err != nil {
			return 0, err
		}
		return running.generation, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	networkSink{bouncer: started.bouncer, ctx: ctx, id: lounge.Network, generation: generation}.Topic("#lounge", domain.Topic{Text: sealed, By: "zeph"})
	if _, err := perform(ctx, started.bouncer, func(context.Context) (struct{}, error) { return struct{}{}, nil }); err != nil {
		t.Fatal(err)
	}
	if topic := started.bufferNamed(t, "#lounge").Topic; topic.Text != "the plan" || !topic.Sealed {
		t.Fatalf("a topic update that waited behind the new key left %+v, want it read with the key and marked as encrypted", topic)
	}
	older := sealedWith(t, roomKey, "an older plan")
	networkSink{bouncer: started.bouncer, ctx: ctx, id: lounge.Network, generation: generation}.Topic("#lounge", domain.Topic{Text: older, By: "zeph"})
	if _, err := perform(ctx, started.bouncer, func(context.Context) (struct{}, error) { return struct{}{}, nil }); err != nil {
		t.Fatal(err)
	}
	if topic := started.bufferNamed(t, "#lounge").Topic; topic.Text != older || topic.Sealed {
		t.Fatalf("a queued topic that is not the one the session holds became %+v, want it kept as it came", topic)
	}
}

func TestATopicThatOnlyLooksEncryptedOnceItsFormattingIsGoneIsNotOpened(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	lounge := started.bufferNamed(t, "#lounge")
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	sealed := sealedWith(t, roomKey, "the plan")
	started.server.SetTopic("zeph", "#lounge", "\x02"+sealed+"\x02")
	started.waitFor(t, "the bold topic", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == lounge.ID && changed.Buffer.Topic.Text == sealed
	})
	generation, err := perform(ctx, started.bouncer, func(context.Context) (uint64, error) {
		running, err := started.bouncer.running(lounge.Network)
		if err != nil {
			return 0, err
		}
		return running.generation, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	networkSink{bouncer: started.bouncer, ctx: ctx, id: lounge.Network, generation: generation}.Topic("#lounge", domain.Topic{Text: sealed, By: "zeph"})
	if _, err := perform(ctx, started.bouncer, func(context.Context) (struct{}, error) { return struct{}{}, nil }); err != nil {
		t.Fatal(err)
	}
	if topic := started.bufferNamed(t, "#lounge").Topic.Text; topic != sealed {
		t.Fatalf("a topic the session took as plain was stored as %q", topic)
	}
}

func TestAnEncryptedTopicIsMeasuredAgainstTheLineWhenTheServerNamesNoTopicLength(t *testing.T) {
	received := make(chan string, 64)
	started := startChatOn(t, simnet.Options{Lacks: []string{"TOPICLEN"}, Received: func(line string) {
		if strings.HasPrefix(line, "TOPIC #lounge :") {
			select {
			case received <- line:
			default:
			}
		}
	}})
	ctx := t.Context()
	lounge := started.bufferNamed(t, "#lounge")
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	_, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: "/topic+ " + strings.Repeat("k", 400), ClientTag: "topic-line"})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a sealed topic longer than one IRC line gave %v, want it refused as too long", err)
	}
	_, named, _ := strings.Cut(err.Error(), "at most ")
	digits, _, _ := strings.Cut(named, " ")
	if fits, _ := strconv.Atoi(digits); fits <= 208 || fits >= 400 {
		t.Fatalf("the refusal %q names no length that fits on one line, or one from a topic length the server never named", err)
	}
	fits, _ := strconv.Atoi(digits)
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: "/topic+ " + strings.Repeat("k", fits+1), ClientTag: "topic-line-over"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a sealed topic one byte over the named length gave %v, want it refused", err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: "/topic+ " + strings.Repeat("k", fits), ClientTag: "topic-line-fits"}); err != nil {
		t.Fatalf("the longest sealed topic that fits on one line gave %v", err)
	}
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	select {
	case line := <-received:
		if relayed := len(":reader!reader@reader.sim ") + len(line) + len("\r\n"); relayed > 512 {
			t.Fatalf("the sealed topic would reach others as a %d byte line, over the 512 IRC allows", relayed)
		}
	case <-deadline.C:
		t.Fatal("the server never received the sealed topic")
	}
	started.waitFor(t, "the longest sealed topic, read", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == lounge.ID && changed.Buffer.Topic.Text == strings.Repeat("k", fits) && changed.Buffer.Topic.Sealed
	})
}

func TestTheSnapshotTellsClientsThatTheServerKeepsBlowfishKeys(t *testing.T) {
	started := startChat(t)
	snapshot, err := started.bouncer.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"blowfish":true`) {
		t.Fatalf("the snapshot %s does not say that this server keeps Blowfish keys", encoded)
	}
}

func TestAnEncryptedMessageThatNeedsTooManyLinesIsRefusedAsTooLong(t *testing.T) {
	started := startChat(t)
	lounge := started.bufferNamed(t, "#lounge")
	long := strings.Repeat("a", 2800)
	if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: lounge.ID, Text: long, ClientTag: "long-plain"}); err != nil {
		t.Fatalf("the same message without a key gave %v, want it sent in several lines", err)
	}
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: lounge.ID, Text: long, ClientTag: "long"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "too long to send at once") {
		t.Fatalf("a message too long to encrypt gave %v, want it refused as too long", err)
	}
}

func TestAnEncryptedTopicEditKeepsTheKeyItWasDecidedOn(t *testing.T) {
	started := startChat(t)
	lounge := started.bufferNamed(t, "#lounge")
	started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
	replaced := ircconn.TopicState{Key: domain.CipherKey{Secret: "the key before it was replaced", Mode: domain.CipherCBC}, Sealed: true}
	if _, err := started.bouncer.sealTopic(t.Context(), lounge.Network, "#lounge", "new words", &replaced); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "just changed") {
		t.Fatalf("an encrypted topic decided on under a key that was replaced since gave %v, want it refused", err)
	}
}

func TestTheComposerUnderstandsTheBlowfishCommandsOfOtherClients(t *testing.T) {
	channel := domain.Buffer{Name: "#lounge", Kind: domain.BufferChannel}
	server := domain.Buffer{Name: domain.ServerBufferName, Kind: domain.BufferServer}
	private := domain.Buffer{Name: "mira", Kind: domain.BufferQuery}
	ecb := func(secret string) domain.CipherKey { return domain.CipherKey{Secret: secret, Mode: domain.CipherECB} }
	cbc := func(secret string) domain.CipherKey { return domain.CipherKey{Secret: secret, Mode: domain.CipherCBC} }
	for _, check := range []struct {
		text   string
		buffer domain.Buffer
		want   command
	}{
		{"/setkey hunter2", channel, command{kind: commandSetKey, target: "#lounge", cipher: ecb("hunter2")}},
		{"/setkey cbc:hunter2", private, command{kind: commandSetKey, target: "mira", cipher: cbc("hunter2")}},
		{"/SETKEY CBC:Hunter2", channel, command{kind: commandSetKey, target: "#lounge", cipher: cbc("Hunter2")}},
		{"/setkey ecb:cbc:hunter2", channel, command{kind: commandSetKey, target: "#lounge", cipher: ecb("cbc:hunter2")}},
		{"/setkey #help cbc:two  words", server, command{kind: commandSetKey, target: "#help", cipher: cbc("two  words")}},
		{"/setkey zeph hunter2", channel, command{kind: commandSetKey, target: "zeph", cipher: ecb("hunter2")}},
		{"/setkey #help #hash", channel, command{kind: commandSetKey, target: "#help", cipher: ecb("#hash")}},
		{"/setkey #what?! cbc:hunter2", server, command{kind: commandSetKey, target: "#what?!", cipher: cbc("hunter2")}},
		{"/setkey #LOUNGE cbc:hunter2", channel, command{kind: commandSetKey, target: "#lounge", cipher: cbc("hunter2")}},
		{"/setkey #lounge cbc: hunter2 ", channel, command{kind: commandSetKey, target: "#lounge", cipher: cbc("hunter2")}},
		{"/setkey #lounge ECB:  two words", channel, command{kind: commandSetKey, target: "#lounge", cipher: ecb("two words")}},
		{"/setkey cbc: hunter2", channel, command{kind: commandSetKey, target: "#lounge", cipher: cbc("hunter2")}},
		{"/setkey ECB:  two words", private, command{kind: commandSetKey, target: "mira", cipher: ecb("two words")}},
		{"/setkey  hunter2\u0085 ", channel, command{kind: commandSetKey, target: "#lounge", cipher: ecb("hunter2\u0085")}},
		{"/delkey #what?!", server, command{kind: commandDropKey, target: "#what?!"}},
		{"/delkey", private, command{kind: commandDropKey, target: "mira"}},
		{"/delkey #help", server, command{kind: commandDropKey, target: "#help"}},
		{"/keyx", private, command{kind: commandExchangeKey, target: "mira"}},
		{"/keyx zeph", channel, command{kind: commandExchangeKey, target: "zeph"}},
		{"/KeyExchange zeph", server, command{kind: commandExchangeKey, target: "zeph"}},
		{"/topic+ the  plan", channel, command{kind: commandSealedTopic, target: "#lounge", text: "the  plan"}},
	} {
		got, err := parseCommand(check.text, check.buffer)
		if err != nil || got != check.want {
			t.Errorf("%q in %s gave %+v (%v), want %+v", check.text, check.buffer.Name, got, err, check.want)
		}
	}
	for _, check := range []struct {
		text   string
		buffer domain.Buffer
	}{
		{"/setkey", channel}, {"/setkey hunter2", server}, {"/setkey cbc:", channel}, {"/setkey cbc: hunter2", server}, {"/setkey #help", channel}, {"/setkey #a,#b hunter2", channel},
		{"/setkey zeph!x@y hunter2", channel}, {"/setkey one\ntwo", channel}, {"/delkey", server}, {"/delkey two nicks", channel},
		{"/keyx", channel}, {"/keyx", server}, {"/keyx #lounge", channel}, {"/keyx zeph mira", private},
		{"/topic+", channel}, {"/topic+ the plan", private}, {"/topic+ the plan", server},
		{"/blow hunter2", channel}, {"/blowkey #lounge hunter2", channel}, {"/setkye #lounge hunter2", channel}, {"/SetKeys hunter2", channel},
		{"/delkye #lounge", channel}, {"/keyxchange zeph", channel}, {"/setkey #" + strings.Repeat("c", 200) + " hunter2", channel},
		{"/sekey #lounge hunter2", channel}, {"/key hunter2", channel}, {"/FishKey hunter2", private}, {"/setky hunter2", channel},
		{"/setinipw hunter2", channel}, {"/unsetinipw", channel},
	} {
		if got, err := parseCommand(check.text, check.buffer); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q in %s gave %+v (%v), want a refusal that says what to type", check.text, check.buffer.Name, got, err)
		}
	}
}

func TestABlowfishKeyKeepsARoomUnreadableOnTheNetwork(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	heard := overhear(started.server)
	started.server.Join("zeph", "#lounge")

	if set := started.command(t, started.lounge, "/setkey cbc:"+roomSecret); set.Note != "" || len(set.Messages) != 0 {
		t.Fatalf("/setkey in the room itself answered %+v, want only the line in the room", set)
	}
	started.waitForLine(t, "the line about the saved key", started.lounge, func(message domain.Message) bool {
		return message.Kind == domain.KindError && strings.HasPrefix(message.Text, "Blowfish key saved (CBC).")
	})
	started.waitForCipher(t, "the room shown as keyed", started.lounge, domain.CipherCBC)

	said := started.command(t, started.lounge, "the plan holds")
	if len(said.Messages) != 1 || said.Messages[0].Text != "the plan holds" || said.Messages[0].Secrecy != "" {
		t.Fatalf("stored %+v, want the words as typed", said.Messages)
	}
	if line := nextHeard(t, heard, "the message"); line.Target != "#lounge" || !strings.HasPrefix(line.Text, "+OK *") || openedWith(t, roomKey, line.Text) != "the plan holds" {
		t.Fatalf("the wire carried %+v", line)
	}
	started.command(t, started.lounge, "/me bows")
	line := nextHeard(t, heard, "the action")
	if inner, wrapped := strings.CutPrefix(strings.TrimSuffix(line.Text, "\x01"), "\x01ACTION "); !wrapped || openedWith(t, roomKey, inner) != "bows" {
		t.Fatalf("the wire carried the action %+v", line)
	}
	started.command(t, started.status, "/msg #lounge from the server buffer")
	if line = nextHeard(t, heard, "the /msg"); openedWith(t, roomKey, line.Text) != "from the server buffer" {
		t.Fatalf("the wire carried %+v", line)
	}
	started.command(t, started.status, "/notice #lounge careful")
	if line = nextHeard(t, heard, "the notice"); line.Command != "NOTICE" || openedWith(t, roomKey, line.Text) != "careful" {
		t.Fatalf("the wire carried %+v", line)
	}

	for index, raw := range []string{"/quote PRIVMSG #lounge :readable by all", "/privmsg #lounge readable", "/raw NOTICE zeph,#Lounge :readable"} {
		_, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: raw, ClientTag: "raw-" + strconv.Itoa(index)})
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "Blowfish key") {
			t.Errorf("%q gave %v, want a refusal that names the key", raw, err)
		}
	}
	started.command(t, started.lounge, "marker")
	if line = nextHeard(t, heard, "the next line on the wire"); openedWith(t, roomKey, line.Text) != "marker" {
		t.Fatalf("a refused raw line reached the wire: %+v", line)
	}

	started.server.Say("zeph", "#lounge", sealedWith(t, roomKey, "copy that"))
	started.server.Say("zeph", "#lounge", "in the clear")
	foreign := sealedWith(t, domain.CipherKey{Secret: "another key", Mode: domain.CipherECB}, "not for this room")
	started.server.Say("zeph", "#lounge", foreign)
	started.waitForLine(t, "a sealed line, stored as its words", started.lounge, func(message domain.Message) bool {
		return message.Text == "copy that" && message.Secrecy == ""
	})
	started.waitForLine(t, "an unencrypted line, stored with that fact", started.lounge, func(message domain.Message) bool {
		return message.Text == "in the clear" && message.Secrecy == domain.SecrecyPlain
	})
	started.waitForLine(t, "a line under another key, stored as it came", started.lounge, func(message domain.Message) bool {
		return message.Text == foreign && message.Secrecy == domain.SecrecySealed
	})
	page, err := started.reader.Page(ctx, started.lounge, history.Latest(), 50)
	if err != nil {
		t.Fatal(err)
	}
	marks := map[string]domain.Secrecy{}
	for _, message := range page.Messages {
		marks[message.Text] = message.Secrecy
	}
	for text, want := range map[string]domain.Secrecy{"copy that": "", "in the clear": domain.SecrecyPlain, foreign: domain.SecrecySealed, "the plan holds": ""} {
		if got, stored := marks[text]; !stored || got != want {
			t.Errorf("the history has %q marked %q (stored %t), want it marked %q", text, got, stored, want)
		}
	}

	started.server.DropConnections()
	started.waitFor(t, "the reconnect", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady
	})
	started.waitFor(t, "the join after the reconnect", ownLine(domain.KindJoin, started.lounge))
	started.command(t, started.lounge, "after the reconnect")
	if line = nextHeard(t, heard, "a line after the reconnect"); openedWith(t, roomKey, line.Text) != "after the reconnect" {
		t.Fatalf("the wire carried %+v", line)
	}
	settings, err := started.bouncer.NetworkSettings(ctx, started.bufferNamed(t, "#lounge").Network)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.EditNetwork(ctx, settings.ID, NetworkEdit{Address: settings.Address, Nick: "renamed"}); err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "ready under the new nick", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.Phase == domain.PhaseReady && changed.Status.Nick == "renamed"
	})
	started.waitFor(t, "the join under the new nick", ownLine(domain.KindJoin, started.lounge))
	started.command(t, started.lounge, "on a new connection")
	if line = nextHeard(t, heard, "a line on the new connection"); openedWith(t, roomKey, line.Text) != "on a new connection" {
		t.Fatalf("the wire carried %+v", line)
	}

	snapshot, err := started.bouncer.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, shown := range []any{snapshot, settings, page, said} {
		encoded, err := json.Marshal(shown)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), roomSecret) {
			t.Fatalf("the key is in what a device reads: %s", encoded)
		}
	}
	if encoded, err := json.Marshal(started.bufferNamed(t, "#lounge")); err != nil || !strings.Contains(string(encoded), `"cipher":"cbc"`) {
		t.Fatalf("the room reads %s (%v), want its mode and nothing else about the key", encoded, err)
	}
	if found, err := started.reader.Search(ctx, history.SearchRequest{Text: "s3cr3t", Limit: 5}); err != nil || len(found.Hits) != 0 {
		t.Fatalf("a search for the key found %d lines (%v), want none", len(found.Hits), err)
	}

	if removed := started.command(t, started.status, "/delkey #lounge"); removed.Note != "Blowfish key removed for #lounge." {
		t.Fatalf("/delkey from the server buffer answered %+v", removed)
	}
	started.waitForLine(t, "the line about the removed key", started.lounge, func(message domain.Message) bool {
		return message.Kind == domain.KindError && strings.HasPrefix(message.Text, "Blowfish key removed.")
	})
	started.waitForCipher(t, "the room shown without a key", started.lounge, "")
	started.command(t, started.lounge, "readable again")
	if line = nextHeard(t, heard, "a line after /delkey"); line.Text != "readable again" {
		t.Fatalf("the wire carried %+v", line)
	}
	if again := started.command(t, started.lounge, "/delkey"); again.Note != "No Blowfish key is saved for #lounge." {
		t.Fatalf("a second /delkey answered %+v", again)
	}
	started.waitForCipher(t, "the room shown without a key once more, for a device that missed it", started.lounge, "")
}

func TestAKeyChosenByHandOutlivesAnExchangeThatFinishedJustBefore(t *testing.T) {
	for name, chosen := range map[string]*domain.CipherKey{"a key saved by hand": &roomKey, "a key removed by hand": nil} {
		t.Run(name, func(t *testing.T) {
			started := startChat(t)
			ctx := t.Context()
			started.server.Hold("zeph")
			heard := overhear(started.server)
			network := started.bufferNamed(t, "#lounge").Network
			session, err := started.bouncer.sessionOf(network)
			if err != nil {
				t.Fatal(err)
			}
			started.command(t, started.status, "/setkey zeph ecb:earlier")
			started.command(t, started.status, "/keyx zeph")
			offer, ok := fish.ParseHandshake(nextHeard(t, heard, "the offer").Text)
			if !ok {
				t.Fatal("the wire carried no offer")
			}
			theirs, secret, err := fish.Answer(offer.Public)
			if err != nil {
				t.Fatal(err)
			}
			exchanged := domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}

			busy, finished := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(finished) })
			t.Cleanup(release)
			decided := make(chan error, 1)
			go func() {
				_, err := perform(ctx, started.bouncer, func(ctx context.Context) (struct{}, error) {
					close(busy)
					<-finished
					running, err := started.bouncer.running(network)
					if err != nil {
						return struct{}{}, err
					}
					if chosen == nil {
						err = started.bouncer.store.DropCipherKey(ctx, running.id, "zeph")
					} else {
						err = started.bouncer.store.SaveCipherKey(ctx, running.id, "zeph", *chosen)
					}
					started.bouncer.applyKey(ctx, running, "zeph", chosen)
					return struct{}{}, err
				})
				select {
				case decided <- err:
				default:
				}
			}()
			<-busy
			started.server.Notice("zeph", "reader", fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String())
			waiting, stop := context.WithTimeout(ctx, waitLimit)
			defer stop()
			for !session.Holds("zeph", exchanged) {
				select {
				case <-waiting.Done():
					t.Fatal("the session never finished the exchange")
				case <-time.After(time.Millisecond):
				}
			}
			release()
			if err := <-decided; err != nil {
				t.Fatal(err)
			}
			started.command(t, started.lounge, "after both")

			kept, err := started.bouncer.store.CipherKeys(ctx, network)
			if err != nil {
				t.Fatal(err)
			}
			held := started.bouncer.keyOf(network, "zeph")
			zeph := started.bufferNamed(t, "zeph")
			if chosen == nil {
				if _, saved := kept["zeph"]; saved || held != nil || zeph.Cipher != "" {
					t.Fatalf("the removed key is back: the store has %+v, sends use %+v, the chat reads %q", kept["zeph"], held, zeph.Cipher)
				}
			} else if kept["zeph"] != *chosen || held == nil || *held != *chosen || zeph.Cipher != chosen.Mode || !session.Holds("zeph", *chosen) {
				t.Fatalf("the key saved by hand was replaced: the store has %+v, sends use %+v, the chat reads %q", kept["zeph"], held, zeph.Cipher)
			}
			page, err := started.reader.Page(ctx, zeph.ID, history.Latest(), 50)
			if err != nil {
				t.Fatal(err)
			}
			for _, message := range page.Messages {
				if strings.HasPrefix(message.Text, "Exchanged a Blowfish key") {
					t.Fatalf("the chat announces a key that is not in use: %+v", message)
				}
			}
		})
	}
}

func TestATopicEditWaitsUntilTheTopicOfAKeyedChannelIsKnown(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	network := started.bufferNamed(t, "#lounge").Network
	started.command(t, started.status, "/setkey #elsewhere cbc:"+roomSecret)
	topic := moderation.Action{Kind: moderation.Topic, Text: "would this be sealed", Sealed: new(false)}
	unsaid := topic
	unsaid.Sealed = nil
	for _, action := range []moderation.Action{topic, unsaid} {
		if _, err := started.bouncer.moderate(ctx, network, "#elsewhere", action); err == nil || !strings.Contains(err.Error(), "You are not in #elsewhere") {
			t.Fatalf("a topic for a keyed channel the user is not in gave %v, want word that the user is not in it", err)
		}
	}
	started.server.WithholdNames("#hush")
	started.command(t, started.status, "/setkey #hush cbc:"+roomSecret)
	started.command(t, started.lounge, "/join #hush")
	started.waitFor(t, "own join of #hush", ownLine(domain.KindJoin, started.bufferNamed(t, "#hush").ID))
	if _, err := started.bouncer.moderate(ctx, network, "#hush", topic); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "has not read the topic of #hush yet") {
		t.Fatalf("a topic for a joined keyed channel whose topic has not arrived gave %v, want a refusal that says why", err)
	}
	started.command(t, started.lounge, "/setkey cbc:"+roomSecret)
	if moderated, err := started.bouncer.moderate(ctx, network, "#lounge", topic); err != nil || !moderated.Confirmed {
		t.Fatalf("a topic for a keyed channel whose topic is known gave %+v, %v", moderated, err)
	}
	session, err := started.bouncer.sessionOf(network)
	if err != nil {
		t.Fatal(err)
	}
	started.server.Close()
	for {
		if _, err := session.TopicSealed("#lounge"); errors.Is(err, ircconn.ErrOffline) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the session never noticed that the network went away")
		case <-time.After(time.Millisecond):
		}
	}
	if _, err := started.bouncer.moderate(ctx, network, "#lounge", topic); !errors.Is(err, ErrOffline) {
		t.Fatalf("a topic for a keyed channel while the network is away gave %v, want the network named offline", err)
	}
}

func TestABlowfishKeyForARoomThatIsNotOpenWaitsForIt(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	heard := overhear(started.server)
	if set := started.command(t, started.status, "/setkey #vault ecb:blowfish"); set.Note != "Blowfish key saved for #vault (ECB)." {
		t.Fatalf("/setkey for a channel that is not open answered %+v", set)
	}
	buffers, err := started.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if buffer.Name == "#vault" {
			t.Fatalf("saving a key opened %+v", buffer)
		}
	}
	started.command(t, started.status, "/join #vault")
	vault := started.bufferNamed(t, "#vault")
	if vault.Cipher != domain.CipherECB {
		t.Fatalf("the joined channel reads %+v, want the key that was saved for it", vault)
	}
	started.waitFor(t, "own join of #vault", ownLine(domain.KindJoin, vault.ID))
	started.command(t, vault.ID, "hello world")
	if line := nextHeard(t, heard, "the first line in the channel"); line.Text != "+OK XkRX.1q1Am41qp/L1/F80.K." {
		t.Fatalf("the wire carried %+v, want what other clients send for these words under this key", line)
	}
	for index, bad := range []string{"/setkey ecb:" + strings.Repeat("k", fish.MaxKey+1), "/setkey", "/blow hunter2", "/setkey my secret key"} {
		if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: vault.ID, Text: bad, ClientTag: "bad-" + strconv.Itoa(index)}); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "client tag") {
			t.Errorf("%q gave %v, want a refusal", bad, err)
		}
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: vault.ID, Text: "/setkey cbc:" + strings.Repeat("k", fish.MaxKey+8), ClientTag: "long-key"}); err != nil {
		t.Fatal(err)
	}
	started.waitForLine(t, "word that the long key was cut", vault.ID, func(message domain.Message) bool {
		return message.Kind == domain.KindError && strings.HasSuffix(message.Text, "encrypted now. Only the first 56 bytes of the key are used.")
	})
	started.waitForCipher(t, "the channel under the longer key", vault.ID, domain.CipherCBC)
}

func TestBlowfishKeysAreBackAfterARestart(t *testing.T) {
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	heard := overhear(server)
	path := filepath.Join(t.TempDir(), "chat.db")
	other := filepath.Join(t.TempDir(), "other.key")
	if _, err := encryption.CreateKeyFile(other); err != nil {
		t.Fatal(err)
	}
	for pass := range 3 {
		if !t.Run([]string{"before", "after", "with another key file"}[pass], func(t *testing.T) {
			ctx := t.Context()
			var options history.Options
			if pass == 2 {
				options.KeyFile = other
			}
			store, err := history.OpenWith(ctx, path, options)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := store.Close(context.WithoutCancel(ctx)); err != nil {
					t.Error(err)
				}
			}()
			started := chat{bouncer: New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming}), server: server, reader: store.Reader()}
			run, stop := context.WithCancel(ctx)
			go func() {
				if err := started.bouncer.Run(run); err != nil {
					t.Error(err)
				}
			}()
			defer func() { stop(); <-started.bouncer.stopped }()
			if _, started.events, err = started.bouncer.Watch(ctx); err != nil {
				t.Fatal(err)
			}
			defer started.events.Close()
			if pass == 0 {
				if _, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "simnet", Address: server.Addr(), Nick: "reader", Channels: []domain.ChannelConfig{{Name: "#lounge"}}}); err != nil {
					t.Fatal(err)
				}
			}
			if pass == 2 {
				started.waitFor(t, "a line about the key that cannot be read", func(event domain.Event) bool {
					appended, ok := event.(domain.MessageAppended)
					return ok && appended.Message.Kind == domain.KindError && strings.Contains(appended.Message.Text, "cannot read the Blowfish key saved for #lounge with the current encryption key. Nothing is sent there until you save the key again or remove it with /delkey #lounge.")
				})
			}
			started.waitFor(t, "own join of #lounge", func(event domain.Event) bool {
				appended, ok := event.(domain.MessageAppended)
				return ok && appended.Message.Self && appended.Message.Kind == domain.KindJoin
			})
			lounge := started.bufferNamed(t, "#lounge")
			if pass == 0 {
				started.command(t, lounge.ID, "/setkey cbc:"+roomSecret)
				chat := started.command(t, lounge.ID, "/query zeph").Opened
				started.command(t, chat, "/setkey zeph two words")
				started.waitForCipher(t, "the key of the open private chat", chat, domain.CipherECB)
				return
			}
			if lounge.Cipher != domain.CipherCBC {
				t.Fatalf("the room reads %+v after the restart, want it keyed", lounge)
			}
			if pass == 1 {
				chat := started.bufferNamed(t, "zeph")
				started.command(t, lounge.ID, "/setkey zeph cbc:three more words")
				started.waitForCipher(t, "the new key of a private chat that was open before the restart", chat.ID, domain.CipherCBC)
				started.command(t, lounge.ID, "/delkey zeph")
				started.waitForCipher(t, "the key removed from a private chat that was open before the restart", chat.ID, "")
			}
			if pass == 2 {
				for _, text := range []string{"would be in the clear", "/me would be in the clear", "/topic+ would be sealed"} {
					if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: text, ClientTag: "locked-" + strconv.Itoa(len(text))}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "cannot read the Blowfish key saved for #lounge") {
						t.Fatalf("%q with a key that cannot be read gave %v, want a refusal that says why", text, err)
					}
				}
				if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: lounge.ID, Text: "/setkey cbc:" + roomSecret, ClientTag: "saved-again"}); err != nil {
					t.Fatal(err)
				}
			}
			text := []string{"", "still sealed", "sealed again"}[pass]
			started.command(t, lounge.ID, text)
			if line := nextHeard(t, heard, "a line after the restart"); openedWith(t, roomKey, line.Text) != text {
				t.Fatalf("the wire carried %+v", line)
			}
			if pass == 2 {
				server.DropConnections()
				started.waitFor(t, "own join of #lounge after the connection came back", func(event domain.Event) bool {
					appended, ok := event.(domain.MessageAppended)
					if ok && strings.Contains(appended.Message.Text, "cannot read the Blowfish key") {
						t.Fatalf("the reconnect repeated a line about a key that was saved again: %q", appended.Message.Text)
					}
					return ok && appended.Message.Self && appended.Message.Kind == domain.KindJoin
				})
			}
		}) {
			return
		}
	}
}

func TestABufferThatNamesSeveralChannelsTakesNoBlowfishKey(t *testing.T) {
	started := startChat(t)
	both := started.bufferNamed(t, "#lounge")
	both.Name = "#lounge,#open"
	if _, err := started.bouncer.setKey(t.Context(), both, both.Name, domain.CipherKey{Secret: roomSecret, Mode: domain.CipherCBC}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "names several") {
		t.Fatalf("a key for %s gave %v, want it refused", both.Name, err)
	}
}

func TestAKeyExchangeFromTheComposerEndsInAKeyedPrivateChat(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.server.Hold("zeph")
	heard := overhear(started.server)
	if asked := started.command(t, started.status, "/keyx zeph"); !strings.HasPrefix(asked.Note, "Asked zeph for a Blowfish key exchange.") {
		t.Fatalf("/keyx from the server buffer answered %+v", asked)
	}
	offer, ok := fish.ParseHandshake(nextHeard(t, heard, "the offer").Text)
	if !ok || offer.Answer {
		t.Fatalf("the wire carried %+v, want an offer", offer)
	}
	theirs, secret, err := fish.Answer(offer.Public)
	if err != nil {
		t.Fatal(err)
	}
	started.server.Notice("zeph", "reader", fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String())
	started.waitFor(t, "the line about the exchanged key", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Kind == domain.KindError && strings.HasPrefix(appended.Message.Text, "Exchanged a Blowfish key with zeph (CBC).")
	})
	zeph := started.bufferNamed(t, "zeph")
	if zeph.Cipher != domain.CipherCBC {
		t.Fatalf("the private chat reads %+v, want it keyed", zeph)
	}
	key := domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}
	if kept, err := started.bouncer.store.CipherKeys(ctx, zeph.Network); err != nil || kept["zeph"] != key {
		t.Fatalf("the store keeps %d keys (%v), want the exchanged one for zeph", len(kept), err)
	}
	started.command(t, zeph.ID, "can you read this")
	if line := nextHeard(t, heard, "the first private line"); line.Command != "PRIVMSG" || openedWith(t, key, line.Text) != "can you read this" {
		t.Fatalf("the wire carried %+v", line)
	}
	started.server.Say("zeph", "reader", sealedWith(t, key, "yes"))
	started.waitForLine(t, "the answer under the exchanged key", zeph.ID, func(message domain.Message) bool { return message.Text == "yes" && message.Secrecy == "" })
	page, err := started.reader.Page(ctx, zeph.ID, history.Latest(), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range page.Messages {
		if strings.Contains(message.Text, "DH1080") || strings.Contains(message.Text, secret) {
			t.Fatalf("the exchange itself is in the history: %+v", message)
		}
	}
	started.command(t, started.lounge, "/setkey zeph ecb:two words")
	started.waitForCipher(t, "the private chat under a typed key with a space", zeph.ID, domain.CipherECB)
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/setkey mira ecb:two words", ClientTag: "spaced-stranger"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a key with a space for someone without a private chat gave %v, want a refusal", err)
	}
	if kept, err := started.bouncer.store.CipherKeys(ctx, zeph.Network); err != nil || len(kept) != 1 {
		t.Fatalf("the store keeps %d keys (%v), want only the one for zeph", len(kept), err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/keyx", ClientTag: "keyx-nobody"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("/keyx in a channel gave %v, want a refusal", err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/keyx reader", ClientTag: "keyx-self"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("/keyx with the own nick gave %v, want a refusal", err)
	}
}

func TestRemovingAKeyEndsAnExchangeThatStillWaitsEvenWhenNoKeyIsSaved(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.server.Hold("zeph")
	heard := overhear(started.server)
	started.command(t, started.status, "/keyx zeph")
	offer, ok := fish.ParseHandshake(nextHeard(t, heard, "the offer").Text)
	if !ok || offer.Answer {
		t.Fatalf("the wire carried %+v, want an offer", offer)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.status, Text: "/keyx zeph", ClientTag: "keyx-twice"}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "now with /delkey zeph, which also removes a saved key") {
		t.Fatalf("a second /keyx while the first waits gave %v, want a refusal that names the way out", err)
	}
	if gave := started.command(t, started.status, "/delkey zeph"); gave.Note != "Gave up the key exchange with zeph. No Blowfish key is saved." {
		t.Fatalf("/delkey while an exchange waits answered %+v", gave)
	}
	if nothing := started.command(t, started.status, "/delkey  zeph"); nothing.Note != "No Blowfish key is saved for zeph." {
		t.Fatalf("/delkey with nothing to remove answered %+v", nothing)
	}
	theirs, _, err := fish.Answer(offer.Public)
	if err != nil {
		t.Fatal(err)
	}
	late := fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String()
	started.server.Notice("zeph", "reader", late)
	started.waitFor(t, "the answer to the exchange that was given up, shown as the notice it is", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Kind == domain.KindNotice && appended.Message.Text == late
	})
	if kept, err := started.bouncer.store.CipherKeys(ctx, started.bufferNamed(t, "#lounge").Network); err != nil || len(kept) != 0 {
		t.Fatalf("the store keeps %d keys (%v) after an exchange that was given up", len(kept), err)
	}
	if held := started.bouncer.keyOf(started.bufferNamed(t, "#lounge").Network, "zeph"); held != nil {
		t.Fatalf("sends to zeph use %+v after an exchange that was given up", held)
	}
	started.command(t, started.status, "/keyx zeph")
	if again, ok := fish.ParseHandshake(nextHeard(t, heard, "the new offer").Text); !ok || again.Answer || again.Public == offer.Public {
		t.Fatalf("the wire carried %+v, want a new offer", again)
	}
}

func TestATopicIsSealedOnlyWhenAskedAndReadEitherWay(t *testing.T) {
	var raw []string
	received := make(chan string, 256)
	started := startChatOn(t, simnet.Options{Received: func(line string) {
		select {
		case received <- line:
		default:
		}
	}})
	ctx := t.Context()
	topicOnWire := func(what string) string {
		t.Helper()
		deadline := time.NewTimer(waitLimit)
		defer deadline.Stop()
		for {
			select {
			case line := <-received:
				raw = append(raw, line)
				if text, found := strings.CutPrefix(line, "TOPIC #lounge :"); found {
					return text
				}
			case <-deadline.C:
				t.Fatalf("timed out waiting for %s; the server received %q", what, raw)
			}
		}
	}
	topicShown := func(what, want string) {
		t.Helper()
		started.waitFor(t, what, func(event domain.Event) bool {
			changed, ok := event.(domain.BufferChanged)
			return ok && changed.Buffer.ID == started.lounge && changed.Buffer.Topic.Text == want
		})
	}
	topicMarked := func(what string, sealed bool) {
		t.Helper()
		if buffer := started.bufferNamed(t, "#lounge"); buffer.Topic.Sealed != sealed {
			t.Fatalf("%s is stored as %+v, want sealed %v", what, buffer.Topic, sealed)
		}
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/topic+ the plan", ClientTag: "topic-early"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "save a Blowfish key") {
		t.Fatalf("/topic+ without a key gave %v, want word that a key comes first", err)
	}
	sealed := sealedWith(t, roomKey, "set before the key")
	started.server.SetTopic("zeph", "#lounge", sealed)
	topicShown("the sealed topic, unread", sealed)
	topicMarked("a sealed topic no key opens", false)
	started.command(t, started.lounge, "/setkey cbc:"+roomSecret)
	topicShown("the topic that was already there, read with the new key", "set before the key")
	topicMarked("the topic read with the new key", true)

	started.command(t, started.lounge, "/topic stays secret")
	if text := topicOnWire("the topic that replaces a sealed one"); !strings.HasPrefix(text, "+OK *") || openedWith(t, roomKey, text) != "stays secret" {
		t.Fatalf("/topic over a sealed topic put %q on the wire, want it sealed like the one before", text)
	}
	topicShown("the replaced topic, read", "stays secret")
	if moderated, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: "edited in settings"}); err != nil || !moderated.Confirmed {
		t.Fatalf("the topic from channel settings gave %+v, %v", moderated, err)
	}
	if text := topicOnWire("the topic from channel settings"); !strings.HasPrefix(text, "+OK *") || openedWith(t, roomKey, text) != "edited in settings" {
		t.Fatalf("channel settings put %q on the wire over a sealed topic", text)
	}
	topicShown("the topic from channel settings, read", "edited in settings")
	started.server.SetTopic("zeph", "#lounge", "")
	topicShown("the topic cleared by someone else", "")
	topicMarked("the cleared topic", false)
	if moderated, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: "edited in settings, and more", Sealed: new(true)}); err != nil || !moderated.Confirmed {
		t.Fatalf("an edit started from an encrypted topic gave %+v, %v", moderated, err)
	}
	if text := topicOnWire("an edit started from an encrypted topic that someone cleared meanwhile"); !strings.HasPrefix(text, "+OK *") || openedWith(t, roomKey, text) != "edited in settings, and more" {
		t.Fatalf("an edit started from an encrypted topic put %q on the wire after the topic was cleared", text)
	}
	topicShown("the edit started from the encrypted topic, read", "edited in settings, and more")
	topicMarked("the edit started from the encrypted topic", true)
	for text, reason := range map[string]string{"two\nlines": "one line", strings.Repeat("long ", 50): "at most 208 bytes"} {
		if _, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: text}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), reason) {
			t.Fatalf("%q over a sealed topic gave %v, want a refusal that says %q", text, err, reason)
		}
	}
	if moderated, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: "   "}); err != nil || !moderated.Confirmed {
		t.Fatalf("clearing a sealed topic gave %+v, %v", moderated, err)
	}
	if text := topicOnWire("the cleared topic"); text != "" {
		t.Fatalf("clearing a sealed topic put %q on the wire, want no topic", text)
	}
	topicShown("no topic", "")
	started.command(t, started.lounge, "/topic plain after clearing")
	if text := topicOnWire("the topic after clearing"); text != "plain after clearing" {
		t.Fatalf("/topic after a cleared topic put %q on the wire, want the words as typed", text)
	}

	started.server.SetTopic("zeph", "#lounge", "open again")
	topicShown("a plain topic from someone else", "open again")
	topicMarked("a plain topic from someone else", false)
	if _, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: "from an app that does not say"}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "Update the app") {
		t.Fatalf("a settings edit over a plain topic from an app that cannot say where it started gave %v, want a refusal", err)
	}
	if moderated, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: "settings over a plain topic", Sealed: new(false)}); err != nil || !moderated.Confirmed {
		t.Fatalf("an edit started from a plain topic gave %+v, %v", moderated, err)
	}
	if text := topicOnWire("an edit started from a plain topic"); text != "settings over a plain topic" {
		t.Fatalf("an edit started from a plain topic put %q on the wire, want the words as typed", text)
	}
	topicShown("the plain edit", "settings over a plain topic")
	started.command(t, started.lounge, "/topic stays readable")
	if text := topicOnWire("the plain topic"); text != "stays readable" {
		t.Fatalf("/topic put %q on the wire, want the words as typed", text)
	}
	topicShown("the plain topic", "stays readable")
	started.command(t, started.lounge, "/topic+ the plan")
	if text := topicOnWire("the sealed topic"); !strings.HasPrefix(text, "+OK *") || openedWith(t, roomKey, text) != "the plan" {
		t.Fatalf("/topic+ put %q on the wire", text)
	}
	topicShown("the sealed topic, read", "the plan")
	started.command(t, started.lounge, "/delkey")
	topicShown("the sealed topic once the key is gone", "the plan")
	started.command(t, started.lounge, "/topic no key left")
	if text := topicOnWire("the topic without a key"); text != "no key left" {
		t.Fatalf("/topic without a key put %q on the wire", text)
	}
	topicShown("the topic without a key", "no key left")
	if moderated, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Topic, Text: "settings without a key", Sealed: new(true)}); err != nil || !moderated.Confirmed {
		t.Fatalf("an edit started from an encrypted topic after the key was removed gave %+v, %v", moderated, err)
	}
	if text := topicOnWire("an edit started from an encrypted topic after the key was removed"); text != "settings without a key" {
		t.Fatalf("an edit without a key put %q on the wire, want the words as typed", text)
	}
	topicShown("the edit without a key", "settings without a key")
	started.command(t, started.lounge, "/setkey cbc:"+roomSecret)
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/topic+ " + strings.Repeat("long ", 60), ClientTag: "topic-long"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "at most 208 bytes") {
		t.Fatalf("a sealed topic longer than the network takes gave %v, want word of how long it can be", err)
	}
	if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/topic+ " + strings.Repeat("k", 208), ClientTag: "topic-fits"}); err != nil {
		t.Fatal(err)
	}
	if text := topicOnWire("the longest sealed topic"); len(text) > 300 || openedWith(t, roomKey, text) != strings.Repeat("k", 208) {
		t.Fatalf("the longest sealed topic put %d characters on the wire", len(text))
	}
}
