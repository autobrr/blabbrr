package ircconn_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// Servers with labeled-response label the answer. The others get a PING
// after the command and answer up to its PONG.
var answering = []struct {
	name    string
	kind    network
	options simnet.Options
}{
	{"labeled", modern, simnet.Options{LabelAll: true}},
	{"fenced", echoOnly, simnet.Options{}},
}

type replies struct {
	mu  guard.Mutex
	got []ircconn.Answer
}

func (r *replies) take(message ircconn.Answer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, message)
}

func (r *replies) all() []ircconn.Answer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

func (r *replies) commands() []string {
	var commands []string
	for _, message := range r.all() {
		commands = append(commands, message.Command)
	}
	return commands
}

// pass sends a line for a downstream client and waits for the whole answer.
// The wait must end well before the session gives up on it.
func pass(t *testing.T, session *ircconn.Session, line string) *replies {
	t.Helper()
	got := &replies{}
	done, err := session.Passthrough(t.Context(), line, got.take)
	if err != nil {
		t.Fatalf("passthrough %q: %v", line, err)
	}
	select {
	case <-done:
	case <-time.After(3 * fastTiming.AnswerWait):
		t.Fatalf("the answer to %q never finished, got %v", line, got.commands())
	}
	return got
}

func chatLines(sink *recorder, match func(ircconn.Line) bool) []ircconn.Line {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(sink.lines), func(line ircconn.Line) bool { return !match(line) })
}

func TestADownstreamWhoisGetsItsOwnAnswerWhileBlabbrrAsksAboutSomeoneElse(t *testing.T) {
	for _, each := range answering {
		t.Run(each.name, func(t *testing.T) {
			server, session, _ := chatting(t, each.kind, each.options, time.Minute)
			server.Join("bitowl", "#chat")
			server.SignIn("bitowl", "owlacct")
			own := make(chan ircconn.Whois, 1)
			go func() {
				found, err := session.Whois(t.Context(), "zeph")
				if err != nil {
					t.Error(err)
				}
				select {
				case own <- found:
				case <-t.Context().Done():
				}
			}()
			got := pass(t, session, "WHOIS bitowl")
			commands := got.commands()
			if !slices.Contains(commands, "311") || !slices.Contains(commands, "330") || commands[len(commands)-1] != "318" {
				t.Fatalf("the downstream whois got %v, want the whole answer ending in 318", commands)
			}
			for _, message := range got.all() {
				_, labeled := message.Tags["label"]
				_, batched := message.Tags["batch"]
				if !strings.EqualFold(message.Params[1], "bitowl") || labeled || batched {
					t.Fatalf("the downstream whois got %q with tags %v, want only bitowl's answer without upstream tags", message.Params, message.Tags)
				}
			}
			if found := <-own; found.Nick != "zeph" || facts(found)["311"] == "" {
				t.Fatalf("blabbrr's own whois got %+v, want zeph's answer", found)
			}
		})
	}
}

func TestADownstreamAnswerStaysOutOfTheChat(t *testing.T) {
	for _, each := range answering {
		t.Run(each.name, func(t *testing.T) {
			_, session, sink := chatting(t, each.kind, each.options, time.Minute)
			who := pass(t, session, "WHO #chat")
			if commands := who.commands(); !slices.Contains(commands, "352") || commands[len(commands)-1] != "315" {
				t.Fatalf("WHO got %v, want the members and the end of the list", commands)
			}
			missing := pass(t, session, "MODE #nowhere")
			if commands := missing.commands(); !slices.Equal(commands, []string{"403"}) {
				t.Fatalf("MODE of a missing channel got %v, want the refusal", commands)
			}
			unknown := pass(t, session, "FROB something")
			if commands := unknown.commands(); !slices.Equal(commands, []string{"421"}) || unknown.all()[0].Params[1] != "FROB" {
				t.Fatalf("an unknown command got %v, want the server's refusal", unknown.all())
			}
			shown := chatLines(sink, func(line ircconn.Line) bool {
				return line.Quiet || line.Kind == domain.KindError
			})
			if len(shown) != 0 {
				t.Fatalf("answers to a downstream client reached the chat: %+v", shown)
			}
		})
	}
}

func TestADownstreamTopicChangeReachesTheChatAndOnlyThePingComesBack(t *testing.T) {
	for _, each := range answering {
		t.Run(each.name, func(t *testing.T) {
			_, session, sink := chatting(t, each.kind, each.options, time.Minute)
			if got := pass(t, session, "TOPIC #chat :fresh paint"); len(got.all()) != 0 {
				t.Fatalf("a topic change answered the client with %v, want the change to reach everyone as a topic line", got.commands())
			}
			sink.waitFor(t, "the new topic in the chat", hasLine(func(line ircconn.Line) bool {
				return line.Kind == domain.KindTopic && line.Target == "#chat" && line.Text == "fresh paint" && line.Self
			}))
			pong := pass(t, session, "PING :token-1")
			if got := pong.all(); len(got) != 1 || got[0].Command != "PONG" || got[0].Params[len(got[0].Params)-1] != "token-1" {
				t.Fatalf("PING got %v, want its own PONG", got)
			}
		})
	}
}

func TestChannelModesAreKnownFromAModeQueryAndFollowChanges(t *testing.T) {
	for _, each := range answering {
		t.Run(each.name, func(t *testing.T) {
			each.options.Channels = []simnet.ChannelOptions{{Name: "#chat", TopicLocked: true}}
			server, session, _ := chatting(t, each.kind, each.options, time.Minute)
			if _, _, known := session.ChannelModes("#chat"); known {
				t.Fatal("the modes of #chat are known before anyone asked")
			}
			if got := pass(t, session, "MODE #chat"); !slices.Contains(got.commands(), "324") {
				t.Fatalf("MODE #chat got %v, want the modes", got.commands())
			}
			if modes, params, known := session.ChannelModes("#chat"); !known || modes != "+t" || len(params) != 0 {
				t.Fatalf("modes = %q %q (%v), want +t", modes, params, known)
			}
			server.Mode("ChanServ", "#chat", "+o", "silt")
			pass(t, session, "MODE #chat +sk sekrit")
			if modes, params, _ := session.ChannelModes("#chat"); modes != "+kst" || !slices.Equal(params, []string{"sekrit"}) {
				t.Fatalf("after +sk the modes are %q %q, want +kst sekrit", modes, params)
			}
		})
	}
}

func TestPassthroughKeepsSessionCommandsAwayFromTheNetwork(t *testing.T) {
	_, session, sink := chatting(t, modern, simnet.Options{LabelAll: true}, time.Minute)
	for line, want := range map[string]error{
		"QUIT :bye":          ircconn.ErrLocalCommand,
		"CAP LS 302":         ircconn.ErrLocalCommand,
		"PASS hunter2":       ircconn.ErrLocalCommand,
		"AUTHENTICATE PLAIN": ircconn.ErrLocalCommand,
		"USER a 0 * :b":      ircconn.ErrLocalCommand,
		"PONG :x":            ircconn.ErrLocalCommand,
		"PRIVMSG #chat :hi":  ircconn.ErrConversation,
		"NOTICE #chat :hi":   ircconn.ErrConversation,
		"OPER admin secret":  ircconn.ErrOperatorPrompt,
		"":                   ircconn.ErrEmpty,
		"WHO #chat\r\nQUIT":  ircconn.ErrEmpty,
	} {
		if _, err := session.Passthrough(t.Context(), line, func(ircconn.Answer) {}); !errors.Is(err, want) {
			t.Errorf("passthrough %q said %v, want %v", line, err, want)
		}
	}
	pass(t, session, "PING :still-here")
	if statuses := sink.statuses; statuses[len(statuses)-1].Phase != domain.PhaseReady {
		t.Fatalf("the session left ready after the refused commands: %+v", statuses[len(statuses)-1])
	}

	offline := ircconn.Start(t.Context(), ircconn.Config{Address: "127.0.0.1:1", Nick: "silt", Timing: fastTiming}, newRecorder())
	t.Cleanup(offline.Stop)
	if _, err := offline.Passthrough(t.Context(), "WHO #chat", func(ircconn.Answer) {}); !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("passthrough without a connection said %v, want ErrOffline", err)
	}
}

func TestALineKeepsTheSendersPrefixAccountCommandAndReplyTag(t *testing.T) {
	server, _, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.SignIn("zeph", "zephacct")
	server.SayTagged("zeph", "#chat", "agreed", map[string]string{"+draft/reply": "abc123"})
	server.Notice("zeph", "#chat", "psst")
	said := func(text string) ircconn.Line {
		var found ircconn.Line
		sink.waitFor(t, text, hasLine(func(line ircconn.Line) bool {
			found = line
			return line.Text == text
		}))
		return found
	}
	message := said("agreed")
	if message.User != "zeph@zeph.sim" || message.Account != "zephacct" || message.Command != "PRIVMSG" || message.ReplyTo != "abc123" || message.MsgID == "" {
		t.Fatalf("message = %+v, want zeph's user@host, account, PRIVMSG, the reply tag and a msgid", message)
	}
	if notice := said("psst"); notice.Command != "NOTICE" || notice.Account != "zephacct" || notice.User != "zeph@zeph.sim" {
		t.Fatalf("notice = %+v, want NOTICE from zeph's account", notice)
	}
}

func TestTheSessionNegotiatesPresenceCapabilitiesAndKeepsTheServerTokens(t *testing.T) {
	var joins atomic.Int32
	server, session, sink := chatting(t, modern, simnet.Options{LabelAll: true, Received: func(line string) {
		if strings.HasPrefix(line, "JOIN #chat") {
			joins.Add(1)
		}
	}}, time.Minute)
	caps := session.Capabilities()
	for _, name := range []string{"account-tag", "away-notify", "invite-notify", "setname"} {
		if !slices.Contains(caps, name) {
			t.Errorf("capabilities %v lack %s", caps, name)
		}
	}
	tokens := session.ISupport()
	if len(tokens) == 0 || tokens[0] != "CASEMAPPING=rfc1459" || !slices.Contains(tokens, "NETWORK=Simnet") || !slices.Contains(tokens, "WHOX") {
		t.Fatalf("ISUPPORT = %q, want every token the server sent", tokens)
	}

	server.Join("bitowl", "#chat")
	server.Invite("zeph", "bitowl", "#chat")
	server.AwayNotify("zeph", "brb")
	pass(t, session, "PING :after")
	if got := joins.Load(); got != 1 {
		t.Fatalf("sent JOIN #chat %d times, want once: an invite for someone else is no reason to join", got)
	}
	if heard := chatLines(sink, func(line ircconn.Line) bool { return line.Nick == "zeph" }); len(heard) != 0 {
		t.Fatalf("an away or invite notification reached the chat: %+v", heard)
	}
}

// finished waits for the end of a downstream answer.
func finished(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * fastTiming.AnswerWait):
		t.Fatalf("the answer to %s never finished", what)
	}
}

func TestOnlyUnlabeledRawCommandsWaitForTheAnswerBeforeThem(t *testing.T) {
	for _, each := range answering {
		t.Run(each.name, func(t *testing.T) {
			labeled := each.options.LabelAll
			held, release := make(chan struct{}), make(chan struct{})
			var hold sync.Once
			var mu guard.Mutex
			var order []string
			// The server stops reading at the first fence, or at the first
			// LIST when answers carry labels, so the first answer cannot end.
			each.options.Received = func(line string) {
				mark := ""
				switch {
				case strings.HasSuffix(line, "LIST"):
					mark = "LIST"
				case strings.HasPrefix(line, "PING blabbrr-"):
					mark = "PING"
				default:
					return
				}
				mu.Lock()
				order = append(order, mark)
				mu.Unlock()
				if mark == "PING" || labeled {
					hold.Do(func() {
						close(held)
						select {
						case <-release:
						case <-time.After(5 * time.Second):
						}
					})
				}
			}
			_, session, _ := chatting(t, each.kind, each.options, time.Minute)
			first, second := &replies{}, &replies{}
			firstDone, err := session.Passthrough(t.Context(), "LIST", first.take)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-held:
			case <-time.After(2 * time.Second):
				t.Fatal("the first LIST never reached the server")
			}
			sent := make(chan (<-chan struct{}), 1)
			go func() {
				done, err := session.Passthrough(t.Context(), "LIST", second.take)
				if err != nil {
					t.Error(err)
				}
				select {
				case sent <- done:
				case <-t.Context().Done():
				}
			}()
			var secondDone <-chan struct{}
			select {
			case secondDone = <-sent:
				if !labeled {
					close(release)
					t.Fatal("a second unlabeled LIST went out before the answer to the first ended")
				}
			case <-time.After(150 * time.Millisecond):
				if labeled {
					close(release)
					t.Fatal("a labeled LIST waited for the answer to the one before it")
				}
			}
			close(release)
			if secondDone == nil {
				select {
				case secondDone = <-sent:
				case <-time.After(2 * time.Second):
					t.Fatal("the second LIST never went out")
				}
			}
			if secondDone == nil {
				t.FailNow()
			}
			finished(t, firstDone, "the first LIST")
			finished(t, secondDone, "the second LIST")
			for name, got := range map[string]*replies{"first": first, "second": second} {
				commands := got.commands()
				if len(commands) < 2 || commands[0] != "321" || commands[len(commands)-1] != "323" || slices.Index(commands, "323") != len(commands)-1 {
					t.Errorf("the %s LIST got %v, want one whole list", name, commands)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if want := []string{"LIST", "PING", "LIST", "PING"}; !labeled && !slices.Equal(order, want) {
				t.Fatalf("the server heard %v, want %v", order, want)
			}
		})
	}
}

func TestAWhoxAnswerWithoutTheChannelReachesTheClientByItsToken(t *testing.T) {
	for _, each := range answering {
		t.Run(each.name, func(t *testing.T) {
			_, session, _ := chatting(t, each.kind, each.options, time.Minute)
			got := pass(t, session, "WHO #chat %tn,42")
			var members []string
			for _, message := range got.all() {
				if message.Command != "354" {
					continue
				}
				if len(message.Params) != 3 || message.Params[1] != "42" {
					t.Fatalf("WHOX reply %q, want the token and a nick", message.Params)
				}
				members = append(members, message.Params[2])
			}
			slices.Sort(members)
			if commands := got.commands(); !slices.Equal(members, []string{"silt", "zeph"}) || commands[len(commands)-1] != "315" {
				t.Fatalf("WHOX got %v with members %v, want both members by token and the end of the list", commands, members)
			}
		})
	}
}
