package ircconn_test

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/fish"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

var (
	vaultKey = domain.CipherKey{Secret: "blowfish", Mode: domain.CipherECB}
	zephKey  = domain.CipherKey{Secret: "s3cr3t-Key!", Mode: domain.CipherCBC}
)

type wire struct {
	mu      guard.Mutex
	heard   []simnet.Heard
	changed chan struct{}
}

func tap(server *simnet.Server) *wire {
	w := &wire{changed: make(chan struct{}, 1)}
	server.OnHeard(func(said simnet.Heard) {
		w.mu.Lock()
		w.heard = append(w.heard, said)
		w.mu.Unlock()
		select {
		case w.changed <- struct{}{}:
		default:
		}
	})
	return w
}

func (w *wire) next(t *testing.T, what string, match func(simnet.Heard) bool) simnet.Heard {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		w.mu.Lock()
		at := slices.IndexFunc(w.heard, match)
		var found simnet.Heard
		if at >= 0 {
			found = w.heard[at]
			w.heard = slices.Delete(w.heard, at, at+1)
		}
		w.mu.Unlock()
		if at >= 0 {
			return found
		}
		select {
		case <-w.changed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func to(target string) func(simnet.Heard) bool {
	return func(said simnet.Heard) bool { return said.Target == target }
}

func cipherOf(t *testing.T, key domain.CipherKey) *fish.Cipher {
	t.Helper()
	cipher, err := fish.New(key.Secret, key.Mode == domain.CipherCBC)
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func sealed(t *testing.T, key domain.CipherKey, text string) string {
	t.Helper()
	out, err := cipherOf(t, key).Seal(text)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func opened(t *testing.T, key domain.CipherKey, text string) string {
	t.Helper()
	out, err := cipherOf(t, key).Open(text)
	if err != nil {
		t.Fatalf("%q does not open with the key: %v", text, err)
	}
	return out
}

func said(text string) func(ircconn.Line) bool {
	return func(line ircconn.Line) bool { return line.Text == text }
}

func TestAKeyedRoomReadsSealedTalkAndMarksWhatItCouldNotKeepSecret(t *testing.T) {
	server := startNetwork(t, simnet.Options{StatusMsg: "@+", Channels: []simnet.ChannelOptions{{Name: "#vault", Topic: sealed(t, vaultKey, "the plan"), TopicBy: "zeph"}}})
	server.Join("zeph", "#vault")
	server.Join("zeph", "#open")
	keys := map[string]domain.CipherKey{"#Vault": vaultKey, "zeph": zephKey}
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Live: true, Keys: keys, Channels: []ircconn.Channel{{Name: "#vault"}, {Name: "#open"}}})
	sink.waitFor(t, "both joins", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return selfJoins(lines, "#vault") == 1 && selfJoins(lines, "#open") == 1
	})
	waitTopic(t, sink, "#vault", "the topic the channel already had, read with the key", func(topic domain.Topic) bool { return topic.Text == "the plan" && topic.Sealed })

	server.Say("zeph", "#vault", "+OK XkRX.1q1Am41qp/L1/F80.K.")
	sink.waitFor(t, "a sealed line read as its words, for the live view too", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#vault" && line.Text == "hello world" && line.LiveText == "hello world" && line.Secrecy == ""
	}))
	server.Say("zeph", "#vault", sealed(t, vaultKey, "\x02bold\x02 move"))
	sink.waitFor(t, "formatting inside a sealed line", hasLine(func(line ircconn.Line) bool {
		return line.Text == "bold move" && slices.Equal(line.Style, []domain.Span{{Text: "bold", Bold: true}, {Text: " move"}})
	}))
	server.Say("zeph", "#vault", "in the clear")
	sink.waitFor(t, "a line that arrived unencrypted, marked", hasLine(func(line ircconn.Line) bool {
		return line.Text == "in the clear" && line.Secrecy == domain.SecrecyPlain
	}))
	foreign := sealed(t, domain.CipherKey{Secret: "another key", Mode: domain.CipherECB}, "nobody here reads this")
	server.Say("zeph", "#vault", foreign)
	sink.waitFor(t, "a line sealed with another key, kept as it came and marked", hasLine(func(line ircconn.Line) bool {
		return line.Text == foreign && line.Secrecy == domain.SecrecySealed
	}))
	server.Say("zeph", "#vault", "\x01ACTION "+sealed(t, vaultKey, "waves")+"\x01")
	server.Say("zeph", "#vault", sealed(t, vaultKey, "\x01ACTION nods\x01"))
	for _, words := range []string{"waves", "nods"} {
		sink.waitFor(t, "an action sealed either way round: "+words, hasLine(func(line ircconn.Line) bool {
			return line.Kind == domain.KindAction && line.Text == words && line.Secrecy == ""
		}))
	}
	server.Notice("zeph", "#vault", sealed(t, vaultKey, "heads up"))
	sink.waitFor(t, "a sealed notice", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Target == "#vault" && line.Text == "heads up" && line.Secrecy == ""
	}))
	server.Say("zeph", "@#vault", sealed(t, vaultKey, "ops only"))
	sink.waitFor(t, "a sealed line to the operators of the channel, kept in the channel", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#vault" && line.Text == "ops only" && line.Secrecy == ""
	}))
	server.Notice("zeph", "@#vault", sealed(t, vaultKey, "ops notice"))
	sink.waitFor(t, "a sealed notice to the operators of the channel, kept in the channel", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Target == "#vault" && line.Text == "ops notice"
	}))
	server.Notice("zeph", "+#vault", sealed(t, vaultKey, "voiced notice"))
	sink.waitFor(t, "a sealed notice to the voiced members of the channel, kept in the channel", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Target == "#vault" && line.Text == "voiced notice"
	}))
	server.Say("zeph", "+#vault", "voiced in the clear")
	sink.waitFor(t, "an unencrypted line to the voiced members, in the buffer of that name as before and unmarked", hasLine(func(line ircconn.Line) bool {
		return line.Target == "+#vault" && line.Text == "voiced in the clear" && line.Secrecy == ""
	}))
	server.Say("zeph", "@#vault", "ops in the clear")
	sink.waitFor(t, "an unencrypted line to the operators, in the private chat with its sender as before, marked there for the key of that chat", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Text == "ops in the clear" && line.Secrecy == domain.SecrecyPlain
	}))
	server.Notice("zeph", "@#vault", "ops notice in the clear")
	sink.waitFor(t, "an unencrypted notice to the operators, outside the channel and unmarked", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Text == "ops notice in the clear" && line.Target != "#vault" && line.Secrecy == ""
	}))
	server.Say("zeph", "@#open", "ops of the open channel")
	sink.waitFor(t, "an unencrypted line to the operators of a channel without a key, marked in the private chat whose key it skipped", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Text == "ops of the open channel" && line.Secrecy == domain.SecrecyPlain
	}))
	server.Say("zeph", "@#open", sealed(t, zephKey, "ops words for silt"))
	sink.waitFor(t, "a line to the operators of a channel without a key, read with the key of the private chat it lands in", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Text == "ops words for silt" && line.Secrecy == ""
	}))
	server.Say("zeph", "silt", sealed(t, zephKey, "private words"))
	sink.waitFor(t, "a sealed private message, read with the key of that nick", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Text == "private words" && line.Secrecy == ""
	}))
	server.Say("zeph", "silt", sealed(t, vaultKey, "wrong room"))
	sink.waitFor(t, "a private message sealed with the key of a channel, marked", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Secrecy == domain.SecrecySealed
	}))
	server.SetTopic("zeph", "#vault", sealed(t, vaultKey, "the new plan"))
	waitTopic(t, sink, "#vault", "a sealed topic change", func(topic domain.Topic) bool { return topic.Text == "the new plan" })
	sink.waitFor(t, "the line about the topic change", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindTopic && line.Text == "the new plan"
	}))

	server.Say("zeph", "#open", "nothing to hide")
	server.Say("zeph", "#open", "+OK XkRX.1q1Am41qp/L1/F80.K.")
	sink.waitFor(t, "talk in a room without a key, unmarked", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#open" && line.Text == "nothing to hide" && line.Secrecy == ""
	}))
	sink.waitFor(t, "ciphertext in a room without a key, marked", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#open" && line.Text == "+OK XkRX.1q1Am41qp/L1/F80.K." && line.Secrecy == domain.SecrecySealed
	}))
}

func TestSavingAKeyReadsTheTopicThatWasAlreadyThere(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#vault", Topic: sealed(t, vaultKey, "the plan"), TopicBy: "zeph"}}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#vault"}}})
	waitTopic(t, sink, "#vault", "the sealed topic, unread", func(topic domain.Topic) bool { return strings.HasPrefix(topic.Text, "+OK ") && !topic.Sealed })
	if _, reread := session.OpenTopic("#vault"); reread {
		t.Fatal("the topic was read without a key")
	}
	if err := session.SetKey("#vault", domain.CipherKey{Secret: "not it", Mode: domain.CipherECB}); err != nil {
		t.Fatal(err)
	}
	if topic, reread := session.OpenTopic("#vault"); reread {
		t.Fatalf("the topic was read with a key that does not fit: %+v", topic)
	}
	if err := session.SetKey("#VAULT", vaultKey); err != nil {
		t.Fatal(err)
	}
	if topic, reread := session.OpenTopic("#Vault"); !reread || topic.Text != "the plan" || topic.By != "zeph" {
		t.Fatalf("the topic under the saved key = %+v (%t), want the plan as zeph set it", topic, reread)
	}
	if topic, reread := session.OpenTopic("#vault"); !reread || topic.Text != "the plan" || !topic.Sealed {
		t.Fatalf("saving the key again = %+v (%t), want the topic once more so a failed write can be repeated", topic, reread)
	}
	if err := session.SetKey("#vault", domain.CipherKey{Secret: strings.Repeat("k", fish.MaxKey+1), Mode: domain.CipherECB}); !errors.Is(err, fish.ErrKey) {
		t.Fatalf("a key too long for ECB was saved: %v", err)
	}
}

func TestAKeyThatCannotBeReadKeepsTheConversationFromGoingOutInTheClear(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("zeph", "#vault")
	server.SetTopic("zeph", "#vault", sealed(t, vaultKey, "the plan"))
	server.Hold("mara")
	server.Hold("olin")
	locked := map[string]domain.CipherKey{"#vault": {Mode: domain.CipherCBC, Unreadable: true}, "Mara": {Mode: domain.CipherECB, Exchanged: true, Unreadable: true}, "olin": {Mode: domain.CipherECB}}
	heard := tap(server)
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: locked, Channels: []ircconn.Channel{{Name: "#vault"}}, InviteCommands: []string{"mara open sesame"}})
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
	vault := locked["#vault"]
	for _, attempt := range []struct {
		named string
		say   func() error
	}{
		{"#vault", func() error {
			_, err := session.Say(t.Context(), "#vault", "in the clear", ircconn.SayOptions{})
			return err
		}},
		{"#vault", func() error {
			_, err := session.Say(t.Context(), "#vault", "in the clear", ircconn.SayOptions{Key: &vault, Action: true})
			return err
		}},
		{"#vault", func() error {
			_, err := session.Say(t.Context(), "@#vault", "in the clear", ircconn.SayOptions{Notice: true})
			return err
		}},
		{"MARA", func() error {
			_, err := session.Say(t.Context(), "MARA", "in the clear", ircconn.SayOptions{})
			return err
		}},
		{"olin", func() error {
			_, err := session.Say(t.Context(), "olin", "in the clear", ircconn.SayOptions{})
			return err
		}},
	} {
		if refused, ok := errors.AsType[ircconn.RefusedError](attempt.say()); !ok || !strings.Contains(refused.Reason, "cannot read the Blowfish key saved for "+attempt.named+" ") || !strings.HasSuffix(refused.Reason, "/delkey "+attempt.named+".") {
			t.Errorf("a send to %s gave %+v, want a refusal that names the unreadable key", attempt.named, refused)
		}
	}
	for _, raw := range []string{"PRIVMSG #vault :in the clear", "NOTICE mara,zeph :in the clear"} {
		if refused, ok := errors.AsType[ircconn.RefusedError](session.Quote(t.Context(), raw)); !ok || !strings.Contains(refused.Reason, "Blowfish key") {
			t.Errorf("%q gave %+v, want it refused", raw, refused)
		}
	}
	if _, err := session.Say(t.Context(), "zeph", "marker", ircconn.SayOptions{}); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the first line on the wire", func(simnet.Heard) bool { return true }); line.Target != "zeph" || line.Text != "marker" {
		t.Fatalf("the wire carried %+v before the marker", line)
	}
	unreadableHere := sealed(t, vaultKey, "unreadable here")
	server.Say("zeph", "#vault", unreadableHere)
	server.Say("zeph", "#vault", "readable anywhere")
	sink.waitFor(t, "an encrypted line, kept as it came and marked", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#vault" && line.Text == unreadableHere && line.Secrecy == domain.SecrecySealed
	}))
	sink.waitFor(t, "a line in the clear, marked", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#vault" && line.Text == "readable anywhere" && line.Secrecy == domain.SecrecyPlain
	}))
	if seen, err := session.TopicSealed("#vault"); err != nil || !seen.Sealed {
		t.Fatalf("the encrypted topic of a channel whose key cannot be read: sealed %t, %v", seen.Sealed, err)
	}
	if err := session.SetKey("#vault", vaultKey); err != nil {
		t.Fatal(err)
	}
	again := vaultKey
	if _, err := session.Say(t.Context(), "#vault", "under the key saved again", ircconn.SayOptions{Key: &again}); err != nil {
		t.Fatalf("a send after the key was saved again: %v", err)
	}
	if line := heard.next(t, "the line under the key saved again", to("#vault")); opened(t, vaultKey, line.Text) != "under the key saved again" {
		t.Fatalf("the wire carried %+v", line)
	}
}

func TestEveryWayToNameAKeyedConversationStaysOutOfTheClear(t *testing.T) {
	server := startNetwork(t, simnet.Options{StatusMsg: "@+"})
	server.Join("zeph", "#vault")
	server.Join("zeph", "#open")
	server.Hold("mara")
	keys := map[string]domain.CipherKey{"#vault": vaultKey, "mara": zephKey, "#pair,#open": vaultKey, "zeph,#open": vaultKey}
	heard := tap(server)
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: keys, Channels: []ircconn.Channel{{Name: "#vault"}, {Name: "#open"}}, InviteCommands: []string{"zeph,#open in the clear"}})
	sink.waitFor(t, "both joins", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		joined := 0
		for _, line := range lines {
			if line.Kind == domain.KindJoin && line.Self {
				joined++
			}
		}
		return joined == 2
	})
	for _, target := range []string{"+@#vault", "@+#vault", "@mara", "#open,#vault", "mara,#open", "#open,+@#vault"} {
		if _, err := session.Say(t.Context(), target, "in the clear", ircconn.SayOptions{}); !strings.Contains(fmt.Sprint(err), "Blowfish key is set for") {
			t.Errorf("a message to %s gave %v, want it refused for the key", target, err)
		}
	}
	paired := vaultKey
	if _, err := session.Say(t.Context(), "#pair,#open", "in the clear", ircconn.SayOptions{Key: &paired}); !strings.Contains(fmt.Sprint(err), "Blowfish key is set for #pair,#open") {
		t.Errorf("a message to a buffer that names several channels and holds a key gave %v, want it refused", err)
	}
	if _, err := session.Say(t.Context(), "#lone,#open", "in the clear", ircconn.SayOptions{Key: &paired}); !strings.Contains(fmt.Sprint(err), "Blowfish key is set for #lone,#open") {
		t.Errorf("a message written under a key for a buffer that names several channels, sent after the key went away, gave %v, want it refused", err)
	}
	for _, raw := range []string{"PRIVMSG +@#vault :in the clear", "NOTICE @mara :in the clear", "TOPIC #vault :in the clear", "topic +@#vault :in the clear", "PRIVMSG #pair,#open :in the clear"} {
		if refused, ok := errors.AsType[ircconn.RefusedError](session.Quote(t.Context(), raw)); !ok || !strings.Contains(refused.Reason, "Blowfish key is set here") {
			t.Errorf("%q gave %+v, want it refused", raw, refused)
		}
	}
	if err := session.Quote(t.Context(), "TOPIC #vault"); err != nil {
		t.Fatalf("asking for the topic: %v", err)
	}
	replaced := vaultKey
	if err := session.SetKey("#vault", domain.CipherKey{Secret: "a newer key", Mode: domain.CipherCBC}); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Say(t.Context(), "#vault", "under the replaced key", ircconn.SayOptions{Key: &replaced}); !errors.Is(err, ircconn.ErrKeyChanged) {
		t.Fatalf("a send under a key that was replaced before it began: %v", err)
	}
	if _, err := session.Say(t.Context(), "zeph", "marker", ircconn.SayOptions{}); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the first line on the wire", func(simnet.Heard) bool { return true }); line.Target != "zeph" || line.Text != "marker" {
		t.Fatalf("the wire carried %+v before the marker", line)
	}
}

func TestAKeyExchangeReplayedFromHistoryIsNotAnswered(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("zeph")
	heard := tap(server)
	theirs, err := fish.NewExchange()
	if err != nil {
		t.Fatal(err)
	}
	server.ReplayNotices("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String(), fish.Handshake{Public: theirs.Public(), Answer: true}.String())
	server.Say("zeph", "silt", "after the replay")
	sink.waitFor(t, "the line after the replay", hasLine(said("after the replay")))
	if _, err := session.Say(t.Context(), "zeph", "marker", ircconn.SayOptions{}); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the first line to zeph", to("zeph")); line.Command != "PRIVMSG" || line.Text != "marker" {
		t.Fatalf("the replayed offer was answered: %+v", line)
	}
	missed := 0
	for _, line := range sink.settled(t, session) {
		switch {
		case line.Key != nil || strings.HasPrefix(line.Text, "DH1080_"):
			t.Fatalf("a replayed handshake came through as %+v", line)
		case line.Target == "zeph" && strings.Contains(line.Text, "asked for a Blowfish key exchange while blabbrr was away. /keyx zeph starts one."):
			missed++
		}
	}
	if missed != 1 {
		t.Fatalf("%d lines tell about the offer made while blabbrr was away, want 1", missed)
	}
}

func TestSayingInAKeyedRoomPutsOnlyCiphertextOnTheWire(t *testing.T) {
	for _, kind := range []network{modern, echoOnly, ackOnly, plain} {
		t.Run(kind.name, func(t *testing.T) {
			server, session, sink := chatting(t, kind, simnet.Options{}, time.Minute)
			heard := tap(server)
			if err := session.SetKey("#chat", zephKey); err != nil {
				t.Fatal(err)
			}
			key := zephKey
			sent, err := session.Say(t.Context(), "#chat", "the \x02plan\x02 holds", ircconn.SayOptions{Key: &key})
			if err != nil {
				t.Fatal(err)
			}
			if len(sent) != 1 || !sent[0].Self || sent[0].Text != "the plan holds" || sent[0].Secrecy != "" || len(sent[0].Style) != 3 || sent[0].MsgID != "" != kind.ids {
				t.Fatalf("sent = %+v", sent)
			}
			line := heard.next(t, "the message", to("#chat"))
			if !strings.HasPrefix(line.Text, "+OK *") || opened(t, key, line.Text) != "the \x02plan\x02 holds" {
				t.Fatalf("the wire carried %q", line.Text)
			}

			if _, err := session.Say(t.Context(), "#chat", "bows", ircconn.SayOptions{Key: &key, Action: true}); err != nil {
				t.Fatal(err)
			}
			line = heard.next(t, "the action", to("#chat"))
			inner, wrapped := strings.CutPrefix(strings.TrimSuffix(line.Text, "\x01"), "\x01ACTION ")
			if !wrapped || opened(t, key, inner) != "bows" {
				t.Fatalf("the wire carried the action %q", line.Text)
			}

			if _, err := session.Say(t.Context(), "#chat", "careful", ircconn.SayOptions{Key: &key, Notice: true}); err != nil {
				t.Fatal(err)
			}
			if line = heard.next(t, "the notice", to("#chat")); line.Command != "NOTICE" || opened(t, key, line.Text) != "careful" {
				t.Fatalf("the wire carried the notice %+v", line)
			}

			long := strings.TrimSpace(strings.Repeat("naïve café ☕ 你好 ", 90))
			pieces, err := session.Say(t.Context(), "#chat", long, ircconn.SayOptions{Key: &key})
			if err != nil {
				t.Fatal(err)
			}
			if len(pieces) < 2 {
				t.Fatalf("a long message went out as %d line", len(pieces))
			}
			var whole []string
			for _, piece := range pieces {
				line = heard.next(t, "a piece of the long message", to("#chat"))
				if len(line.Text) > 512-len(":silt!silt@sim.blabbrr.test PRIVMSG #chat :\r\n") || opened(t, key, line.Text) != piece.Text {
					t.Fatalf("a piece of %d bytes arrived as %q, sent as %q", len(line.Text), line.Text, piece.Text)
				}
				whole = append(whole, piece.Text)
			}
			if strings.Join(whole, " ") != long {
				t.Fatalf("the pieces do not add up to the message: %q", whole)
			}

			if _, err := session.Say(t.Context(), "#chat", "this would be readable", ircconn.SayOptions{}); !errors.Is(err, ircconn.ErrKeyChanged) {
				t.Fatalf("a send without the key in a keyed room: %v", err)
			}
			if _, err := session.Say(t.Context(), "#chat", "marker", ircconn.SayOptions{Key: &key}); err != nil {
				t.Fatal(err)
			}
			if line = heard.next(t, "the next line on the wire", to("#chat")); opened(t, key, line.Text) != "marker" {
				t.Fatalf("the refused send reached the wire as %q", line.Text)
			}

			session.ClearKey("#chat")
			unknown := domain.CipherKey{Secret: "set a moment ago", Mode: domain.CipherECB}
			sent, err = session.Say(t.Context(), "#chat", "the session has not heard of this key", ircconn.SayOptions{Key: &unknown})
			if err != nil {
				t.Fatal(err)
			}
			if len(sent) != 1 || sent[0].Text != "the session has not heard of this key" || sent[0].Secrecy != "" || sent[0].MsgID != "" != kind.ids {
				t.Fatalf("sent = %+v", sent)
			}
			if line = heard.next(t, "the line under the newer key", to("#chat")); opened(t, unknown, line.Text) != "the session has not heard of this key" {
				t.Fatalf("the wire carried %q", line.Text)
			}
			for _, shown := range ownTalk(sink.settled(t, session)) {
				if fish.Sealed(shown.Text) {
					t.Fatalf("ciphertext was shown as an own line: %+v", shown)
				}
			}
		})
	}
}

func TestARawLineCannotSpeakUnencryptedInAKeyedRoom(t *testing.T) {
	for name, statusMsg := range map[string]string{"a server that names its status prefixes": "@+", "a server that names none": ""} {
		t.Run(name, func(t *testing.T) {
			server, session, _ := chatting(t, modern, simnet.Options{StatusMsg: statusMsg}, time.Minute)
			server.Hold("mara")
			heard := tap(server)
			for _, keyed := range []string{"#chat", "zeph", "&local", "+modeless", "##linux", "!safe", "&&odd"} {
				if err := session.SetKey(keyed, vaultKey); err != nil {
					t.Fatal(err)
				}
			}
			for _, raw := range []string{
				"PRIVMSG #chat :hello", "privmsg #CHAT hello", "NOTICE mara,#chat :hello", "PRIVMSG @#chat :hello", "NOTICE %#chat :hello",
				"PRIVMSG @+#chat :hello", "WALLCHOPS #chat :hello", "cnotice zeph #open :hello", "PRIVMSG &local :hello", "PRIVMSG +modeless :hello",
				"PRIVMSG ##linux :hello", "PRIVMSG !safe :hello", "PRIVMSG &&odd :hello", "PRIVMSG @&&odd :hello", "PRIVMSG +&local :hello",
			} {
				refused, ok := errors.AsType[ircconn.RefusedError](session.Quote(t.Context(), raw))
				if !ok || !strings.Contains(refused.Reason, "Blowfish key") {
					t.Errorf("the raw line %q went out: %+v", raw, refused)
				}
			}
			for _, part := range []string{"@#chat", "+#chat", "~#CHAT"} {
				if _, err := session.Say(t.Context(), part, "ops only", ircconn.SayOptions{}); !strings.Contains(fmt.Sprint(err), "only part of the channel") {
					t.Errorf("a message to %s of a keyed channel gave %v, want a refusal", part, err)
				}
			}
			if err := session.Quote(t.Context(), "PRIVMSG mara :hello"); err != nil {
				t.Fatal(err)
			}
			if line := heard.next(t, "the first line on the wire", func(simnet.Heard) bool { return true }); line.Target != "mara" || line.Text != "hello" {
				t.Fatalf("the wire carried %+v", line)
			}
		})
	}
}

func TestAKeyThatArrivesWhileSeveralLinesGoOutStopsTheRest(t *testing.T) {
	server, session, _ := chatting(t, modern, simnet.Options{}, time.Minute)
	heard := tap(server)
	long := strings.TrimSpace(strings.Repeat("the plan holds ", 80))
	sent, err := session.Say(t.Context(), "#chat", long, ircconn.SayOptions{Sent: func(ircconn.Line) error {
		return session.SetKey("#chat", vaultKey)
	}})
	if !errors.Is(err, ircconn.ErrKeyChanged) || len(sent) != 1 {
		t.Fatalf("the send gave %d lines and %v, want the one line from before the key and word that the key changed", len(sent), err)
	}
	if line := heard.next(t, "the line from before the key", to("#chat")); !strings.HasPrefix(line.Text, "the plan holds") {
		t.Fatalf("the wire carried %q first", line.Text)
	}
	key := vaultKey
	for _, broken := range []string{"cut\x00here", "ding\a", "an \x1b[1mescape", "fine\nthen a delete\x7f"} {
		if _, err := session.Say(t.Context(), "#chat", broken, ircconn.SayOptions{Key: &key}); !strings.Contains(fmt.Sprint(err), "control characters") {
			t.Fatalf("%q would not decrypt again and gave %v, want a refusal", broken, err)
		}
	}
	if _, err := session.Say(t.Context(), "#chat", "after the key", ircconn.SayOptions{Key: &key}); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the next line in the room", to("#chat")); opened(t, key, line.Text) != "after the key" {
		t.Fatalf("the wire carried %q after the key arrived", line.Text)
	}

	sent, err = session.Say(t.Context(), "#chat", long, ircconn.SayOptions{Key: &key, Sent: func(ircconn.Line) error {
		return session.SetKey("#chat", zephKey)
	}})
	if !errors.Is(err, ircconn.ErrKeyChanged) || len(sent) != 1 {
		t.Fatalf("a send under a key that was replaced on the way gave %d lines and %v, want the one line under the old key", len(sent), err)
	}
	if line := heard.next(t, "the line under the old key", to("#chat")); !strings.HasPrefix(opened(t, key, line.Text), "the plan holds") {
		t.Fatalf("the wire carried %q under the old key", line.Text)
	}
	session.ClearKey("#chat")
	newer := domain.CipherKey{Secret: "set a moment ago", Mode: domain.CipherECB}
	sent, err = session.Say(t.Context(), "#chat", long, ircconn.SayOptions{Key: &newer, Sent: func(ircconn.Line) error {
		return session.SetKey("#chat", newer)
	}})
	if err != nil || len(sent) < 2 {
		t.Fatalf("a send whose key reached the session on the way gave %d lines and %v, want all of them", len(sent), err)
	}
	for range sent {
		if line := heard.next(t, "a line under the newer key", to("#chat")); !strings.Contains(opened(t, newer, line.Text), "the plan holds") {
			t.Fatalf("the wire carried %q under the newer key", line.Text)
		}
	}
	sent, err = session.Say(t.Context(), "#chat", long, ircconn.SayOptions{Key: &newer, Sent: func(ircconn.Line) error {
		session.ClearKey("#chat")
		return nil
	}})
	if !errors.Is(err, ircconn.ErrKeyChanged) || len(sent) != 1 {
		t.Fatalf("a send under a key that was removed on the way gave %d lines and %v, want the one line from before", len(sent), err)
	}
}

func TestARawLineThatWaitedForItsTurnStillFindsTheKey(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Hold("zeph")
	server.Hold("mara")
	timing := fastTiming
	timing.SendInterval = 2 * time.Second
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "ready", lastNick("silt"))
	heard := tap(server)
	for range 4 {
		if err := session.Quote(t.Context(), "PRIVMSG mara :filler"); err != nil {
			t.Fatal(err)
		}
		heard.next(t, "a filler line", to("mara"))
	}
	waited := make(chan error, 1)
	go func() {
		select {
		case waited <- session.Quote(t.Context(), "PRIVMSG mara,zeph :in the clear"):
		default:
		}
	}()
	select {
	case err := <-waited:
		t.Fatalf("the raw line did not wait for its turn: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := session.SetKey("zeph", zephKey); err != nil {
		t.Fatal(err)
	}
	if refused, ok := errors.AsType[ircconn.RefusedError](<-waited); !ok || refused.Target != "zeph" || !strings.Contains(refused.Reason, "Blowfish key") {
		t.Fatalf("the raw line that waited went out after the key was saved: %+v", refused)
	}
	if err := session.Quote(t.Context(), "PRIVMSG mara :marker"); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the next line on the wire", func(simnet.Heard) bool { return true }); line.Target != "mara" || line.Text != "marker" {
		t.Fatalf("the wire carried %+v", line)
	}
}

func TestATopicEditThatWaitedForItsTurnStillFindsTheKey(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: "readable", TopicBy: "zeph"}}})
	server.Join("zeph", "#chat")
	server.Hold("mara")
	timing := fastTiming
	timing.SendInterval = 2 * time.Second
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Timing: timing, Channels: []ircconn.Channel{{Name: "#chat"}}}, sink)
	t.Cleanup(session.Stop)
	waitTopic(t, sink, "#chat", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "readable" })
	heard := tap(server)
	for range 4 {
		if err := session.Quote(t.Context(), "PRIVMSG mara :filler"); err != nil {
			t.Fatal(err)
		}
		heard.next(t, "a filler line", to("mara"))
	}
	waited := make(chan error, 1)
	go func() {
		select {
		case waited <- session.Moderate(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: "in the clear"}):
		default:
		}
	}()
	select {
	case err := <-waited:
		t.Fatalf("the topic edit did not wait for its turn: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := session.SetKey("#chat", vaultKey); err != nil {
		t.Fatal(err)
	}
	if err := <-waited; !errors.Is(err, ircconn.ErrTopicChanged) {
		t.Fatalf("the topic edit that waited while a key was saved gave %v", err)
	}
	server.SetTopic("zeph", "#chat", "marker")
	waitTopic(t, sink, "#chat", "the marker topic", func(topic domain.Topic) bool { return topic.Text == "marker" })
	for _, line := range sink.settled(t, session) {
		if line.Kind == domain.KindTopic && strings.Contains(line.Text, "in the clear") {
			t.Fatalf("the topic went out in the clear: %+v", line)
		}
	}
}

func TestATopicEditChecksTheKeyAndTheTopicItWasDecidedOn(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: "readable", TopicBy: "zeph"}}})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: map[string]domain.CipherKey{"#chat": vaultKey}, Channels: []ircconn.Channel{{Name: "#chat"}}})
	waitTopic(t, sink, "#chat", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "readable" })
	seen, err := session.TopicSealed("#chat")
	if err != nil || seen.Sealed || seen.Key != vaultKey {
		t.Fatalf("the topic state reads %+v, %v", seen, err)
	}
	server.SetTopic("zeph", "#chat", sealed(t, vaultKey, "now secret"))
	waitTopic(t, sink, "#chat", "the encrypted topic", func(topic domain.Topic) bool { return topic.Text == "now secret" })
	topic := func(text string) moderation.Action { return moderation.Action{Kind: moderation.Topic, Text: text} }
	if err := session.ModerateAfter(t.Context(), "#chat", topic("in the clear"), seen); !errors.Is(err, ircconn.ErrTopicChanged) {
		t.Fatalf("a plain topic decided on before the topic was encrypted gave %v", err)
	}
	for _, text := range []string{"+OK confidential", sealed(t, vaultKey, "looks encrypted")} {
		if err := session.ModerateAfter(t.Context(), "#chat", topic(text), seen); !errors.Is(err, ircconn.ErrTopicChanged) {
			t.Fatalf("%q decided on as a plain topic before the topic was encrypted gave %v", text, err)
		}
	}
	encrypting := seen
	encrypting.Encrypts = true
	if err := session.ModerateAfter(t.Context(), "#chat", topic(sealed(t, vaultKey, "still secret")), encrypting); err != nil {
		t.Fatalf("an encrypted topic under the key it was decided on: %v", err)
	}
	waitTopic(t, sink, "#chat", "the encrypted topic it set", func(topic domain.Topic) bool { return topic.Text == "still secret" })
	if err := session.SetKey("#chat", zephKey); err != nil {
		t.Fatal(err)
	}
	if err := session.ModerateAfter(t.Context(), "#chat", topic(sealed(t, vaultKey, "under the old key")), encrypting); !errors.Is(err, ircconn.ErrTopicChanged) {
		t.Fatalf("a topic encrypted under a key that was replaced gave %v", err)
	}
	server.SetTopic("zeph", "#chat", "marker")
	waitTopic(t, sink, "#chat", "the marker topic", func(topic domain.Topic) bool { return topic.Text == "marker" })
	for _, line := range sink.settled(t, session) {
		if line.Kind == domain.KindTopic && (strings.Contains(line.Text, "in the clear") || strings.Contains(line.Text, "under the old key") || strings.Contains(line.Text, "confidential") || strings.Contains(line.Text, "looks encrypted")) {
			t.Fatalf("a refused topic reached the channel: %+v", line)
		}
	}
}

func TestATopicEditWaitsForTheTopicAgainAfterLeavingTheChannel(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: "readable", TopicBy: "zeph"}}})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: map[string]domain.CipherKey{"#chat": vaultKey}, Channels: []ircconn.Channel{{Name: "#chat"}}})
	waitTopic(t, sink, "#chat", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "readable" })
	seen, err := session.TopicSealed("#chat")
	if err != nil || seen.Sealed {
		t.Fatalf("the topic state reads %+v, %v", seen, err)
	}
	session.Part("#chat", strings.Repeat("a reason far too long for one line ", 20))
	if still, err := session.TopicSealed("#chat"); err != nil || still.Sealed {
		t.Fatalf("a PART that could not be sent left the topic state %+v, %v, want the topic still known", still, err)
	}
	server.Part("silt", "#chat", "")
	sink.waitFor(t, "own part of #chat", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return slices.ContainsFunc(lines, func(line ircconn.Line) bool {
			return line.Kind == domain.KindPart && line.Self && line.Target == "#chat"
		})
	})
	_, heard := sink.lastTopic("#chat")
	if err := session.Quote(t.Context(), "NAMES #chat"); err != nil {
		t.Fatal(err)
	}
	sink.settled(t, session)
	if topic, now := sink.lastTopic("#chat"); now != heard {
		t.Fatalf("the names of #chat after leaving it changed its topic to %+v", topic)
	}
	if left, err := session.TopicSealed("#chat"); err != nil || left.Sealed {
		t.Fatalf("after leaving #chat the topic state gave %+v, %v, want nothing to decide on", left, err)
	}
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: "while away"}, seen); err == nil || !strings.Contains(err.Error(), "You are not in #chat") {
		t.Fatalf("a topic for a channel the user left gave %v, want word that the user is not in it", err)
	}
	server.SetTopic("zeph", "#chat", sealed(t, vaultKey, "secret while away"))
	session.Join(ircconn.Channel{Name: "#chat"})
	waitTopic(t, sink, "#chat", "the topic encrypted while away", func(topic domain.Topic) bool { return topic.Text == "secret while away" })
	if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
		t.Fatalf("after joining again the topic state reads %+v, %v", now, err)
	}
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: "in the clear"}, seen); !errors.Is(err, ircconn.ErrTopicChanged) {
		t.Fatalf("a plain topic decided on before leaving the channel gave %v after joining again", err)
	}
}

func TestAKickLeavesTheTopicToBeReadAgainAndStillOpensWithANewKey(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: sealed(t, vaultKey, "the plan"), TopicBy: "zeph"}}})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	waitTopic(t, sink, "#chat", "the sealed topic, unread", func(topic domain.Topic) bool { return strings.HasPrefix(topic.Text, "+OK ") })
	server.Kick("zeph", "#chat", "silt", "out")
	sink.waitFor(t, "the kick", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindKick && line.Left }))
	_, heard := sink.lastTopic("#chat")
	if err := session.Quote(t.Context(), "NAMES #chat"); err != nil {
		t.Fatal(err)
	}
	sink.settled(t, session)
	if topic, now := sink.lastTopic("#chat"); now != heard {
		t.Fatalf("the names of #chat after the kick changed its topic to %+v", topic)
	}
	if err := session.SetKey("#chat", vaultKey); err != nil {
		t.Fatal(err)
	}
	if topic, reread := session.OpenTopic("#chat"); !reread || topic.Text != "the plan" {
		t.Fatalf("a key saved after the kick read the topic as %+v, %t", topic, reread)
	}
	session.Join(ircconn.Channel{Name: "#chat"})
	sink.waitFor(t, "the join after the kick", func(lines []ircconn.Line, _ []ircconn.Status) bool { return selfJoins(lines, "#chat") == 2 })
	waitTopic(t, sink, "#chat", "the topic read again", func(topic domain.Topic) bool { return topic.Text == "the plan" })
	if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
		t.Fatalf("after joining again the topic state reads %+v, %v", now, err)
	}
}

func TestAnEncryptedTopicTheServerKeepsQuietOrCutsDoesNotEncryptLaterEdits(t *testing.T) {
	for name, options := range map[string]simnet.Options{
		"a server that sends no TOPIC for the same topic": {QuietTopics: true},
		"a server that cuts topics without saying so":     {TopicCut: 30},
	} {
		t.Run(name, func(t *testing.T) {
			current := sealed(t, vaultKey, "the plan")
			options.Channels = []simnet.ChannelOptions{{Name: "#chat", Topic: current, TopicBy: "zeph"}}
			server := startNetwork(t, options)
			server.Join("zeph", "#chat")
			session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: map[string]domain.CipherKey{"#chat": vaultKey}, Channels: []ircconn.Channel{{Name: "#chat"}}})
			server.Mode("zeph", "#chat", "+o", "silt")
			waitTopic(t, sink, "#chat", "the encrypted topic, read", func(topic domain.Topic) bool { return topic.Text == "the plan" || topic.Sealed })
			sink.settled(t, session)
			seen, err := session.TopicSealed("#chat")
			if err != nil || !seen.Sealed {
				t.Fatalf("the encrypted topic reads %+v, %v", seen, err)
			}
			seen.Encrypts = true
			if options.TopicCut > 0 {
				current = sealed(t, vaultKey, "a much longer plan that the server will cut short")
			}
			if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: current}, seen); err != nil && !errors.Is(err, moderation.ErrNoAnswer) {
				t.Fatal(err)
			}
			if options.TopicCut > 0 {
				waitTopic(t, sink, "#chat", "the cut topic", func(topic domain.Topic) bool { return topic.By == "silt" })
			}
			sink.settled(t, session)
			if err := session.Quote(t.Context(), "TOPIC #chat :"); err != nil {
				t.Fatal(err)
			}
			waitTopic(t, sink, "#chat", "the topic the user cleared", func(topic domain.Topic) bool { return topic.Text == "" })
			if now, err := session.TopicSealed("#chat"); err != nil || now.Sealed {
				t.Fatalf("after the user cleared the topic it reads %+v, %v, want later edits readable", now, err)
			}
		})
	}
}

func TestAnOwnClearAfterAnEncryptedTopicTheServerCutAndKeptQuietAboutMakesLaterEditsReadable(t *testing.T) {
	server := startNetwork(t, simnet.Options{QuietTopics: true, TopicCut: 30, Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: sealed(t, vaultKey, "the plan"), TopicBy: "zeph"}}})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: map[string]domain.CipherKey{"#chat": vaultKey}, Channels: []ircconn.Channel{{Name: "#chat"}}})
	server.Mode("zeph", "#chat", "+o", "silt")
	waitTopic(t, sink, "#chat", "the encrypted topic, read", func(topic domain.Topic) bool { return topic.Text == "the plan" || topic.Sealed })
	sink.settled(t, session)
	seen, err := session.TopicSealed("#chat")
	if err != nil || !seen.Sealed {
		t.Fatalf("the encrypted topic reads %+v, %v", seen, err)
	}
	seen.Encrypts = true
	long := sealed(t, vaultKey, "a much longer plan that the server will cut short")
	for attempt := range 2 {
		if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: long}, seen); err != nil && !errors.Is(err, moderation.ErrNoAnswer) {
			t.Fatal(err)
		}
		if attempt == 0 {
			waitTopic(t, sink, "#chat", "the cut topic", func(topic domain.Topic) bool { return topic.By == "silt" })
		}
		sink.settled(t, session)
	}
	plain, err := session.TopicSealed("#chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic}, plain); err != nil && !errors.Is(err, moderation.ErrNoAnswer) {
		t.Fatal(err)
	}
	waitTopic(t, sink, "#chat", "the topic the user cleared", func(topic domain.Topic) bool { return topic.Text == "" })
	if now, err := session.TopicSealed("#chat"); err != nil || now.Sealed {
		t.Fatalf("after the user cleared the topic it reads %+v, %v, want later edits readable", now, err)
	}
}

func TestAnEncryptedTopicStillOnItsWayIsForgottenOnLeavingAndReconnecting(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: "readable", TopicBy: "zeph"}}})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: map[string]domain.CipherKey{"#chat": vaultKey}, Channels: []ircconn.Channel{{Name: "#chat"}}})
	waitTopic(t, sink, "#chat", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "readable" })
	server.HoldTopics()
	onItsWay := func(joins int) {
		t.Helper()
		seen, err := session.TopicSealed("#chat")
		if err != nil || seen.Sealed {
			t.Fatalf("after %d joins the topic state reads %+v, %v, want a plain topic", joins, seen, err)
		}
		seen.Encrypts = true
		if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: sealed(t, vaultKey, "proposed")}, seen); !errors.Is(err, moderation.ErrNoAnswer) {
			t.Fatalf("an encrypted topic the server holds back gave %v, want no answer yet", err)
		}
		if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
			t.Fatalf("after an encrypted topic went out the topic state reads %+v, %v", now, err)
		}
	}
	joined := func(what string, joins int) {
		t.Helper()
		sink.waitFor(t, what, func(lines []ircconn.Line, _ []ircconn.Status) bool { return selfJoins(lines, "#chat") == joins })
		sink.settled(t, session)
	}
	onItsWay(1)
	server.Part("silt", "#chat", "")
	sink.waitFor(t, "own part of #chat", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.Kind == domain.KindPart && line.Self })
	})
	session.Join(ircconn.Channel{Name: "#chat"})
	joined("the join after leaving", 2)
	onItsWay(2)
	server.DropConnections()
	joined("the join after the reconnect", 3)
	if now, err := session.TopicSealed("#chat"); err != nil || now.Sealed {
		t.Fatalf("after the reconnect the topic state reads %+v, %v, want a plain topic", now, err)
	}
}

func TestAnEncryptedTopicThatWentOutCountsUntilTheChannelSaysOtherwise(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: "readable", TopicBy: "zeph", TopicLocked: true}}})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: map[string]domain.CipherKey{"#chat": vaultKey}, Channels: []ircconn.Channel{{Name: "#chat"}}})
	waitTopic(t, sink, "#chat", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "readable" })
	seen, err := session.TopicSealed("#chat")
	if err != nil || seen.Sealed {
		t.Fatalf("the topic state reads %+v, %v", seen, err)
	}
	encrypting := seen
	encrypting.Encrypts = true
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: sealed(t, vaultKey, "proposed")}, encrypting); err == nil {
		t.Fatal("a topic from someone who may not set it in a locked channel went through")
	}
	if now, err := session.TopicSealed("#chat"); err != nil || now.Sealed {
		t.Fatalf("an encrypted topic the server refused made the state %+v, %v, want it plain", now, err)
	}
	server.Mode("zeph", "#chat", "+o", "silt")
	sink.settled(t, session)
	server.HoldTopics()
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: "first, readable"}, seen); !errors.Is(err, moderation.ErrNoAnswer) {
		t.Fatalf("a plain topic the server holds back gave %v, want no answer yet", err)
	}
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: sealed(t, vaultKey, "proposed")}, encrypting); !errors.Is(err, moderation.ErrNoAnswer) {
		t.Fatalf("an encrypted topic the server holds back gave %v, want no answer yet", err)
	}
	if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
		t.Fatalf("after an encrypted topic went out the topic state reads %+v, %v, want it encrypted", now, err)
	}
	if err := session.SetKey("#chat", vaultKey); err != nil {
		t.Fatal(err)
	}
	if topic, reread := session.OpenTopic("#chat"); reread {
		t.Fatalf("saving the key again showed %+v, a topic the server has not set yet", topic)
	}
	if err := session.ModerateAfter(t.Context(), "#chat", moderation.Action{Kind: moderation.Topic, Text: "in the clear"}, seen); !errors.Is(err, ircconn.ErrTopicChanged) {
		t.Fatalf("a plain topic decided on before the encrypted one went out gave %v", err)
	}
	if err := session.Quote(t.Context(), "TOPIC #chat"); err != nil {
		t.Fatal(err)
	}
	sink.settled(t, session)
	if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
		t.Fatalf("a topic reply about the plain topic before it made the state %+v, %v, want it still encrypted", now, err)
	}
	if topic, _ := sink.lastTopic("#chat"); topic.Text != "readable" {
		t.Fatalf("the topic shown is %+v, want the one the server kept", topic)
	}
	server.ReleaseTopics(1)
	waitTopic(t, sink, "#chat", "the plain topic sent first", func(topic domain.Topic) bool { return topic.Text == "first, readable" })
	if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
		t.Fatalf("the echo of an earlier own topic change made the state %+v, %v, want the encrypted topic still on its way", now, err)
	}
	server.ReleaseTopics(1)
	waitTopic(t, sink, "#chat", "the encrypted topic, read", func(topic domain.Topic) bool { return topic.Text == "proposed" })
	if now, err := session.TopicSealed("#chat"); err != nil || !now.Sealed {
		t.Fatalf("the encrypted topic in place reads %+v, %v", now, err)
	}
	server.SetTopic("zeph", "#chat", "plain again")
	waitTopic(t, sink, "#chat", "a plain topic from the operator", func(topic domain.Topic) bool { return topic.Text == "plain again" })
	if now, err := session.TopicSealed("#chat"); err != nil || now.Sealed {
		t.Fatalf("after a plain topic change the topic state reads %+v, %v, want it plain", now, err)
	}
}

func TestATopicEditKnowsWhetherTheTopicOnTheNetworkIsSealed(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{
		{Name: "#vault", Topic: sealed(t, vaultKey, "\x02"), TopicBy: "zeph"},
		{Name: "#open", Topic: "readable", TopicBy: "zeph"},
		{Name: "#quiet"},
	}})
	server.Join("zeph", "#vault")
	keys := map[string]domain.CipherKey{"#vault": vaultKey, "#elsewhere": vaultKey, "#quiet": vaultKey}
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: keys, Channels: []ircconn.Channel{{Name: "#vault"}, {Name: "#open"}, {Name: "#quiet"}}})
	waitTopic(t, sink, "#quiet", "a keyed channel without a topic, known once the names are in", func(topic domain.Topic) bool { return topic.Text == "" })
	waitTopic(t, sink, "#vault", "a sealed topic that is only formatting", func(topic domain.Topic) bool { return topic.Text == "" })
	waitTopic(t, sink, "#open", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "readable" })
	for _, check := range []struct {
		channel string
		sealed  bool
		err     error
	}{
		{"#Vault", true, nil},
		{"#open", false, nil},
		{"#elsewhere", false, nil},
		{"#quiet", false, nil},
		{"#nokey", false, nil},
	} {
		if seen, err := session.TopicSealed(check.channel); seen.Sealed != check.sealed || !errors.Is(err, check.err) {
			t.Errorf("the topic of %s: sealed %t, %v, want %t and %v", check.channel, seen.Sealed, err, check.sealed, check.err)
		}
	}
	server.SetTopic("zeph", "#vault", "now readable")
	waitTopic(t, sink, "#vault", "the readable topic", func(topic domain.Topic) bool { return topic.Text == "now readable" })
	if seen, err := session.TopicSealed("#vault"); seen.Sealed || err != nil {
		t.Fatalf("after a readable topic: sealed %t, %v", seen.Sealed, err)
	}
	server.SetTopic("zeph", "#vault", sealed(t, vaultKey, "sealed again"))
	waitTopic(t, sink, "#vault", "the sealed topic", func(topic domain.Topic) bool { return topic.Text == "sealed again" })
	_, before := sink.lastTopic("#vault")
	server.DropConnections()
	waitTopic(t, sink, "#vault", "the topic after the reconnect", func(topic domain.Topic) bool {
		_, reports := sink.lastTopic("#vault")
		return reports > before && topic.Text == "sealed again"
	})
	if seen, err := session.TopicSealed("#vault"); !seen.Sealed || err != nil {
		t.Fatalf("after the reconnect: sealed %t, %v", seen.Sealed, err)
	}
	server.Close()
	deadline := time.After(waitLimit)
	for {
		seen, err := session.TopicSealed("#vault")
		if errors.Is(err, ircconn.ErrOffline) {
			break
		}
		if !seen.Sealed || err != nil {
			t.Fatalf("while the connection goes away: sealed %t, %v", seen.Sealed, err)
		}
		select {
		case <-deadline:
			t.Fatal("the session never noticed that the network went away")
		case <-time.After(time.Millisecond):
		}
	}
	if seen, err := session.TopicSealed("#nokey"); seen.Sealed || !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("a channel without a key while offline: sealed %t, %v, want the network named offline", seen.Sealed, err)
	}
}

func exchanged(nick string, key domain.CipherKey) func(ircconn.Line) bool {
	return func(line ircconn.Line) bool {
		return line.Target == nick && line.Kind == domain.KindError && line.Key != nil && *line.Key == key
	}
}

func offerFrom(t *testing.T, heard *wire, nick string) fish.Handshake {
	t.Helper()
	line := heard.next(t, "a key exchange notice to "+nick, func(said simnet.Heard) bool { return said.Command == "NOTICE" && said.Target == nick })
	shake, ok := fish.ParseHandshake(line.Text)
	if !ok {
		t.Fatalf("the notice to %s is no key exchange: %q", nick, line.Text)
	}
	return shake
}

func TestAKeyExchangeAgreesOnAKeyThatBothSidesUse(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("zeph")
	heard := tap(server)
	for _, bad := range []string{"", "#chat", "silt", "zeph mara", "zeph,mara"} {
		if err := session.ExchangeKey(t.Context(), bad); !errors.Is(err, ircconn.ErrNoExchange) {
			t.Errorf("a key exchange with %q: %v", bad, err)
		}
	}
	if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	offer := offerFrom(t, heard, "zeph")
	if offer.Answer || !offer.CBC {
		t.Fatalf("the offer = %+v, want an offer for CBC", offer)
	}
	if refused, ok := errors.AsType[ircconn.RefusedError](session.ExchangeKey(t.Context(), "ZEPH")); !ok || !strings.Contains(refused.Reason, "still waiting") {
		t.Fatalf("a second exchange while the first waits: %+v", refused)
	}
	theirs, secret, err := fish.Answer(offer.Public)
	if err != nil {
		t.Fatal(err)
	}
	server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String())
	key := domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}
	sink.waitFor(t, "the exchanged key", hasLine(exchanged("zeph", key)))

	server.Say("zeph", "silt", sealed(t, key, "can you read this"))
	sink.waitFor(t, "a message under the exchanged key", hasLine(said("can you read this")))
	if _, err := session.Say(t.Context(), "zeph", "before the key is passed along", ircconn.SayOptions{}); !errors.Is(err, ircconn.ErrKeyChanged) {
		t.Fatalf("a send right after the exchange, without its key: %v", err)
	}
	earlier := zephKey
	if _, err := session.Say(t.Context(), "zeph", "under the key from before", ircconn.SayOptions{Key: &earlier}); !errors.Is(err, ircconn.ErrKeyChanged) {
		t.Fatalf("a send right after the exchange, under the key it replaced: %v", err)
	}
	if _, err := session.Say(t.Context(), "zeph", "yes", ircconn.SayOptions{Key: &key}); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the answer", to("zeph")); line.Command != "PRIVMSG" || opened(t, key, line.Text) != "yes" {
		t.Fatalf("the wire carried %+v", line)
	}
	for _, line := range sink.settled(t, session) {
		if strings.Contains(line.Text, "DH1080") {
			t.Fatalf("the exchange itself was shown: %+v", line)
		}
	}

	server.Notice("mara", "silt", "DH1080_FINISH "+theirs.Public())
	sink.waitFor(t, "an answer nobody asked for, shown as the notice it is", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Nick == "mara" && strings.HasPrefix(line.Text, "DH1080_FINISH")
	}))
}

func TestAnUnaskedKeyExchangeIsAnsweredUnlessAKeyWasChosenByHand(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("zeph")
	heard := tap(server)
	var last domain.CipherKey
	for round, offer := range []fish.Handshake{{}, {}, {CBC: true, Joined: true}} {
		theirs, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		offer.Public = theirs.Public()
		server.Notice("zeph", "silt", offer.String())
		answer := offerFrom(t, heard, "zeph")
		if !answer.Answer || answer.CBC != offer.CBC || answer.Joined != offer.Joined {
			t.Fatalf("round %d: the answer = %+v, want an answer in the mode and the form that was asked for", round, answer)
		}
		secret, agreed, err := theirs.Secret(answer.Public)
		if err != nil || !agreed {
			t.Fatalf("round %d: agreed = %t, err = %v", round, agreed, err)
		}
		key := domain.CipherKey{Secret: secret, Mode: domain.CipherECB, Exchanged: true}
		if offer.CBC {
			key.Mode = domain.CipherCBC
		}
		if key == last {
			t.Fatal("the second exchange kept the first key")
		}
		sink.waitFor(t, "the key from an exchange the other side began", hasLine(exchanged("zeph", key)))
		last = key
	}

	if err := session.SetKey("zeph", zephKey); err != nil {
		t.Fatal(err)
	}
	theirs, err := fish.NewExchange()
	if err != nil {
		t.Fatal(err)
	}
	server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
	sink.waitFor(t, "a line about the declined exchange", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Key == nil && strings.Contains(line.Text, "The key you saved stays")
	}))
	server.Notice("zeph", "silt", "DH1080_INIT not-a-key")
	server.Say("zeph", "silt", sealed(t, zephKey, "still the old key"))
	sink.waitFor(t, "a message under the key chosen by hand", hasLine(said("still the old key")))
	key := zephKey
	if _, err := session.Say(t.Context(), "zeph", "marker", ircconn.SayOptions{Key: &key}); err != nil {
		t.Fatal(err)
	}
	if line := heard.next(t, "the next line to zeph", to("zeph")); line.Command != "PRIVMSG" {
		t.Fatalf("the declined exchange was answered: %+v", line)
	}
}

func oddAnswer(t *testing.T, offer fish.Handshake) string {
	t.Helper()
	for range 20000 {
		drawn, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		if _, agreed, err := drawn.Secret(offer.Public); err != nil {
			t.Fatal(err)
		} else if !agreed {
			return fish.Handshake{Public: drawn.Public(), CBC: true, Answer: true}.String()
		}
	}
	t.Fatal("no answer in 20000 draws leaves the two sides with different keys")
	return ""
}

func TestAKeyExchangeIsOfferedAgainWhenTheTwoSidesWouldDeriveDifferentKeys(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("zeph")
	heard := tap(server)
	if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	first := offerFrom(t, heard, "zeph")
	server.Notice("zeph", "silt", oddAnswer(t, first))
	second := offerFrom(t, heard, "zeph")
	if second.Answer || second.Public == first.Public {
		t.Fatalf("the second offer = %+v", second)
	}
	theirs, secret, err := fish.Answer(second.Public)
	if err != nil {
		t.Fatal(err)
	}
	server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String())
	sink.waitFor(t, "the key from the second offer", hasLine(exchanged("zeph", domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true})))

	server.Hold("mara")
	if err := session.ExchangeKey(t.Context(), "mara"); err != nil {
		t.Fatal(err)
	}
	server.Notice("mara", "silt", oddAnswer(t, offerFrom(t, heard, "mara")))
	server.Notice("mara", "silt", oddAnswer(t, offerFrom(t, heard, "mara")))
	sink.waitFor(t, "word that the exchange found no key", hasLine(func(line ircconn.Line) bool {
		return line.Target == "mara" && line.Key == nil && strings.Contains(line.Text, "did not end in a key both sides share")
	}))
	if _, err := session.Say(t.Context(), "mara", "no key here", ircconn.SayOptions{}); err != nil {
		t.Fatalf("a plain send after the exchange that found no key: %v", err)
	}
	if err := session.ExchangeKey(t.Context(), "mara"); err != nil {
		t.Fatalf("a new exchange after the one that found no key: %v", err)
	}
}

func keyed(t *testing.T, nick, peer string, crossed time.Duration) (*simnet.Server, *ircconn.Session, *recorder, *wire) {
	t.Helper()
	server := startNetwork(t, simnet.Options{})
	server.Hold(peer)
	timing := fastTiming
	timing.CrossedWait = crossed
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: nick, Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "ready", lastNick(nick))
	return server, session, sink, tap(server)
}

func crossing(t *testing.T, ours fish.Handshake, oursFirst bool) *fish.Exchange {
	t.Helper()
	for {
		drawn, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		if (ours.Public <= drawn.Public()) == oursFirst {
			return drawn
		}
	}
}

func pause(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case <-time.After(wait):
	case <-t.Context().Done():
		t.Fatal("the test ended while it waited")
	}
}

var crossings = map[string]bool{"our offer sorts first": true, "their offer sorts first": false}

func TestOffersThatCrossEndWithTheKeyFromTheAnswerToOurOwnOffer(t *testing.T) {
	for name, oursFirst := range crossings {
		t.Run(name, func(t *testing.T) {
			server, session, sink, heard := keyed(t, "silt", "zeph", time.Minute)
			if err := session.SetKey("zeph", zephKey); err != nil {
				t.Fatal(err)
			}
			if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
				t.Fatal(err)
			}
			ours := offerFrom(t, heard, "zeph")
			theirs := crossing(t, ours, oursFirst)
			server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
			server.Say("zeph", "silt", sealed(t, zephKey, "after their offer"))
			sink.waitFor(t, "the line after their offer", hasLine(said("after their offer")))
			before := zephKey
			if _, err := session.Say(t.Context(), "zeph", "before", ircconn.SayOptions{Key: &before}); err != nil {
				t.Fatal(err)
			}
			if line := heard.next(t, "the next line to zeph", to("zeph")); line.Command != "PRIVMSG" || opened(t, zephKey, line.Text) != "before" {
				t.Fatalf("the wire carried %+v before zeph could answer our offer", line)
			}
			answering, secret, err := fish.Answer(ours.Public)
			if err != nil {
				t.Fatal(err)
			}
			server.Notice("zeph", "silt", fish.Handshake{Public: answering.Public(), CBC: true, Answer: true}.String())
			key := domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}
			sink.waitFor(t, "the key from the answer to our offer", hasLine(exchanged("zeph", key)))
			if _, err := session.Say(t.Context(), "zeph", "after", ircconn.SayOptions{Key: &key}); err != nil {
				t.Fatal(err)
			}
			if line := heard.next(t, "the next line to zeph", to("zeph")); line.Command != "PRIVMSG" || opened(t, key, line.Text) != "after" {
				t.Fatalf("the wire carried %+v, want nothing between the exchange and the line after it", line)
			}
			for _, line := range sink.settled(t, session) {
				if strings.Contains(line.Text, "The key you saved stays") {
					t.Fatalf("an exchange that was asked for was declined: %+v", line)
				}
			}
			if session.ClearKey("zeph") {
				t.Fatal("the exchange that ended in a key was still waiting")
			}
		})
	}
}

func TestAnOfferThatCrossedOursIsAnsweredOnceOursGotNoAnswer(t *testing.T) {
	const crossed = 60 * time.Millisecond
	for name, oursFirst := range crossings {
		t.Run(name, func(t *testing.T) {
			server, session, sink, heard := keyed(t, "silt", "zeph", crossed)
			patience := crossed
			if oursFirst {
				patience = 3 * crossed
			}
			asked := time.Now()
			if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
				t.Fatal(err)
			}
			ours := offerFrom(t, heard, "zeph")
			theirs := crossing(t, ours, oursFirst)
			server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
			answer := offerFrom(t, heard, "zeph")
			if waited := time.Since(asked); waited < patience {
				t.Fatalf("their offer was answered after %v, before zeph had %v to answer ours", waited, patience)
			}
			secret, agreed, err := theirs.Secret(answer.Public)
			if err != nil || !agreed || !answer.Answer || !answer.CBC {
				t.Fatalf("the answer = %+v, agreed %t, err %v", answer, agreed, err)
			}
			key := domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}
			sink.waitFor(t, "the key from the answer to their offer", hasLine(exchanged("zeph", key)))
			late, _, err := fish.Answer(ours.Public)
			if err != nil {
				t.Fatal(err)
			}
			unasked := fish.Handshake{Public: late.Public(), CBC: true, Answer: true}.String()
			server.Notice("zeph", "silt", unasked)
			sink.waitFor(t, "the answer to the offer that was given up, shown as the notice it is", hasLine(func(line ircconn.Line) bool {
				return line.Kind == domain.KindNotice && line.Text == unasked
			}))
			server.Say("zeph", "silt", sealed(t, key, "one key"))
			sink.waitFor(t, "a message under that key", hasLine(said("one key")))
			if !session.Holds("zeph", key) {
				t.Fatal("the late answer replaced the key")
			}
			for _, line := range sink.settled(t, session) {
				if strings.Contains(line.Text, "did not answer") {
					t.Fatalf("an exchange that ended in a key was reported as unanswered: %+v", line)
				}
			}
		})
	}
}

func TestAnOfferThatArrivesLongAfterOursIsAnsweredWithoutAnotherWait(t *testing.T) {
	const crossed = time.Second
	server, session, sink, heard := keyed(t, "silt", "zeph", crossed)
	if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	ours := offerFrom(t, heard, "zeph")
	theirs := crossing(t, ours, false)
	pause(t, crossed+50*time.Millisecond)
	sent := time.Now()
	server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
	answer := offerFrom(t, heard, "zeph")
	if waited := time.Since(sent); waited > crossed-100*time.Millisecond {
		t.Fatalf("their offer waited %v although ours had been unanswered for longer than %v", waited, crossed)
	}
	secret, agreed, err := theirs.Secret(answer.Public)
	if err != nil || !agreed || !answer.Answer {
		t.Fatalf("the answer = %+v, agreed %t, err %v", answer, agreed, err)
	}
	sink.waitFor(t, "the key from the answer to their offer", hasLine(exchanged("zeph", domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true})))
}

func lastKey(t *testing.T, sink *recorder, nick string) domain.CipherKey {
	t.Helper()
	var key domain.CipherKey
	sink.waitFor(t, "a key exchanged with "+nick, func(lines []ircconn.Line, _ []ircconn.Status) bool {
		for _, line := range lines {
			if line.Target == nick && line.Key != nil {
				key = *line.Key
			}
		}
		return key != domain.CipherKey{}
	})
	return key
}

func TestTwoSessionsThatAskEachOtherAtTheSameTimeEndWithOneKey(t *testing.T) {
	const crossed = time.Second
	type side struct {
		nick    string
		server  *simnet.Server
		session *ircconn.Session
		sink    *recorder
		heard   *wire
		offer   fish.Handshake
	}
	silt, mara := &side{nick: "silt"}, &side{nick: "mara"}
	silt.server, silt.session, silt.sink, silt.heard = keyed(t, "silt", "mara", crossed)
	mara.server, mara.session, mara.sink, mara.heard = keyed(t, "mara", "silt", crossed)
	for asking, peer := range map[*side]*side{silt: mara, mara: silt} {
		if err := asking.session.ExchangeKey(t.Context(), peer.nick); err != nil {
			t.Fatal(err)
		}
		asking.offer = offerFrom(t, asking.heard, peer.nick)
	}
	mara.server.Notice("silt", "mara", silt.offer.String())
	silt.server.Notice("mara", "silt", mara.offer.String())
	first, second := silt, mara
	if silt.offer.Public <= mara.offer.Public {
		first, second = mara, silt
	}
	answer := offerFrom(t, first.heard, second.nick)
	if !answer.Answer {
		t.Fatalf("%s sent %+v, want the one answer of this exchange", first.nick, answer)
	}
	second.server.Notice(first.nick, second.nick, answer.String())
	key := lastKey(t, first.sink, second.nick)
	second.sink.waitFor(t, "the same key on the side that waited", hasLine(exchanged(first.nick, key)))
	if _, err := second.session.Say(t.Context(), first.nick, "one key", ircconn.SayOptions{Key: &key}); err != nil {
		t.Fatal(err)
	}
	line := second.heard.next(t, "the next line from the side that waited", to(first.nick))
	if line.Command != "PRIVMSG" || opened(t, key, line.Text) != "one key" {
		t.Fatalf("%s put %+v on the wire, want no second answer", second.nick, line)
	}
	first.server.Say(second.nick, first.nick, line.Text)
	first.sink.waitFor(t, "the message under the one key", hasLine(said("one key")))
	if !first.session.Holds(second.nick, key) || !second.session.Holds(first.nick, key) {
		t.Fatal("the two sides hold different keys")
	}
}

func TestAKeyChosenWhileAnExchangeWaitsEndsTheExchange(t *testing.T) {
	const crossed = time.Second
	server, session, sink, heard := keyed(t, "silt", "zeph", crossed)
	for round, choose := range []func() (waiting bool, err error){
		func() (bool, error) { return true, session.SetKey("zeph", zephKey) },
		func() (bool, error) { return session.ClearKey("ZEPH"), nil },
	} {
		if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		offer := offerFrom(t, heard, "zeph")
		theirs, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		server.Notice("zeph", "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
		arrived := "their offer arrived in round " + strconv.Itoa(round)
		server.Notice("zeph", "silt", arrived)
		sink.waitFor(t, "the notice after their offer", hasLine(said(arrived)))
		if waiting, err := choose(); err != nil || !waiting {
			t.Fatalf("round %d: an exchange was waiting, got waiting %t, err %v", round, waiting, err)
		}
		answering, _, err := fish.Answer(offer.Public)
		if err != nil {
			t.Fatal(err)
		}
		answer := fish.Handshake{Public: answering.Public(), CBC: true, Answer: true}.String()
		server.Notice("zeph", "silt", answer)
		sink.waitFor(t, "the answer to an exchange that was given up, shown as the notice it is", hasLine(func(line ircconn.Line) bool {
			return line.Kind == domain.KindNotice && line.Text == answer && line.Key == nil
		}))
		pause(t, crossed+50*time.Millisecond)
	}
	if session.ClearKey("zeph") {
		t.Fatal("removing a key reported an exchange although none was waiting")
	}
	if _, err := session.Say(t.Context(), "zeph", "nothing was exchanged", ircconn.SayOptions{}); err != nil {
		t.Fatalf("a plain send after the key was removed: %v", err)
	}
	if line := heard.next(t, "the next line to zeph", to("zeph")); line.Command != "PRIVMSG" || line.Text != "nothing was exchanged" {
		t.Fatalf("the wire carried %+v, want no answer to an offer of an exchange that was given up", line)
	}
	for _, line := range sink.settled(t, session) {
		if line.Key != nil {
			t.Fatalf("an exchange that was given up ended in a key: %+v", line)
		}
	}
}

func TestAdoptedKeysKeepWhatThisSessionExchanged(t *testing.T) {
	began := func(secret string) domain.CipherKey {
		return domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}
	}
	chosen := domain.CipherKey{Secret: "chosen by hand", Mode: domain.CipherECB}
	server := startNetwork(t, simnet.Options{})
	for _, nick := range []string{"zeph", "mara", "odo", "lux"} {
		server.Hold(nick)
	}
	keys := map[string]domain.CipherKey{"zeph": began("zeph before"), "mara": began("mara before"), "odo": began("odo before"), "#vault": vaultKey}
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Keys: keys})
	sink.waitFor(t, "ready", lastNick("silt"))
	heard := tap(server)
	fresh := make(map[string]domain.CipherKey)
	for _, nick := range []string{"zeph", "mara", "lux"} {
		theirs, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		server.Notice(nick, "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
		secret, agreed, err := theirs.Secret(offerFrom(t, heard, nick).Public)
		if err != nil || !agreed {
			t.Fatalf("the exchange with %s: agreed %t, err %v", nick, agreed, err)
		}
		fresh[nick] = domain.CipherKey{Secret: secret, Mode: domain.CipherCBC, Exchanged: true}
		sink.waitFor(t, "the key exchanged with "+nick, hasLine(exchanged(nick, fresh[nick])))
	}
	if err := session.SetKey("pix", chosen); err != nil {
		t.Fatal(err)
	}
	session.AdoptKeys(map[string]domain.CipherKey{"ZEPH": began("zeph before"), "mara": chosen, "#vault": chosen})
	for _, check := range []struct {
		target string
		key    domain.CipherKey
		held   bool
		why    string
	}{
		{"zeph", fresh["zeph"], true, "a key exchanged here beats the older exchanged key that was adopted"},
		{"lux", fresh["lux"], true, "a key exchanged here stays when nothing was adopted for the nick"},
		{"mara", chosen, true, "a key chosen by hand beats a key exchanged here"},
		{"mara", fresh["mara"], false, "a key chosen by hand beats a key exchanged here"},
		{"odo", began("odo before"), false, "a key this session started with goes when it was not adopted"},
		{"#vault", chosen, true, "an adopted key replaces the one this session started with"},
		{"pix", chosen, false, "a key chosen by hand goes when it was not adopted"},
	} {
		if held := session.Holds(check.target, check.key); held != check.held {
			t.Errorf("%s: %s held = %t", check.why, check.target, held)
		}
	}
}

func TestAKeyExchangeWithoutAnAnswerEndsAndSaysSo(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Hold("zeph")
	server.Hold("mara")
	timing := fastTiming
	timing.ExchangeWait = 40 * time.Millisecond
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "ready", lastNick("silt"))
	heard := tap(server)
	if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	offer := offerFrom(t, heard, "zeph")
	sink.waitFor(t, "a line that zeph did not answer", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && strings.Contains(line.Text, "did not answer")
	}))
	theirs, _, err := fish.Answer(offer.Public)
	if err != nil {
		t.Fatal(err)
	}
	late := fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String()
	server.Notice("zeph", "silt", late)
	sink.waitFor(t, "the late answer, shown as the notice it is", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Text == late && line.Key == nil
	}))
}

func TestAKeyExchangeDoesNotOutliveItsConnection(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("zeph")
	heard := tap(server)
	if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	offer := offerFrom(t, heard, "zeph")
	server.DropConnections()
	sink.waitFor(t, "the join after the reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool { return selfJoins(lines, "#chat") == 2 })
	theirs, _, err := fish.Answer(offer.Public)
	if err != nil {
		t.Fatal(err)
	}
	stale := fish.Handshake{Public: theirs.Public(), CBC: true, Answer: true}.String()
	server.Notice("zeph", "silt", stale)
	sink.waitFor(t, "the answer to an offer from the lost connection, shown as the notice it is", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Text == stale
	}))
}

func TestKeyExchangesFromManyStrangersAreAnsweredOnlyAFewAtATime(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	heard := tap(server)
	strangers := []string{"ann", "bo", "cy", "di", "ed", "flo"}
	for _, nick := range strangers {
		server.Hold(nick)
		theirs, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		server.Notice(nick, "silt", fish.Handshake{Public: theirs.Public(), CBC: true}.String())
	}
	server.Say("zeph", "#chat", "after the flood")
	sink.waitFor(t, "the line after the flood", hasLine(said("after the flood")))
	if _, err := session.Say(t.Context(), "#chat", "marker", ircconn.SayOptions{}); err != nil {
		t.Fatal(err)
	}
	answers := 0
	for {
		line := heard.next(t, "the marker", func(simnet.Heard) bool { return true })
		if line.Target == "#chat" {
			break
		}
		answers++
	}
	if answers == 0 || answers > 3 {
		t.Fatalf("%d of %d strangers got an answer at once, want at most 3", answers, len(strangers))
	}
}
