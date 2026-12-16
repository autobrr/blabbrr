package ircconn_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/fish"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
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
	waitTopic(t, sink, "#vault", "the topic the channel already had, read with the key", func(topic domain.Topic) bool { return topic.Text == "the plan" })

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
	sink.waitFor(t, "a sealed line to the operators of the channel", hasLine(said("ops only")))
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
	waitTopic(t, sink, "#vault", "the sealed topic, unread", func(topic domain.Topic) bool { return strings.HasPrefix(topic.Text, "+OK ") })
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
	if topic, reread := session.OpenTopic("#vault"); reread {
		t.Fatalf("the topic was read a second time: %+v", topic)
	}
	if err := session.SetKey("#vault", domain.CipherKey{Secret: strings.Repeat("k", fish.MaxKey+1), Mode: domain.CipherECB}); !errors.Is(err, fish.ErrKey) {
		t.Fatalf("a key too long for ECB was saved: %v", err)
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

func TestAKeyExchangeIsOfferedAgainWhenTheTwoSidesWouldDeriveDifferentKeys(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("zeph")
	heard := tap(server)
	if err := session.ExchangeKey(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	first := offerFrom(t, heard, "zeph")
	var odd *fish.Exchange
	for range 20000 {
		drawn, err := fish.NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		if _, agreed, err := drawn.Secret(first.Public); err != nil {
			t.Fatal(err)
		} else if !agreed {
			odd = drawn
			break
		}
	}
	if odd == nil {
		t.Fatal("no answer in 20000 draws leaves the two sides with different keys")
	}
	server.Notice("zeph", "silt", fish.Handshake{Public: odd.Public(), CBC: true, Answer: true}.String())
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
