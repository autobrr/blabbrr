package bouncer

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func repliesTo(t *testing.T, b *Bouncer, heard <-chan simnet.Heard, message domain.Message, want string) {
	t.Helper()
	tag := "reply-" + strconv.FormatInt(int64(message.ID), 10)
	if _, err := b.Send(t.Context(), SendRequest{Buffer: message.Buffer, Text: "yes", ClientTag: tag, ReplyTo: message.ID, Quote: QuoteNever}); err != nil {
		t.Fatalf("answer %q: %v", message.Text, err)
	}
	select {
	case got := <-heard:
		if got.Target != want {
			t.Errorf("the answer to %q went to %q, want %q", message.Text, got.Target, want)
		}
	case <-time.After(sojuWaits):
		t.Fatalf("the answer to %q never went out", message.Text)
	}
}

func hears(t *testing.T, server *simnet.Server) <-chan simnet.Heard {
	heard := make(chan simnet.Heard, 32)
	server.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		case <-t.Context().Done():
		}
	})
	return heard
}

func saidBy(messages []domain.Message, nick, text string) domain.Message {
	at := slices.IndexFunc(messages, func(m domain.Message) bool { return m.Nick == nick && m.Text == text })
	if at < 0 {
		return domain.Message{}
	}
	return messages[at]
}

func TestMissedMessagesToTheOpsArriveOnceForTheOps(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "@#lounge", "ok")
		s.server.Say("zeph", "#lounge", "ok")
		s.server.Notice("wren", "@#lounge", "just the ops")
		s.server.Say("wren", "#lounge", "\x02everyone\x02")
		live := []string{"@#lounge: ok", "ok", "@#lounge: just the ops", "everyone"}
		s.reads(t, "#lounge", live...)
		s.stop()
		s.server.Say("zeph", "@#lounge", "\x01ACTION \x02hides\x02\x01")
		s.server.Say("zeph", "#lounge", "in public")
		s.start(t)
		s.catchesUp(t)
		missed := "@#lounge: hides"
		if archive.TextLogs {
			missed = "hides"
		}
		s.reads(t, "#lounge", append(live, missed, "in public")...)
		heard := hears(t, s.server)
		room := s.room(t, "#lounge")
		repliesTo(t, s.b, heard, room[0], "@#lounge")
		repliesTo(t, s.b, heard, room[1], "#lounge")
		if !archive.TextLogs {
			repliesTo(t, s.b, heard, saidBy(room, "zeph", missed), "@#lounge")
		}
	})
}

func TestARepeatedMessageToTheOpsShowsOnce(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		var sink networkSink
		s.do(t, func(c *catchUp) {
			sink = networkSink{bouncer: s.b, ctx: t.Context(), id: s.id, generation: s.b.networks[s.id].generation, catchUp: c}
		})
		at := time.Now().Add(time.Second).Truncate(time.Second)
		ranked := ircconn.Line{Kind: domain.KindMessage, Target: "#lounge", Aside: "@#lounge", Text: "@#lounge: ok", Nick: "zeph", User: "zeph@host", Time: at}
		public := ircconn.Line{Kind: domain.KindMessage, Target: "#lounge", Text: "ok", Nick: "zeph", User: "zeph@host", Time: at}
		sink.Line(ranked)
		s.reads(t, "#lounge", "@#lounge: ok")
		if archive.TextLogs {
			again := public
			again.User, again.Repeated = "", true
			sink.Line(again)
			sink.Line(again)
		} else {
			ranked.Repeated, public.Repeated = true, true
			sink.Line(ranked)
			sink.Line(public)
		}
		s.reads(t, "#lounge", "@#lounge: ok", "ok")
	})
}

func TestARawMessageToTheOpsStaysHiddenAfterAnAbsence(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		heard := hears(t, s.server)
		if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, "#lounge").ID, Text: "/quote PRIVMSG @#lounge :raw words", ClientTag: "raw"}); err != nil {
			t.Fatal(err)
		}
		<-heard
		s.server.Say("zeph", "#lounge", "one")
		s.reads(t, "#lounge", "one")
		s.stop()
		s.server.Say("zeph", "#lounge", "two")
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "one", "two")
	})
}

func TestRealSojuKeepsMessagesToTheOpsWithTheOps(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			t.Run(version+" "+store, func(t *testing.T) {
				t.Parallel()
				server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
				if err != nil {
					t.Fatal(err)
				}
				for _, nick := range []string{"zeph", "zephyr", "elm", "fern"} {
					server.Join(nick, "#lounge")
				}
				soju := backlogtest.StartSoju(t, version, store, server.Addr(), backlogtest.SojuTalk{})
				wire := listenBetween(t, soju.Address)
				talk := &liveTalk{server: server, follower: follow(t, soju.Address)}
				talk.sayEverywhere("before blabbrr")
				if !rest(t.Context(), sojuCalms) {
					t.Fatal("the test ended")
				}
				server.Say("elm", "@#lounge", "old secret")
				server.Say("elm", "#lounge", "old public")
				rest(t.Context(), 1100*time.Millisecond)
				path := filepath.Join(t.TempDir(), "chat.db")
				reader := startReader(t, path)
				imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: wire.address, Username: "silt", Password: "disposable"}, []string{"sim"}, false)
				if err != nil {
					t.Fatal(err)
				}
				network := imported[0].ID
				reader.catchesUp(t, network)
				heard := hears(t, server)
				server.Say("elm", "@#lounge", "same")
				server.Say("elm", "#lounge", "same")
				waitForLine(t, reader.chat, network, "#lounge", "same")
				lounge, err := reader.chat.reader.BufferNamed(t.Context(), network, "#lounge")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := reader.chat.Send(t.Context(), SendRequest{Buffer: lounge.ID, Text: "/msg @#lounge just us", ClientTag: "own"}); err != nil {
					t.Fatal(err)
				}
				<-heard
				waitForLine(t, reader.chat, network, "#lounge", "@#lounge: just us")
				wire.drop(false)
				server.Say("fern", "@#lounge", "dropped secret")
				server.Say("fern", "#lounge", "dropped public")
				waitForLine(t, reader.chat, network, "#lounge", "dropped public")
				reader.catchesUp(t, network)
				reader.stop()
				server.Say("fern", "@#lounge", "away secret")
				server.Say("fern", "#lounge", "away public")
				rest(t.Context(), 1100*time.Millisecond)
				reader = startReader(t, path)
				reader.catchesUp(t, network)
				if _, err := reader.chat.BringOldMessages(t.Context(), network); err != nil {
					t.Fatal(err)
				}
				for !reader.done() {
					reader.news(t)
				}
				messages := slices.DeleteFunc(wholeRoom(t, reader.chat, lounge.ID), func(m domain.Message) bool { return !m.Kind.Conversational() })
				lost := "@#lounge: "
				if store == "fs" {
					lost = ""
				}
				want := []string{"before blabbrr", lost + "old secret", "old public", "@#lounge: same", "same", "@#lounge: just us", lost + "dropped secret", "dropped public", lost + "away secret", "away public"}
				if got := textsOf(messages); !slices.Equal(got, want) {
					t.Fatalf("the room reads %q, want %q", got, want)
				}
				var unknown []string
				if store == "fs" {
					unknown = []string{"before blabbrr", "old secret", "old public", "dropped secret", "dropped public", "away secret", "away public"}
				}
				if got := unknownAudiences(messages); !slices.Equal(got, unknown) {
					t.Errorf("the audience is unknown of %q, want %q", got, unknown)
				}
				for _, message := range messages {
					target := "#lounge"
					if strings.HasPrefix(message.Text, "@#lounge: ") {
						target = "@#lounge"
					}
					switch {
					case message.AudienceUnknown:
						refusesReplies(t, reader.chat, heard, message)
					case message.Text != "before blabbrr":
						repliesTo(t, reader.chat, heard, message, target)
					}
				}
			})
		}
	}
}
