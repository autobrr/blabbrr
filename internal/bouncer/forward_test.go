package bouncer

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestServerCommandsFollowTheConversationAndLeaveOnlyTheReply(t *testing.T) {
	ctx := t.Context()
	type wire struct {
		network, line string
	}
	lines := make(chan wire, 32)
	observe := func(network string) func(string) {
		return func(line string) {
			switch verb, _, _ := strings.Cut(line, " "); verb {
			case "MOTD", "XTEST", "REHASH", "ISON", "VERSION", "WHO":
				if strings.Contains(line, "%") {
					return
				}
				select {
				case lines <- wire{network, line}:
				case <-ctx.Done():
				}
			}
		}
	}
	started := startChatOn(t, simnet.Options{Motd: []string{"Hello from the first network."}, Received: observe("first")})
	other, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{Motd: []string{"Hello from the second network."}, Received: observe("second")})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	status, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "other", Address: other.Addr(), Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	started.waitFor(t, "second connection", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == status.ID && changed.Status.Phase == domain.PhaseReady
	})
	rooms, err := started.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var server domain.BufferID
	for _, room := range rooms {
		if room.Network == status.ID && room.Kind == domain.BufferServer {
			server = room.ID
		}
	}
	dm := started.command(t, started.lounge, "/query moss").Opened
	for _, tc := range []struct {
		room, reply                  domain.BufferID
		network, input, line, answer string
		kind                         domain.MessageKind
	}{
		{started.lounge, started.status, "first", "/mOtD irc.example", "MOTD irc.example", "Hello from the first network.", domain.KindNotice},
		{server, server, "second", "/motd", "MOTD", "Hello from the second network.", domain.KindNotice},
		{dm, started.status, "first", "/xTest  tArGet  :do  not show  ", "XTEST  tArGet  :do  not show  ", "XTEST: Unknown command", domain.KindError},
		{started.lounge, started.status, "first", "/rehash", "REHASH", "Permission denied", domain.KindError},
		{server, server, "second", "/ison", "ISON", "ISON: Not enough parameters", domain.KindError},
		{server, server, "second", "/raw VERSION", "VERSION", "Simnet-1.0", domain.KindNotice},
		{dm, started.status, "first", "/quote ISON reader", "ISON reader", "reader", domain.KindNotice},
		{started.lounge, started.status, "first", "/who #lounge", "WHO #lounge", "reader.sim", domain.KindNotice},
	} {
		sent := started.command(t, tc.room, tc.input)
		if len(sent.Messages) > 0 || sent.Opened != 0 || (tc.room != tc.reply) != strings.Contains(sent.Note, "server buffer") {
			t.Fatalf("%q gave %+v", tc.input, sent)
		}
		select {
		case received := <-lines:
			if received != (wire{tc.network, tc.line}) {
				t.Fatalf("%q received as %+v", tc.input, received)
			}
		case <-time.After(waitLimit):
			t.Fatalf("no line for %q", tc.input)
		}
		started.waitFor(t, "server reply "+tc.answer, func(event domain.Event) bool {
			added, ok := event.(domain.MessageAppended)
			if !ok {
				return false
			}
			msg := added.Message
			if msg.Buffer != tc.reply || msg.Kind != tc.kind || msg.Highlight || msg.Self || !strings.Contains(msg.Text, tc.answer) {
				t.Fatalf("unexpected reply to %q: %+v", tc.input, msg)
			}
			return true
		})
	}
	for _, room := range []domain.BufferID{started.lounge, dm, started.status, server} {
		page, err := started.reader.Page(ctx, room, history.Latest(), 50)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(page.Messages, func(m domain.Message) bool {
			return strings.Contains(m.Text, "do  not show") || strings.Contains(m.Text, "irc.example") || m.Self && m.Kind.Conversational()
		}) {
			t.Errorf("command input in history of room %d", room)
		}
	}
	for _, tc := range []struct {
		input, text string
		kind        domain.MessageKind
	}{
		{"hello", "hello", domain.KindMessage},
		{"//motd irc.example", "/motd irc.example", domain.KindMessage},
		{"/me waves", "waves", domain.KindAction},
	} {
		sent := started.command(t, started.lounge, tc.input)
		if len(sent.Messages) != 1 || sent.Messages[0].Buffer != started.lounge || sent.Messages[0].Text != tc.text || sent.Messages[0].Kind != tc.kind || !sent.Messages[0].Self {
			t.Errorf("%q did not stay in chat: %+v", tc.input, sent)
		}
	}
}

func TestMultilineChatCommandsKeepEachLineWithItsRecipient(t *testing.T) {
	started := startChat(t)
	started.server.Hold("zeph")
	heard := make(chan simnet.Heard, 2)
	started.server.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		case <-t.Context().Done():
		}
	})
	for _, tc := range []struct {
		prefix, verb, target string
		kind                 domain.MessageKind
	}{
		{"/me", "PRIVMSG", "#lounge", domain.KindAction},
		{"/mSg  zeph", "PRIVMSG", "zeph", domain.KindMessage},
		{"/query \tzeph", "PRIVMSG", "zeph", domain.KindMessage},
		{"/NOTICE #lounge", "NOTICE", "#lounge", domain.KindNotice},
		{"/msg \u00a0 zeph", "PRIVMSG", "zeph", domain.KindMessage},
		{"/query \t\nzeph", "PRIVMSG", "zeph", domain.KindMessage},
		{"/notice \r\n#lounge", "NOTICE", "#lounge", domain.KindNotice},
		{"/msg \u0085\nzeph", "PRIVMSG", "zeph", domain.KindMessage},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			sent := started.command(t, started.lounge, tc.prefix+" waves\r\n/motd")
			room := started.bufferNamed(t, tc.target).ID
			if len(sent.Messages) != 2 || strings.HasPrefix(tc.prefix, "/query ") && sent.Opened != room {
				t.Fatalf("want two lines for %s, got %+v", tc.target, sent)
			}
			for i, text := range []string{"waves", "/motd"} {
				if msg := sent.Messages[i]; msg.Buffer != room || msg.Kind != tc.kind || !msg.Self || msg.Text != text {
					t.Errorf("line %d in chat: %+v", i, msg)
				}
				if tc.kind == domain.KindAction {
					text = "\x01ACTION " + text + "\x01"
				}
				select {
				case line := <-heard:
					if line.Command != tc.verb || line.Target != tc.target || line.Text != text {
						t.Errorf("line %d on IRC: %+v", i, line)
					}
				case <-time.After(waitLimit):
					t.Fatalf("IRC did not receive line %d", i)
				}
			}
		})
	}
}

func TestInvalidCommandsNeverReachIRC(t *testing.T) {
	received := make(chan string, 64)
	started := startChatOn(t, simnet.Options{Received: func(line string) {
		if strings.Contains(line, "fixture-value") || strings.HasPrefix(line, "VERSION") {
			select {
			case received <- line:
			case <-t.Context().Done():
			}
		}
	}})
	for i, line := range []string{
		"/", "/ fixture-value", "/@tag fixture-value", "/:source fixture-value", "/motd\tfixture-value", "/motd fixture-value\n",
		"/motd fixture-value\r\nquit", "/motd fixture-value\x00", "/raw MOTD fixture-value\x00",
		"/quote MOTD fixture-value\r", "/raw MOTD fixture-value\n", "/me fixture-value\x00",
		"/msg ze\nph fixture-value", "/query zeph\n fixture-value", "/notice #lou\r\nnge fixture-value",
		"/msg #lounge fixture-value\x00\nsecond", "/msg \u00a0 ze\nph fixture-value",
		"/MoTD fixture-value " + strings.Repeat("ø", 250),
		"/oPeR fixture-value", "/OPER account fixture-value", "/msg fixture-value", "/NiCk fixture-value two",
		"/raw OPER account fixture-value", "/QuOtE   oPeR account :fixture-value",
		"/quote @label=example :reader Oper account fixture-value", "/raw :reader    OPER account fixture-value",
		"/raw \tOPER\taccount fixture-value", "  /oper account fixture-value",
		"\t/oper\taccount fixture-value", "  /quote OPER account fixture-value",
		"\u00a0/raw @label=foo :reader oper account fixture-value",
	} {
		sent, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: line, ClientTag: "invalid-" + strconv.Itoa(i)})
		if !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "fixture-value") || len(sent.Messages) != 0 {
			t.Errorf("case %d: unexpected result or input exposed", i)
		}
	}
	started.command(t, started.status, "/version")
	select {
	case line := <-received:
		if line != "VERSION" {
			t.Fatal("an invalid command reached the server")
		}
	case <-time.After(waitLimit):
		t.Fatal("the following command did not arrive")
	}
}
