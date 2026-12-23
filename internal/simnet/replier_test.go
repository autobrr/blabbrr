package simnet

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type reply struct {
	after              time.Duration
	nick, target, text string
}

type writer struct {
	server *Server
	client *client
	hear   func(text string)
}

func (w writer) rename(nick string) {
	w.server.mu.Lock()
	defer w.server.mu.Unlock()
	w.client.nick = nick
}

func (w writer) disconnect() {
	w.server.mu.Lock()
	defer w.server.mu.Unlock()
	delete(w.server.clients, w.client)
}

func hearReplies(t *testing.T, target string, act func(you writer)) []reply {
	t.Helper()
	var said []reply
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		started := time.Now()
		heard := make(chan reply, 16)
		you := &client{nick: "silt"}
		server := &Server{clients: map[*client]struct{}{you: {}}}
		answering := &replier{corpus: NewCorpus(uint64(len(target))), nickOf: server.nickOf, say: func(nick, target, text string) {
			select {
			case heard <- reply{time.Since(started), nick, target, text}:
			case <-ctx.Done():
			}
		}}
		act(writer{server, you, func(text string) {
			nick, _ := server.nickOf(you)
			answering.hear(ctx, Heard{From: nick, Command: "PRIVMSG", Target: target, Text: text, by: you})
		}})
		<-time.After(time.Minute)
		synctest.Wait()
		close(heard)
		for one := range heard {
			said = append(said, one)
		}
	})
	return said
}

func TestDemoMentionsYouAgainAfterTheQuickAnswer(t *testing.T) {
	for _, text := range []string{"hello from my phone", "ZEPH: are you around?"} {
		said := hearReplies(t, LoungeChannel, func(you writer) { you.hear(text) })
		if len(said) != 2 {
			t.Fatalf("%q gets %v, want a quick answer and one more mention", text, said)
		}
		first, second := said[0], said[1]
		if first.after < 900*time.Millisecond || first.after > 2700*time.Millisecond {
			t.Errorf("%q is answered after %s, want 0.9 to 2.7 seconds", text, first.after)
		}
		if second.after < 15*time.Second || second.after > 25*time.Second {
			t.Errorf("%q is mentioned again after %s, want 15 to 25 seconds", text, second.after)
		}
		if first.nick == second.nick {
			t.Errorf("%s answers %q twice", first.nick, text)
		}
		if strings.HasPrefix(text, "ZEPH") && first.nick != "zeph" {
			t.Errorf("%s answers %q", first.nick, text)
		}
		for _, one := range said {
			if one.target != LoungeChannel || !strings.HasPrefix(one.text, "silt: ") {
				t.Errorf("%s says %q in %s, want your nick in %s", one.nick, one.text, one.target, LoungeChannel)
			}
		}
	}
}

func TestDemoMentionsYouAgainOnceABurst(t *testing.T) {
	const gap = 10 * time.Second
	said := hearReplies(t, HelpChannel, func(you writer) {
		for index, nick := range []string{"silt_0", "silt", "Silt", "silt"} {
			if index > 0 {
				<-time.After(gap)
			}
			you.rename(nick)
			you.hear("one more thing")
		}
	})
	last := said[len(said)-1]
	if since := last.after - 3*gap; len(said) != 5 || since < 15*time.Second || since > 25*time.Second {
		t.Fatalf("four messages in a row get %v, want four answers and one more mention 15 to 25 seconds after the last message", said)
	}
}

func TestDemoMentionsYouAgainUnderYourNewNick(t *testing.T) {
	said := hearReplies(t, LoungeChannel, func(you writer) {
		you.rename("silt_0")
		you.hear("hello")
		<-time.After(5 * time.Second)
		you.rename("silt")
	})
	if len(said) != 2 || !strings.HasPrefix(said[0].text, "silt_0: ") || !strings.HasPrefix(said[1].text, "silt: ") {
		t.Fatalf("got %v, want an answer to silt_0 and one more mention of silt", said)
	}
}

func TestDemoStaysQuietAfterYouDisconnect(t *testing.T) {
	said := hearReplies(t, LoungeChannel, func(you writer) {
		you.hear("bye")
		<-time.After(5 * time.Second)
		you.disconnect()
	})
	if len(said) != 1 {
		t.Fatalf("got %v, want only the quick answer", said)
	}
}

func TestDemoAnswersAPrivateMessageOnce(t *testing.T) {
	said := hearReplies(t, "zeph", func(you writer) { you.hear("hi") })
	if len(said) != 1 || said[0].nick != "zeph" || said[0].target != "silt" {
		t.Fatalf("a private message to zeph gets %v, want one answer from zeph", said)
	}
}

func TestDemoSecondMentionsComeFromOnePersonEach(t *testing.T) {
	corpus, speakers := NewCorpus(42), make(map[string]string)
	for round := range 40 * len(seconds) {
		first := regulars[round%len(regulars)]
		nick, text := corpus.Second(first)
		if by, known := speakers[text]; nick == first || known && by != nick {
			t.Fatalf("%s says %q after %s, which is a line of %s", nick, text, first, by)
		}
		speakers[text] = nick
	}
	if len(speakers) != len(seconds) {
		t.Fatalf("got %d lines, want all %d", len(speakers), len(seconds))
	}
	for _, line := range seconds {
		if slices.Contains(answers, line) || slices.Contains(asides, line) {
			t.Errorf("%q is said twice in the script", line)
		}
	}
}
