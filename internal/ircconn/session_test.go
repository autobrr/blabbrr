package ircconn_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const waitLimit = 5 * time.Second

type recorder struct {
	mu       guard.Mutex
	lines    []ircconn.Line
	statuses []ircconn.Status
	rosters  []string
	changes  []domain.NickChange
	topics   []heardTopic
	people   []domain.PersonChange
	changed  chan struct{}
}

type heardTopic struct {
	target string
	topic  domain.Topic
}

func newRecorder() *recorder {
	return &recorder{changed: make(chan struct{}, 1)}
}

func (r *recorder) Line(line ircconn.Line) {
	r.mu.Lock()
	r.lines = append(r.lines, line)
	r.mu.Unlock()
	r.signal()
}

func (r *recorder) Status(status ircconn.Status) {
	r.mu.Lock()
	r.statuses = append(r.statuses, status)
	r.mu.Unlock()
	r.signal()
}

func (r *recorder) Members(channel string, change domain.NickChange) {
	r.mu.Lock()
	r.rosters = append(r.rosters, channel)
	r.changes = append(r.changes, change)
	r.mu.Unlock()
	r.signal()
}

func (r *recorder) Person(change domain.PersonChange) {
	r.mu.Lock()
	r.people = append(r.people, change)
	r.mu.Unlock()
	r.signal()
}

func (r *recorder) Topic(target string, topic domain.Topic) {
	r.mu.Lock()
	r.topics = append(r.topics, heardTopic{target: target, topic: topic})
	r.mu.Unlock()
	r.signal()
}

func (r *recorder) lastTopic(target string) (domain.Topic, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	var last domain.Topic
	for _, heard := range r.topics {
		if heard.target == target {
			last = heard.topic
			count++
		}
	}
	return last, count
}

func (r *recorder) rosterChanges(channel string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, changed := range r.rosters {
		if changed == channel {
			count++
		}
	}
	return count
}

func (r *recorder) signal() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

func (r *recorder) waitFor(t *testing.T, what string, satisfied func(lines []ircconn.Line, statuses []ircconn.Status) bool) {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		r.mu.Lock()
		ok := satisfied(slices.Clone(r.lines), slices.Clone(r.statuses))
		r.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-r.changed:
		case <-deadline.C:
			r.mu.Lock()
			defer r.mu.Unlock()
			t.Fatalf("timed out waiting for %s\nlines: %+v\nstatuses: %+v", what, r.lines, r.statuses)
		}
	}
}

func hasLine(match func(ircconn.Line) bool) func([]ircconn.Line, []ircconn.Status) bool {
	return func(lines []ircconn.Line, _ []ircconn.Status) bool { return slices.ContainsFunc(lines, match) }
}

func lastNick(nick string) func([]ircconn.Line, []ircconn.Status) bool {
	return func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return len(statuses) > 0 && statuses[len(statuses)-1].Nick == nick && statuses[len(statuses)-1].Phase == domain.PhaseReady
	}
}

var fastTiming = ircconn.Timing{
	Timeout:        2 * time.Second,
	KeepAlive:      4 * time.Second,
	ReconnectDelay: 50 * time.Millisecond,
	InitialBackoff: 20 * time.Millisecond,
	MaxBackoff:     100 * time.Millisecond,
	AuthWait:       300 * time.Millisecond,
	SendInterval:   time.Millisecond,
	StopWait:       time.Second,
	AnswerWait:     300 * time.Millisecond,
}

func startNetwork(t *testing.T, options simnet.Options) *simnet.Server {
	t.Helper()
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func startSession(t *testing.T, server *simnet.Server, config ircconn.Config) (*ircconn.Session, *recorder) {
	t.Helper()
	config.Address = server.Addr()
	config.Timing = fastTiming
	sink := newRecorder()
	session := ircconn.Start(t.Context(), config, sink)
	t.Cleanup(session.Stop)
	return session, sink
}

func TestSessionLogsInRunsTheInviteAndJoinsAnInviteOnlyChannel(t *testing.T) {
	server := startNetwork(t, simnet.Options{
		Accounts:  map[string]string{"silt": "hunter2"},
		InviteBot: "Drone",
		InviteKey: "irckey123",
		Channels:  []simnet.ChannelOptions{{Name: "#private", InviteOnly: true, Topic: "members only"}},
	})
	server.Join("zeph", "#private")
	session, sink := startSession(t, server, ircconn.Config{
		Nick:            "silt",
		Account:         "silt",
		AccountPassword: "hunter2",
		InviteCommands:  []string{"Drone enter #private silt irckey123"},
		Channels:        []ircconn.Channel{{Name: "#private"}},
	})
	sink.waitFor(t, "own join of #private", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#private"
	}))
	sink.waitFor(t, "member list", func([]ircconn.Line, []ircconn.Status) bool {
		return slices.Equal(session.Members("#private"), []domain.Member{{Nick: "silt", User: "silt", Host: "silt.sim", Account: "silt", Realname: "silt"}, {Nick: "zeph", User: "zeph", Host: "zeph.sim"}})
	})
}

func TestARefusedChannelStillLeavesTheNetworkReady(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#private", InviteOnly: true}}})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#private"}}})
	sink.waitFor(t, "the refusal", hasLine(func(line ircconn.Line) bool { return line.InviteOnly && line.Target == "#private" }))
	sink.waitFor(t, "ready without a channel", lastNick("silt"))
}

func TestEveryRefusedJoinFinishesJoining(t *testing.T) {
	for _, code := range []string{"403", "405", "407", "437", "470", "471", "473", "474", "475", "476", "477", "479", "480", "485", "489", "520"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			_, sink := refusingSession(t, func(line string, _ int) string {
				if strings.HasPrefix(line, "JOIN #announce") {
					return ":server " + code + " tester #announce :Cannot join channel\r\n"
				}
				return pong(line)
			})
			sink.waitFor(t, "ready without a channel", lastNick("tester"))
		})
	}
}

func TestARefusalOfSomethingElseLeavesTheNetworkJoining(t *testing.T) {
	for _, answer := range []string{
		"437 tester wanted :Nick/channel is temporarily unavailable",
		"403 tester #other :No such channel",
	} {
		code, _, _ := strings.Cut(answer, " ")
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			session, sink := refusingSession(t, func(line string, joins int) string {
				switch {
				case !strings.HasPrefix(line, "JOIN #announce"):
					return pong(line)
				case joins == 1:
					return ":server " + answer + "\r\n" + marker("answered")
				default:
					return joinRefusal
				}
			})
			sink.waitFor(t, "the answer", hasLine(func(line ircconn.Line) bool { return line.Text == "answered" }))
			sink.mu.Lock()
			phase := sink.statuses[len(sink.statuses)-1].Phase
			sink.mu.Unlock()
			if phase != domain.PhaseJoining {
				t.Fatalf("the network is %q, want %q", phase, domain.PhaseJoining)
			}
			session.Join(ircconn.Channel{Name: "#announce"})
			sink.waitFor(t, "ready once the channel refuses", lastNick("tester"))
		})
	}
}

func TestFollowingARefusedChannelSaysWhy(t *testing.T) {
	for _, code := range []string{"480", "485", "520"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			session, sink := refusingSession(t, func(line string, _ int) string {
				if name, joining := strings.CutPrefix(line, "JOIN "); joining {
					return ":server " + code + " tester " + name + " :Cannot join " + name + "\r\n"
				}
				return pong(line)
			})
			sink.waitFor(t, "ready without a channel", lastNick("tester"))
			_, err := session.Follow(t.Context(), "#lounge")
			refused, ok := errors.AsType[ircconn.RefusedError](err)
			if !ok || refused.Target != "#lounge" || refused.Reason != "Cannot join #lounge" {
				t.Fatalf("following the channel returned %v, want the reason from the server", err)
			}
		})
	}
}

func TestSessionKnowsWhoHoldsWhichRoleAndTellsWhenItChanges(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("zeph", "#chat")
	server.Join("bitowl", "#chat")
	server.Mode("ChanServ", "#chat", "+o", "zeph")
	server.Mode("ChanServ", "#chat", "+v", "zeph")
	server.Mode("ChanServ", "#chat", "+v", "bitowl")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	members := func(want ...domain.Member) func([]ircconn.Line, []ircconn.Status) bool {
		for index := range want {
			want[index].User = strings.ToLower(want[index].Nick)
			want[index].Host = want[index].User + ".sim"
			if want[index].Nick == "silt" {
				// The server names the real name in the person's own JOIN.
				want[index].Realname = "silt"
			}
		}
		return func([]ircconn.Line, []ircconn.Status) bool { return slices.Equal(session.Members("#chat"), want) }
	}
	sink.waitFor(t, "the roles from the names list", members(
		domain.Member{Nick: "zeph", Role: domain.RoleOp, Prefix: "@+"}, domain.Member{Nick: "bitowl", Role: domain.RoleVoice, Prefix: "+"}, domain.Member{Nick: "silt"}))
	before := sink.rosterChanges("#chat")
	server.Mode("ChanServ", "#chat", "-o", "zeph")
	sink.waitFor(t, "zeph keeping voice after losing op", members(
		domain.Member{Nick: "bitowl", Role: domain.RoleVoice, Prefix: "+"}, domain.Member{Nick: "zeph", Role: domain.RoleVoice, Prefix: "+"}, domain.Member{Nick: "silt"}))
	sink.waitFor(t, "the role change shown in the channel", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindMode && line.Target == "#chat" && line.Nick == "ChanServ" && line.Text == "-o zeph" && !line.Self
	}))
	if sink.rosterChanges("#chat") <= before {
		t.Error("a role change should tell the sink that the members of #chat changed")
	}
	server.Say("bitowl", "#chat", "hello")
	sink.waitFor(t, "a line that carries the role of its sender", hasLine(func(line ircconn.Line) bool {
		return line.Nick == "bitowl" && line.Text == "hello" && line.Role == domain.RoleVoice
	}))
	server.Part("bitowl", "#chat", "bye")
	sink.waitFor(t, "bitowl gone", members(domain.Member{Nick: "zeph", Role: domain.RoleVoice, Prefix: "+"}, domain.Member{Nick: "silt"}))
}

func TestSomeoneWhoJoinsIsDescribedToTheClients(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	sink.waitFor(t, "ready", lastNick("silt"))
	server.Join("ash", "#chat")
	var described *domain.Member
	sink.waitFor(t, "the join", func([]ircconn.Line, []ircconn.Status) bool {
		return slices.ContainsFunc(sink.changes, func(change domain.NickChange) bool {
			described = change.Member
			return change.Added == "ash"
		})
	})
	if described == nil || described.Nick != "ash" || described.Host != "ash.sim" {
		t.Fatalf("the join of ash came with %+v", described)
	}
}

func TestSessionFallsBackToNickServWhenTheAccountDiffersFromTheNick(t *testing.T) {
	server := startNetwork(t, simnet.Options{Accounts: map[string]string{"silt": "hunter2"}})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt-phone", Account: "silt", AccountPassword: "hunter2"})
	sink.waitFor(t, "ready", lastNick("silt-phone"))
}

func TestSessionTakesItsNickBackWhenTheHolderQuits(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("silt", "#chat")
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	sink.waitFor(t, "join under a fallback nick", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Nick != "silt"
	}))
	server.Quit("silt", "ping timeout")
	sink.waitFor(t, "the configured nick", lastNick("silt"))
}

func TestSessionRejoinsAfterTheConnectionDrops(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	joins := func(lines []ircconn.Line) int {
		count := 0
		for _, line := range lines {
			if line.Kind == domain.KindJoin && line.Self {
				count++
			}
		}
		return count
	}
	sink.waitFor(t, "first join", func(lines []ircconn.Line, _ []ircconn.Status) bool { return joins(lines) == 1 })
	server.DropConnections()
	sink.waitFor(t, "second join after reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool { return joins(lines) == 2 })
}

func TestSessionRoutesChannelTalkQueriesAndActions(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("zeph", "#chat")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))

	server.Say("zeph", "#chat", "silt: \x02bold\x02 hello")
	server.Say("zeph", "silt", "private hello")
	server.Say("zeph", "#chat", "\x01ACTION \x0304waves\x01")
	server.Notice("zeph", "#chat", "\x0307heads up")
	bold := []domain.Span{{Text: "silt: "}, {Text: "bold", Bold: true}, {Text: " hello"}}
	sink.waitFor(t, "channel message as plain text, with its bold kept aside", hasLine(func(line ircconn.Line) bool {
		return line.Target == "#chat" && line.Kind == domain.KindMessage && line.Text == "silt: bold hello" && line.MsgID != "" && slices.Equal(line.Style, bold)
	}))
	sink.waitFor(t, "query routed to the sender, with no style", hasLine(func(line ircconn.Line) bool {
		return line.Target == "zeph" && line.Text == "private hello" && line.Style == nil
	}))
	sink.waitFor(t, "action in red", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindAction && line.Text == "waves" && slices.Equal(line.Style, []domain.Span{{Text: "waves", Fg: "#ff0000"}})
	}))
	sink.waitFor(t, "notice in orange", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && line.Target == "#chat" && line.Text == "heads up" && slices.Equal(line.Style, []domain.Span{{Text: "heads up", Fg: "#fc7f00"}})
	}))

	sent, err := session.Say(t.Context(), "#chat", "first line\nsecond line", ircconn.SayOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || !sent[0].Self || sent[0].Text != "first line" || sent[1].Text != "second line" {
		t.Fatalf("unexpected sent lines: %+v", sent)
	}
}

func TestAMessageToTheOpsStaysInTheirChannel(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("zeph", "#chat")
	server.Mode("ChanServ", "#chat", "+o", "zeph")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))

	server.Say("zeph", "@#chat", "who \x02invited\x02 them?")
	server.Say("zeph", "+#chat", "\x01ACTION waves\x01")
	server.Notice("zeph", "@#chat", "zeph gave op to mira")
	inChannel := func(kind domain.MessageKind, sentTo, text string) func([]ircconn.Line, []ircconn.Status) bool {
		return hasLine(func(line ircconn.Line) bool {
			return line.Kind == kind && line.Target == "#chat" && line.Aside == sentTo && line.Role == domain.RoleOp && line.Text == text
		})
	}
	sink.waitFor(t, "the message to the ops", inChannel(domain.KindMessage, "@#chat", "@#chat: who invited them?"))
	sink.waitFor(t, "the action to the voiced", inChannel(domain.KindAction, "+#chat", "+#chat: waves"))
	sink.waitFor(t, "the notice to the ops", inChannel(domain.KindNotice, "@#chat", "@#chat: zeph gave op to mira"))

	sent, err := session.Say(t.Context(), "@#chat", "no idea", ircconn.SayOptions{})
	if err != nil || len(sent) != 1 || sent[0].Target != "#chat" || sent[0].Text != "@#chat: no idea" {
		t.Fatalf("the answer to the ops = %+v, %v", sent, err)
	}
}

func TestSayReportsOfflineBeforeTheFirstConnect(t *testing.T) {
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: "127.0.0.1:1", Nick: "silt", Timing: fastTiming}, sink)
	t.Cleanup(session.Stop)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := session.Say(ctx, "#chat", "hello", ircconn.SayOptions{}); err == nil {
		t.Fatal("Say on a network that never connected must fail")
	}
	sink.waitFor(t, "a waiting status with the dial error", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return slices.ContainsFunc(statuses, func(s ircconn.Status) bool { return s.Phase == domain.PhaseWaiting && s.Detail != "" })
	})
}

func TestSplitKeepsTheIndentationOfEachLine(t *testing.T) {
	for _, c := range []struct {
		text  string
		limit int
		want  []string
	}{
		{"if ready:\n    go()\n\tstop()  \n  \nend", 40, []string{"if ready:", "    go()", "\tstop()", "end"}},
		{"    alpha beta", 10, []string{"    alpha", "beta"}},
		{"      alphabet", 10, []string{"      alph", "abet"}},
		{"            a", 10, []string{"a"}},
	} {
		if got := ircconn.Split(c.text, c.limit); !slices.Equal(got, c.want) {
			t.Errorf("Split(%q, %d) = %q, want %q", c.text, c.limit, got, c.want)
		}
	}
}

func FuzzSplitKeepsEveryWordWithinTheLimit(f *testing.F) {
	f.Add("hello world", 8)
	f.Add("a\r\nb\n\nc", 4)
	f.Add(strings.Repeat("é", 40)+" tail", 7)
	f.Add("", 10)
	f.Fuzz(func(t *testing.T, text string, limit int) {
		if !utf8.ValidString(text) || limit < utf8.UTFMax || limit > 600 {
			t.Skip()
		}
		pieces := ircconn.Split(text, limit)
		for _, piece := range pieces {
			if piece == "" || len(piece) > limit || !utf8.ValidString(piece) || strings.ContainsAny(piece, "\r\n") {
				t.Fatalf("bad piece %q for limit %d", piece, limit)
			}
		}
		squash := func(value string) string {
			return strings.Join(strings.FieldsFunc(value, unicode.IsSpace), "")
		}
		if got, want := squash(strings.Join(pieces, " ")), squash(text); got != want {
			t.Fatalf("pieces %q lost or invented text from %q", pieces, text)
		}
	})
}

func TestSessionJoinsAChannelWhileRunningAndKeepsItAfterAReconnect(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	sink.waitFor(t, "ready", lastNick("silt"))
	session.Join(ircconn.Channel{Name: "#later"})
	joins := func(lines []ircconn.Line) int {
		return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool {
			return line.Kind != domain.KindJoin || !line.Self || line.Target != "#later"
		}))
	}
	sink.waitFor(t, "join of #later", func(lines []ircconn.Line, _ []ircconn.Status) bool { return joins(lines) == 1 })
	server.DropConnections()
	sink.waitFor(t, "join of #later again after the reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool { return joins(lines) == 2 })
}

func TestAChannelAlreadyJoinedIsNotJoinedAgain(t *testing.T) {
	var asked atomic.Int32
	server := startNetwork(t, simnet.Options{Received: func(line string) {
		if strings.EqualFold(line, "JOIN #chat") {
			asked.Add(1)
		}
	}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	count := func(lines []ircconn.Line, kind domain.MessageKind) int {
		return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != kind || !line.Self || line.Target != "#chat" }))
	}
	sink.waitFor(t, "the first join", func(lines []ircconn.Line, _ []ircconn.Status) bool { return count(lines, domain.KindJoin) == 1 })
	session.Join(ircconn.Channel{Name: "#Chat"})
	session.Join(ircconn.Channel{Name: "#chat"})

	// A join right after leaving goes out before the network confirms the part.
	session.Part("#chat", "")
	session.Join(ircconn.Channel{Name: "#chat"})
	sink.waitFor(t, "leaving and joining again", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return count(lines, domain.KindPart) == 1 && count(lines, domain.KindJoin) == 2
	})
	if err := session.Quote(t.Context(), "part #chat"); err != nil {
		t.Fatal(err)
	}
	session.Join(ircconn.Channel{Name: "#chat"})
	sink.waitFor(t, "leaving with a raw line and joining again", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return count(lines, domain.KindPart) == 2 && count(lines, domain.KindJoin) == 3
	})
	if got := asked.Load(); got != 3 {
		t.Fatalf("sent JOIN #chat %d times, want once on connect and once after each time it left", got)
	}
}

func TestSessionLeavesAChannelAndDoesNotRejoinItAfterAReconnect(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}, {Name: "#stay"}}})
	selfLines := func(kind domain.MessageKind, target string) func([]ircconn.Line) int {
		return func(lines []ircconn.Line) int {
			return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != kind || !line.Self || line.Target != target }))
		}
	}
	chatJoins, stayJoins, chatParts := selfLines(domain.KindJoin, "#chat"), selfLines(domain.KindJoin, "#stay"), selfLines(domain.KindPart, "#chat")
	sink.waitFor(t, "both joins", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return chatJoins(lines) == 1 && stayJoins(lines) == 1
	})
	session.Part("#chat", "bye")
	sink.waitFor(t, "own part of #chat", func(lines []ircconn.Line, _ []ircconn.Status) bool { return chatParts(lines) == 1 })
	server.DropConnections()
	sink.waitFor(t, "rejoin of #stay", func(lines []ircconn.Line, _ []ircconn.Status) bool { return stayJoins(lines) == 2 })
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if chatJoins(sink.lines) != 1 {
		t.Fatalf("joined #chat %d times, want once: the part must stick through a reconnect", chatJoins(sink.lines))
	}
}

func TestSessionSendsARawLineAsTyped(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	sink.waitFor(t, "ready", lastNick("silt"))
	if err := session.Quote(t.Context(), "JOIN #raw"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "join from the raw line", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#raw"
	}))
	session.Part("#raw", "")
	sink.waitFor(t, "leaving a channel outside the autojoin list", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindPart && line.Self && line.Target == "#raw"
	}))
	for _, bad := range []string{"", "   ", "PRIVMSG #raw :one\r\nQUIT", "PING \x00", "PING :" + strings.Repeat("ø", 252) + "!"} {
		if err := session.Quote(t.Context(), bad); err == nil {
			t.Errorf("the raw line %q was sent, want a refusal", bad)
		}
	}
	if err := session.Quote(t.Context(), "PING :"+strings.Repeat("ø", 252)); err != nil {
		t.Errorf("a command fitting the last byte of an IRC line: %v", err)
	}
	prefix := "@label=" + strings.Repeat("a", 500) + " "
	if err := session.Quote(t.Context(), prefix+"VERSION"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "a reply to the tagged command", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindNotice && strings.Contains(line.Text, "Simnet-1.0")
	}))
	for _, bad := range []string{
		prefix + "PING :" + strings.Repeat("ø", 252) + "!",
		"@label=" + strings.Repeat("a", ircmsg.MaxlenClientTagData-len("label=")+1) + " VERSION",
	} {
		if err := session.Quote(t.Context(), bad); !errors.Is(err, ircconn.ErrTooLong) {
			t.Errorf("oversized tagged command: %v", err)
		}
	}
}

type duringSend struct {
	context.Context
	once func()
}

func (c duringSend) Deadline() (time.Time, bool) {
	c.once()
	return c.Context.Deadline()
}

func TestCommandDoesNotCrossAReconnectWhileWaitingForASendSlot(t *testing.T) {
	var seen atomic.Int32
	server := startNetwork(t, simnet.Options{Received: func(line string) {
		if line == "VERSION" {
			seen.Add(1)
		}
	}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	sink.waitFor(t, "ready", lastNick("silt"))
	changed := false
	ctx := duringSend{Context: t.Context(), once: func() {
		if changed {
			return
		}
		changed = true
		server.DropConnections()
		sink.waitFor(t, "server reconnected", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
			ready := 0
			for _, status := range statuses {
				if status.Phase == domain.PhaseReady {
					ready++
				}
			}
			return ready >= 2
		})
	}}
	if err := session.Quote(ctx, "VERSION"); !changed || !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("connection changed=%v, got %v, want the command refused", changed, err)
	}
	if err := session.Quote(t.Context(), "VERSION"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "a fresh command on the new connection", hasLine(func(l ircconn.Line) bool {
		return l.Kind == domain.KindNotice && strings.Contains(l.Text, "Simnet-1.0")
	}))
	if seen.Load() != 1 {
		t.Fatalf("got %d versions, want one", seen.Load())
	}
}

func noticesFrom(nick string) func([]ircconn.Line) int {
	return func(lines []ircconn.Line) int {
		return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != domain.KindNotice || line.Nick != nick }))
	}
}

func settleWithNickServ(t *testing.T, session *ircconn.Session, sink *recorder, already int) {
	t.Helper()
	if err := session.Quote(t.Context(), "PRIVMSG NickServ :hello"); err != nil {
		t.Fatal(err)
	}
	fromNickServ := noticesFrom("NickServ")
	sink.waitFor(t, "NickServ's answer, after everything sent before it", func(lines []ircconn.Line, _ []ircconn.Status) bool { return fromNickServ(lines) > already })
}

func TestSessionSendsTheOneTimeCommandOnceAfterNickServConfirmsTheLogin(t *testing.T) {
	server := startNetwork(t, simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, InviteBot: "CableGuy", InviteKey: "irckey123"})
	var told atomic.Int32
	session, sink := startSession(t, server, ircconn.Config{
		Nick:            "silt",
		Account:         "silt",
		AccountPassword: "hunter2",
		OnceCommands:    []domain.PreparedInvite{{ID: "c1", Command: "CableGuy IDENTIFY silt irckey123"}},
		OnceSent:        func(ids []string) { told.Add(int32(len(ids))) },
	})
	fromBot := noticesFrom("CableGuy")
	sink.waitFor(t, "the bot's answer to the one-time command", func(lines []ircconn.Line, _ []ircconn.Status) bool { return fromBot(lines) == 1 })
	readies := func(statuses []ircconn.Status) int {
		return len(slices.DeleteFunc(slices.Clone(statuses), func(status ircconn.Status) bool { return status.Phase != domain.PhaseReady }))
	}
	sink.waitFor(t, "ready", func(_ []ircconn.Line, statuses []ircconn.Status) bool { return readies(statuses) == 1 })
	server.DropConnections()
	sink.waitFor(t, "ready again after the reconnect", func(_ []ircconn.Line, statuses []ircconn.Status) bool { return readies(statuses) == 2 })
	sink.mu.Lock()
	nickServ := noticesFrom("NickServ")(sink.lines)
	sink.mu.Unlock()
	settleWithNickServ(t, session, sink, nickServ)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sent := fromBot(sink.lines); sent != 1 || told.Load() != 1 {
		t.Fatalf("the bot answered %d times and the caller heard %d times, want the one-time command sent once and reported once", sent, told.Load())
	}
}

func TestSessionHoldsTheOneTimeCommandUntilNickServConfirmsALogin(t *testing.T) {
	server := startNetwork(t, simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, InviteBot: "CableGuy", InviteKey: "irckey123"})
	var told atomic.Int32
	session, sink := startSession(t, server, ircconn.Config{
		Nick:            "silt",
		Account:         "silt",
		AccountPassword: "wrong",
		OnceCommands:    []domain.PreparedInvite{{ID: "c1", Command: "CableGuy IDENTIFY silt irckey123"}},
		OnceSent:        func(ids []string) { told.Add(int32(len(ids))) },
	})
	sink.waitFor(t, "joining without a login", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindError && strings.Contains(line.Text, "did not confirm")
	}))
	sink.mu.Lock()
	nickServ := noticesFrom("NickServ")(sink.lines)
	sink.mu.Unlock()
	settleWithNickServ(t, session, sink, nickServ)
	sink.mu.Lock()
	if sent := noticesFrom("CableGuy")(sink.lines); sent != 0 || told.Load() != 0 {
		sink.mu.Unlock()
		t.Fatalf("the bot answered %d times and the caller heard %d times, want the one-time command held until a confirmed login", sent, told.Load())
	}
	sink.mu.Unlock()

	if err := session.Quote(t.Context(), "PRIVMSG NickServ :IDENTIFY silt hunter2"); err != nil {
		t.Fatal(err)
	}
	fromBot := noticesFrom("CableGuy")
	sink.waitFor(t, "the one-time command right after a later login", func(lines []ircconn.Line, _ []ircconn.Status) bool { return fromBot(lines) == 1 })
	if told.Load() != 1 {
		t.Fatalf("the caller heard %d times, want once", told.Load())
	}
}

func waitTopic(t *testing.T, sink *recorder, target, what string, want func(domain.Topic) bool) domain.Topic {
	t.Helper()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		topic, count := sink.lastTopic(target)
		if count > 0 && want(topic) {
			return topic
		}
		select {
		case <-sink.changed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s; the last topic of %q was %+v after %d", what, target, topic, count)
		}
	}
}

func selfJoins(lines []ircconn.Line, channel string) int {
	count := 0
	for _, line := range lines {
		if line.Kind == domain.KindJoin && line.Self && line.Target == channel {
			count++
		}
	}
	return count
}

func TestSessionAsksABouncerForTheMessageOfTheDayAndJoinsOnlyOnce(t *testing.T) {
	server := startNetwork(t, simnet.Options{
		Motd:      []string{"\x02Welcome\x02 to Simnet", "Rules: be kind"},
		MotdOnAsk: true,
		Channels:  []simnet.ChannelOptions{{Name: "#chat", Topic: "Ask here", TopicBy: "ops"}},
	})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	motd := waitTopic(t, sink, "", "the message of the day", func(topic domain.Topic) bool { return topic.Text != "" })
	if motd.Text != "Welcome to Simnet\nRules: be kind" || len(motd.Style) == 0 || !motd.Style[0].Bold || motd.At == 0 {
		t.Fatalf("the message of the day came as %+v, want both lines with the first word bold and a time", motd)
	}
	topic := waitTopic(t, sink, "#chat", "the channel topic", func(topic domain.Topic) bool { return topic.By != "" })
	if topic.Text != "Ask here" || topic.By != "ops" || topic.At == 0 {
		t.Fatalf("the topic came as %+v, want who set it and when", topic)
	}
	server.Say("ops", "#chat", "settled")
	sink.waitFor(t, "a line after the message of the day", hasLine(func(line ircconn.Line) bool { return line.Text == "settled" }))
	sink.mu.Lock()
	joins := selfJoins(sink.lines, "#chat")
	sink.mu.Unlock()
	if joins != 1 {
		t.Fatalf("joined #chat %d times, want once: the extra message of the day must not count as a new connection", joins)
	}
	server.SetTopic("ops", "#chat", "\x0304New\x03 rules")
	changed := waitTopic(t, sink, "#chat", "the new topic", func(topic domain.Topic) bool { return topic.Text == "New rules" })
	if changed.By != "ops" || len(changed.Style) == 0 || changed.Style[0].Fg == "" {
		t.Fatalf("the changed topic came as %+v, want it set by ops with its colour", changed)
	}
	server.SetTopic("ops", "#chat", "")
	waitTopic(t, sink, "#chat", "the cleared topic", func(topic domain.Topic) bool { return topic.Text == "" })
}

func TestSessionReadsAMessageOfTheDaySentRightAway(t *testing.T) {
	server := startNetwork(t, simnet.Options{Motd: []string{"hello there"}})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	motd := waitTopic(t, sink, "", "the message of the day", func(topic domain.Topic) bool { return topic.Text != "" })
	if motd.Text != "hello there" || motd.Style != nil {
		t.Fatalf("the message of the day came as %+v, want the plain line", motd)
	}
}

func TestAutomaticMotdLeavesTheRequestedGreetingInServerMessages(t *testing.T) {
	ctx := t.Context()
	asking, release := make(chan struct{}), make(chan struct{})
	server := startNetwork(t, simnet.Options{
		MotdOnAsk: true, Motd: []string{"Automatic greeting"},
		MotdReplies: map[string][]string{"remote.example": {
			":sim.blabbrr.test 375 silt :Message of the Day",
			":sim.blabbrr.test 372 silt :- Requested greeting",
			":sim.blabbrr.test 376 silt :End",
		}},
		Received: func(line string) {
			if line == "MOTD" {
				close(asking)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		},
	})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	select {
	case <-asking:
	case <-time.After(waitLimit):
		t.Fatal("missing automatic request")
	}
	sink.waitFor(t, "ready", lastNick("silt"))
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if err := session.Quote(short, "MOTD remote.example"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("request while waiting for the automatic greeting returned %v", err)
	}
	close(release)
	if err := session.Quote(ctx, "MOTD remote.example"); err != nil {
		t.Fatal(err)
	}
	settleWithNickServ(t, session, sink, 0)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	var replies []string
	for _, line := range sink.lines {
		if line.Kind == domain.KindNotice && line.Nick == "sim.blabbrr.test" {
			replies = append(replies, line.Text)
		}
	}
	if !slices.Equal(replies, []string{"Requested greeting"}) {
		t.Fatalf("server messages: %q, want just requested greeting", replies)
	}
}

func TestRemoteMotdRepliesStaySeparateFromTheNetworkGreeting(t *testing.T) {
	server := startNetwork(t, simnet.Options{
		Motd: []string{"Local"},
		MotdReplies: map[string][]string{
			"*.example": {},
			"a.example": {":a.example 375 silt :Start", ":a.example 372 silt :- A1"},
			"b.example": {
				":b.example 375 silt :Start", ":b.example 372 silt :- B", ":b.example 376 silt :End",
				":sim.blabbrr.test 375 silt :Start", ":sim.blabbrr.test 372 silt :- Local update", ":sim.blabbrr.test 376 silt :End",
				":mask.example 375 silt :Start", ":mask.example 372 silt :- Masked", ":mask.example 376 silt :End",
				":a.example 372 silt :- A2", ":a.example 376 silt :End",
			},
			"c?.example": {":c1.example 422 silt :No MOTD"},
		},
	})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	sink.waitFor(t, "ready", lastNick("silt"))
	for _, target := range []string{"c?.example", "*.example", "a.example", "b.example"} {
		if err := session.Quote(t.Context(), "MOTD "+target); err != nil {
			t.Fatal(err)
		}
	}
	settleWithNickServ(t, session, sink, 0)
	if current, count := sink.lastTopic(""); count != 2 || current.Text != "Local update" {
		t.Errorf("got %d greetings, latest %q, want only the two local greetings", count, current.Text)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	var replies []string
	for _, line := range sink.lines {
		if strings.HasSuffix(line.Nick, ".example") || line.Nick == "sim.blabbrr.test" {
			replies = append(replies, line.Nick+" "+line.Text)
		}
	}
	if !slices.Equal(replies, []string{"c1.example The server has no message of the day.", "b.example B", "mask.example Masked", "a.example A1\nA2"}) {
		t.Errorf("server replies: %q", replies)
	}
}

func TestPendingMotdStillAcceptsNamedReplies(t *testing.T) {
	local := []string{":sim.blabbrr.test 375 silt :Start", ":sim.blabbrr.test 372 silt :- Home", ":sim.blabbrr.test 376 silt :End"}
	const refusal = ":sim.blabbrr.test 421 silt MOTD :Unknown command"
	for _, tc := range []struct {
		name, target string
		before       []string
	}{
		{"local greeting", "a.example", local},
		{"refusal", "a.example", []string{refusal}},
		{"alias", "alias.example", nil},
		{"different target refused", "*.example", []string{":sim.blabbrr.test 402 silt missing.example :No such server"}},
		{"refusal after update", "*.example", append(local, refusal)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := startNetwork(t, simnet.Options{
				Motd: []string{"Local"},
				MotdReplies: map[string][]string{
					tc.target:   {},
					"b.example": append(tc.before, ":a.example 375 silt :Start", ":a.example 372 silt :- Remote", ":a.example 376 silt :End"),
				},
			})
			session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
			sink.waitFor(t, "ready", lastNick("silt"))
			for _, target := range []string{tc.target, "b.example"} {
				if err := session.Quote(t.Context(), "MOTD "+target); err != nil {
					t.Fatal(err)
				}
			}
			settleWithNickServ(t, session, sink, 0)
			sink.mu.Lock()
			defer sink.mu.Unlock()
			var replies []string
			for _, line := range sink.lines {
				if line.Nick == "a.example" {
					replies = append(replies, line.Text)
				}
			}
			if !slices.Equal(replies, []string{"Remote"}) {
				t.Fatalf("got %q, want one remote greeting", replies)
			}
		})
	}
}

func TestRequestedMissingMotdClearsAnOldGreeting(t *testing.T) {
	missing := []string{":sim.blabbrr.test 422 silt :No MOTD"}
	server := startNetwork(t, simnet.Options{
		Motd:        []string{"Old greeting"},
		MotdReplies: map[string][]string{"": missing, "*.elsewhere": missing},
	})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	waitTopic(t, sink, "", "the first greeting", func(topic domain.Topic) bool { return topic.Text == "Old greeting" })
	sink.waitFor(t, "ready", lastNick("silt"))
	if err := session.Quote(t.Context(), "MOTD *.elsewhere"); err != nil {
		t.Fatal(err)
	}
	settleWithNickServ(t, session, sink, 0)
	if current, count := sink.lastTopic(""); count != 1 || current.Text != "Old greeting" {
		t.Fatalf("remote lookup changed the home greeting to %q (%d updates)", current.Text, count)
	}
	if err := session.Quote(t.Context(), "MOTD"); err != nil {
		t.Fatal(err)
	}
	settleWithNickServ(t, session, sink, 1)
	if current, count := sink.lastTopic(""); count != 2 || current.Text != "" {
		t.Fatalf("after a refusal got %d greetings, latest %q", count, current.Text)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	missingReplies := 0
	for _, line := range sink.lines {
		if line.Kind == domain.KindError && line.Text == "The server has no message of the day." {
			missingReplies++
		}
	}
	if missingReplies != 2 {
		t.Fatalf("got %d missing greeting errors, want one remote and one local", missingReplies)
	}
}

func TestRefusedMotdDoesNotClaimAnUnrelatedGreeting(t *testing.T) {
	for _, refusal := range []string{
		"402 silt missing.example :No such server",
		"FAIL MOTD FORBIDDEN :Not allowed",
		"421 silt MOTD :Unknown command",
		"263 silt MOTD :Try again later",
		"461 silt MOTD :Not enough parameters",
	} {
		t.Run(strings.Fields(refusal)[0], func(t *testing.T) {
			server := startNetwork(t, simnet.Options{
				Motd: []string{"Welcome"},
				MotdReplies: map[string][]string{"missing.example": {
					":sim.blabbrr.test " + refusal,
					":sim.blabbrr.test 375 silt :Message of the Day",
					":sim.blabbrr.test 372 silt :- Updated automatically",
					":sim.blabbrr.test 376 silt :End",
				}},
			})
			session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
			sink.waitFor(t, "ready", lastNick("silt"))
			if err := session.Quote(t.Context(), "MOTD missing.example"); err != nil {
				t.Fatal(err)
			}
			settleWithNickServ(t, session, sink, 0)
			if current, count := sink.lastTopic(""); count != 2 || current.Text != "Updated automatically" {
				t.Fatalf("got %d updates, latest %q", count, current.Text)
			}
			sink.mu.Lock()
			defer sink.mu.Unlock()
			if len(sink.lines) == 0 || sink.lines[0].Kind != domain.KindError || noticesFrom("sim.blabbrr.test")(sink.lines) != 0 {
				t.Fatalf("want only the refusal in server messages, got %+v", sink.lines)
			}
		})
	}
}

func TestSessionClearsATopicThatWasRemovedWhileAway(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#chat", Topic: "old news"}}})
	_, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	waitTopic(t, sink, "#chat", "the first topic", func(topic domain.Topic) bool { return topic.Text == "old news" })
	server.DropConnections()
	server.SetTopic("ops", "#chat", "")
	sink.waitFor(t, "the rejoin", func(lines []ircconn.Line, _ []ircconn.Status) bool { return selfJoins(lines, "#chat") == 2 })
	waitTopic(t, sink, "#chat", "the topic cleared on the rejoin", func(topic domain.Topic) bool { return topic.Text == "" })
}

const joinRefusal = ":server 477 tester #announce :Cannot join channel yet\r\n"

func hostChange(n int) string {
	return fmt.Sprintf(":server 396 tester host%d.example.org :is now your displayed host\r\n", n)
}

func marker(text string) string {
	return ":Peer!p@example.org PRIVMSG tester :" + text + "\r\n"
}

func refusingSession(t *testing.T, answer func(line string, joins int) string) (*ircconn.Session, *recorder) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		joins := 0
		lines := bufio.NewScanner(conn)
		for lines.Scan() {
			line := lines.Text()
			switch {
			case strings.HasPrefix(line, "CAP LS"):
				fmt.Fprint(conn, ":server CAP * LS :\r\n")
			case strings.HasPrefix(line, "CAP REQ "):
				fmt.Fprintf(conn, ":server CAP * NAK :%s\r\n", strings.TrimPrefix(line, "CAP REQ :"))
			case line == "CAP END":
				fmt.Fprint(conn, ":server 001 tester :Welcome\r\n:server 005 tester WHOX :are supported by this server\r\n:server 422 tester :no MOTD\r\n")
			default:
				if strings.HasPrefix(line, "JOIN #announce") {
					joins++
				}
				fmt.Fprint(conn, answer(line, joins))
			}
		}
	}()
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: listener.Addr().String(), Nick: "tester", Timing: fastTiming, Channels: []ircconn.Channel{{Name: "#announce"}}}, sink)
	t.Cleanup(session.Stop)
	return session, sink
}

func pong(line string) string {
	if token, ok := strings.CutPrefix(line, "PING "); ok {
		return ":server PONG server " + token + "\r\n"
	}
	return ""
}

func refusalsShownBy(t *testing.T, sink *recorder, text string) int {
	t.Helper()
	sink.waitFor(t, text, hasLine(func(line ircconn.Line) bool { return line.Text == text }))
	sink.mu.Lock()
	defer sink.mu.Unlock()
	count := 0
	for _, line := range sink.lines {
		if line.Kind == domain.KindError && line.Target == "#announce" {
			count++
		}
	}
	return count
}

func TestSessionHidesOnlyTheRefusalOfItsOwnRetry(t *testing.T) {
	session, sink := refusingSession(t, func(line string, joins int) string {
		if !strings.HasPrefix(line, "JOIN #announce") {
			return pong(line)
		}
		answer := joinRefusal
		if joins%2 == 1 {
			answer += hostChange(joins)
		}
		return answer + marker(fmt.Sprintf("after join %d", joins))
	})
	for _, step := range []struct {
		joins, want int
		typed       bool
	}{{1, 1, false}, {2, 1, false}, {3, 2, true}, {4, 2, false}} {
		if step.typed {
			session.Join(ircconn.Channel{Name: "#announce"})
		}
		if got := refusalsShownBy(t, sink, fmt.Sprintf("after join %d", step.joins)); got != step.want {
			t.Fatalf("after join %d: %d refusal lines, want %d", step.joins, got, step.want)
		}
	}
}

func TestEveryRefusedJoinSaysWhy(t *testing.T) {
	for _, refusal := range []struct{ answer, want string }{
		{"437 tester #announce :Nick/channel is temporarily unavailable", "Nick/channel is temporarily unavailable"},
		{"470 tester #announce ##announce :Forwarding to another channel", "Forwarding to another channel (##announce)"},
		{"479 tester #announce :Illegal channel name", "Illegal channel name"},
		{"480 tester #announce :Cannot join channel (+j) - throttle exceeded, try again later", "Cannot join channel (+j) - throttle exceeded, try again later"},
		{"485 tester #announce :Cannot join channel (reserved)", "Cannot join channel (reserved)"},
		{"489 tester #announce :Cannot join channel; SSL users only (+z)", "Cannot join channel; SSL users only (+z)"},
		{"520 tester #announce :Cannot join channel (+O)", "Cannot join channel (+O)"},
	} {
		code, _, _ := strings.Cut(refusal.answer, " ")
		t.Run(code, func(t *testing.T) {
			_, sink := refusingSession(t, func(line string, _ int) string {
				if strings.HasPrefix(line, "JOIN #announce") {
					return ":server " + refusal.answer + "\r\n" + marker("answered")
				}
				return pong(line)
			})
			sink.waitFor(t, "the answer", hasLine(func(line ircconn.Line) bool { return line.Text == "answered" }))
			sink.mu.Lock()
			defer sink.mu.Unlock()
			if !slices.ContainsFunc(sink.lines, func(line ircconn.Line) bool {
				return line.Kind == domain.KindError && line.Target == "#announce" && line.Text == refusal.want
			}) {
				t.Errorf("the channel does not say %q", refusal.want)
			}
		})
	}
}

func TestSessionShowsARefusalOnceTheRetryNoLongerWaits(t *testing.T) {
	for _, test := range []struct {
		name     string
		settle   func(*ircconn.Session)
		unanswer string
	}{
		{"the person joins while the retry is unanswered", func(session *ircconn.Session) {
			session.Join(ircconn.Channel{Name: "#announce"})
		}, ""},
		{"the server joins the account while the retry is unanswered", func(*ircconn.Session) {}, ":tester!u@host JOIN #announce\r\n:Op!o@example.org KICK #announce tester :later\r\n:Op!o@example.org INVITE tester #announce\r\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			session, sink := refusingSession(t, func(line string, joins int) string {
				switch {
				case !strings.HasPrefix(line, "JOIN #announce"):
					return pong(line)
				case joins == 1:
					return joinRefusal + hostChange(1)
				case joins == 2:
					return test.unanswer + marker("retry sent")
				default:
					return joinRefusal + marker("refused again")
				}
			})
			refusalsShownBy(t, sink, "retry sent")
			test.settle(session)
			if got := refusalsShownBy(t, sink, "refused again"); got != 2 {
				t.Fatalf("%d refusal lines, want the first and the latest", got)
			}
		})
	}
}

func TestSessionRetriesAfterARelayTakesTheRetrysRefusal(t *testing.T) {
	var topic atomic.Bool
	session, sink := refusingSession(t, func(line string, joins int) string {
		switch {
		case strings.HasPrefix(line, "TOPIC #announce"):
			topic.Store(true)
			return joinRefusal
		case strings.HasPrefix(line, "PING ") && topic.Swap(false):
			return pong(line) + hostChange(2)
		case !strings.HasPrefix(line, "JOIN #announce"):
			return pong(line)
		case joins == 1:
			return joinRefusal + hostChange(1)
		case joins == 2:
			return marker("retry sent")
		default:
			return ":tester!u@host JOIN #announce\r\n"
		}
	})
	refusalsShownBy(t, sink, "retry sent")
	var relayed atomic.Int32
	done, err := session.Passthrough(t.Context(), "TOPIC #announce", func(ircconn.Answer) { relayed.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("the relayed TOPIC never finished")
	}
	sink.waitFor(t, "a join after the second host change", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#announce"
	}))
	if relayed.Load() == 0 {
		t.Fatal("the relay never took the refusal")
	}
	if got := refusalsShownBy(t, sink, "retry sent"); got != 1 {
		t.Fatalf("%d refusal lines, want only the first", got)
	}
}

func TestSessionTellsOfAnInviteOnlyWhenItIsNews(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#lounge"}, {Name: "#attic"}}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#lounge"}}, InviteCommands: []string{"Gate invite"}})
	sink.waitFor(t, "ready", lastNick("silt"))
	session.SetIgnored([]string{"troll!*@*"})
	server.Invite("mira", "silt", "#lounge")
	server.Invite("troll", "silt", "#attic")
	server.Invite("Gate", "silt", "#attic")
	server.Invite("mira", "silt", "#attic")
	invited := func(nick string) func(ircconn.Line) bool {
		return func(line ircconn.Line) bool { return line.Command == "INVITE" && line.Nick == nick }
	}
	sink.waitFor(t, "the invite from mira", hasLine(invited("mira")))
	sink.mu.Lock()
	defer sink.mu.Unlock()
	var told []string
	for _, line := range sink.lines {
		if line.Command == "INVITE" {
			told = append(told, fmt.Sprint(line.Nick, " ", line.Quiet, " ", strings.Contains(line.Text, "invited to #attic")))
		}
	}
	if !slices.Equal(told, []string{"Gate true true", "mira false true"}) {
		t.Errorf("the invites became %q", told)
	}
}
