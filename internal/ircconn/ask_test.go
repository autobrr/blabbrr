package ircconn_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func facts(found ircconn.Whois) map[string]string {
	read := make(map[string]string, len(found.Replies))
	for _, reply := range found.Replies {
		read[reply.Code] = strings.Join(reply.Params, " | ")
	}
	return read
}

func TestWhoisCollectsWhatTheServerKnowsAboutSomeone(t *testing.T) {
	server, session, _ := chatting(t, modern, simnet.Options{}, time.Minute)
	server.SignIn("zeph", "zephacct")
	server.Away("zeph", "gone fishing")
	found, err := session.Whois(t.Context(), "ZEPH")
	if err != nil {
		t.Fatal(err)
	}
	read := facts(found)
	for code, want := range map[string]string{
		"311": "zeph | zeph.sim | * | zeph of Simnet",
		"319": "#chat",
		"330": "zephacct | is logged in as",
		"301": "gone fishing",
		"671": "is using a secure connection",
	} {
		if read[code] != want {
			t.Errorf("reply %s reads %q, want %q (all: %v)", code, read[code], want, read)
		}
	}
	if found.Nick != "zeph" || found.Server == "" || read["318"] != "" {
		t.Fatalf("whois = %+v, want the nick as the server spells it, the server's name and no end marker", found)
	}

	_, err = session.Whois(t.Context(), "nobody")
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != "No such nick/channel" || refused.Target != "nobody" {
		t.Fatalf("whois of someone who is not there said %v, want the refusal of the server", err)
	}
}

func TestListKeepsTheLargestChannels(t *testing.T) {
	server, session, _ := chatting(t, modern, simnet.Options{}, time.Minute)
	for _, nick := range []string{"a", "b", "c"} {
		server.Join(nick, "#busy")
	}
	server.Join("a", "#quiet")
	server.SetTopic("a", "#busy", "\x02Loud\x02 talk")
	all, err := session.List(t.Context(), "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 3 || !all.Complete || len(all.Channels) != 2 || all.Channels[0] != (ircconn.Listed{Name: "#busy", People: 3, Topic: "Loud talk"}) || all.Channels[1].Name != "#chat" {
		t.Fatalf("list = %+v, want the two largest of three channels, largest first, topics without formatting", all)
	}
	some, err := session.List(t.Context(), "#q*", 50)
	if err != nil || some.Total != 1 || len(some.Channels) != 1 || some.Channels[0].Name != "#quiet" {
		t.Fatalf("list of #q* = %+v (%v), want only #quiet", some, err)
	}
}

func TestAwayIsSetAgainAfterAReconnect(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	away := func() string {
		found, err := session.Whois(t.Context(), "silt")
		if err != nil {
			t.Fatal(err)
		}
		return facts(found)["301"]
	}
	if err := session.Away(t.Context(), "lunch"); err != nil || away() != "lunch" {
		t.Fatalf("away said %v and the server has %q, want lunch", err, away())
	}
	joins := func(lines []ircconn.Line) int {
		return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != domain.KindJoin || !line.Self }))
	}
	server.DropConnections()
	sink.waitFor(t, "the join after the reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool { return joins(lines) == 2 })
	if got := away(); got != "lunch" {
		t.Fatalf("after the reconnect the server has the away message %q, want lunch again", got)
	}
	if err := session.Away(t.Context(), "two\nlines"); err == nil || away() != "lunch" {
		t.Fatalf("an away message the connection cannot carry said %v and the server has %q, want an error and lunch kept", err, away())
	}
	server.DropConnections()
	sink.waitFor(t, "the join after the second reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool { return joins(lines) == 3 })
	if got := away(); got != "lunch" {
		t.Fatalf("after a refused away message and a reconnect the server has %q, want lunch", got)
	}
	if err := session.Away(t.Context(), ""); err != nil || away() != "" {
		t.Fatalf("coming back said %v and the server still has %q", err, away())
	}
}

func TestAnAwayChangeTheNetworkRefusesLeavesYouAsYouWere(t *testing.T) {
	const limited = "This command could not be completed because it has been used recently, and is rate-limited"
	server, session, sink := chatting(t, modern, simnet.Options{AwayLimit: 1}, time.Minute)
	away := func() string {
		found, err := session.Whois(t.Context(), "silt")
		if err != nil {
			t.Fatal(err)
		}
		return facts(found)["301"]
	}
	rejoined := func(times int) {
		server.DropConnections()
		sink.waitFor(t, "the join after a reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool {
			return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != domain.KindJoin || !line.Self })) == times
		})
	}
	if err := session.Away(t.Context(), "lunch"); err != nil || away() != "lunch" {
		t.Fatalf("away said %v and the server has %q, want lunch", err, away())
	}
	err := session.Away(t.Context(), "dinner")
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != limited || away() != "lunch" {
		t.Fatalf("a second away message said %v and the server has %q, want the refusal of the server and lunch kept", err, away())
	}
	rejoined(2)
	if got := away(); got != "lunch" {
		t.Fatalf("after a refused away message and a reconnect the server has %q, want lunch", got)
	}
	err = session.Away(t.Context(), "")
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != limited {
		t.Fatalf("coming back too soon said %v, want the refusal of the server", err)
	}
	rejoined(3)
	if got := away(); got != "lunch" {
		t.Fatalf("after a refused return and a reconnect the server has %q, want still away at lunch", got)
	}
}

func TestAnAwayChangeIsKeptOutWhileAnotherIsUnderWay(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	timing := fastTiming
	timing.AnswerWait = time.Minute
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}, Timing: timing}, sink)
	t.Cleanup(session.Stop)
	sink.waitFor(t, "join", hasLine(func(line ircconn.Line) bool { return line.Kind == domain.KindJoin && line.Self }))
	away := func() string {
		found, err := session.Whois(t.Context(), "silt")
		if err != nil {
			t.Fatal(err)
		}
		return facts(found)["301"]
	}
	server.HoldAnswers()
	var first sync.WaitGroup
	var firstErr error
	first.Go(func() { firstErr = session.Away(t.Context(), "lunch") })
	for tries := 0; away() != "lunch"; tries++ {
		if tries == 1000 {
			t.Fatal("the away message never reached the server")
		}
	}
	soon, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := session.Away(soon, "dinner")
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != "Another away change is still under way" {
		t.Fatalf("an away change during another said %v, want it kept out", err)
	}
	server.ReleaseAnswers()
	if first.Wait(); firstErr != nil || away() != "lunch" {
		t.Fatalf("the first away change said %v and the server has %q, want lunch", firstErr, away())
	}
	if err := session.Away(t.Context(), "dinner"); err != nil || away() != "dinner" {
		t.Fatalf("an away change after the first was over said %v and the server has %q, want dinner", err, away())
	}
}

func TestAnAwayChangeTheNetworkNeverAnsweredIsSetAgainAfterAReconnect(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.HoldAnswers()
	if err := session.Away(t.Context(), "lunch"); !errors.Is(err, ircconn.ErrUnanswered) {
		t.Fatalf("an away change the server did not answer said %v, want word that no answer came", err)
	}
	server.DropConnections()
	server.ReleaseAnswers()
	sink.waitFor(t, "the join after the reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != domain.KindJoin || !line.Self })) == 2
	})
	found, err := session.Whois(t.Context(), "silt")
	if err != nil || facts(found)["301"] != "lunch" {
		t.Fatalf("after the reconnect the server has the away message %q (%v), want lunch", facts(found)["301"], err)
	}
}

func TestAnAwayChangeCutOffByALostConnectionIsNotSetAgain(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	timing := fastTiming
	timing.AnswerWait = time.Minute
	sink := newRecorder()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: server.Addr(), Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}, Timing: timing}, sink)
	t.Cleanup(session.Stop)
	joined := func(times int) func([]ircconn.Line, []ircconn.Status) bool {
		return func(lines []ircconn.Line, _ []ircconn.Status) bool {
			return len(slices.DeleteFunc(slices.Clone(lines), func(line ircconn.Line) bool { return line.Kind != domain.KindJoin || !line.Self })) == times
		}
	}
	sink.waitFor(t, "join", joined(1))
	away := func() string {
		found, err := session.Whois(t.Context(), "silt")
		if err != nil {
			t.Fatal(err)
		}
		return facts(found)["301"]
	}
	if err := session.Away(t.Context(), "lunch"); err != nil {
		t.Fatal(err)
	}
	server.HoldAnswers()
	var change sync.WaitGroup
	var changeErr error
	change.Go(func() { changeErr = session.Away(t.Context(), "dinner") })
	for tries := 0; away() != "dinner"; tries++ {
		if tries == 1000 {
			t.Fatal("the away message never reached the server")
		}
	}
	server.DropConnections()
	if change.Wait(); !errors.Is(changeErr, ircconn.ErrOffline) {
		t.Fatalf("an away change cut off by a lost connection said %v, want word that the network is offline", changeErr)
	}
	server.ReleaseAnswers()
	sink.waitFor(t, "the join after the reconnect", joined(2))
	if got := away(); got != "lunch" {
		t.Fatalf("after the reconnect the server has the away message %q, want lunch, the last one that went through", got)
	}
}

func TestAwayStaysWithYouThroughANickChange(t *testing.T) {
	_, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	if err := session.Away(t.Context(), "lunch"); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Rename(t.Context(), "silty"); err != nil {
		t.Fatal(err)
	}
	sink.waitFor(t, "the new nick", lastNick("silty"))
	found, err := session.Whois(t.Context(), "silty")
	if err != nil || facts(found)["301"] != "lunch" {
		t.Fatalf("under the new nick the server has the away message %q (%v), want lunch", facts(found)["301"], err)
	}
}

func TestRenameTakesAFreeNickAndLeavesATakenOneAlone(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("mira")
	_, err := session.Rename(t.Context(), "mira")
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != "Nickname is already in use" {
		t.Fatalf("taking a nick that is in use said %v, want the refusal of the server", err)
	}
	server.Quit("mira", "gone")
	if lines := sink.settled(t, session); slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.Kind == domain.KindNick }) {
		t.Fatalf("the session took the refused nick once it was free: %+v", lines)
	}

	if got, err := session.Rename(t.Context(), "silt"); err != nil || got != "silt" {
		t.Fatalf("asking for the nick you already have gave %q (%v), want it at once", got, err)
	}
	if got, err := session.Rename(t.Context(), "silty"); err != nil || got != "silty" {
		t.Fatalf("taking a free nick gave %q (%v)", got, err)
	}
	sink.waitFor(t, "the new nick", lastNick("silty"))
	sent, err := session.Say(t.Context(), "#chat", "still here", ircconn.SayOptions{})
	if err != nil || len(sent) != 1 || sent[0].Nick != "silty" || sent[0].MsgID == "" {
		t.Fatalf("sent = %+v (%v), want a confirmed line under the new nick", sent, err)
	}
}

func TestRenameReportsTheNickTheServerCutShort(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{NickLength: 9}, time.Minute)
	got, err := session.Rename(t.Context(), "siltthelongwinded")
	if err != nil || got != "siltthelo" {
		t.Fatalf("a nick past the limit of the server gave %q (%v), want the nick it was cut to", got, err)
	}
	sink.waitFor(t, "the shortened nick", lastNick("siltthelo"))
	server.DropConnections()
	sink.waitFor(t, "the same nick after a reconnect", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		return len(statuses) > 2 && statuses[len(statuses)-1].Phase == domain.PhaseReady && statuses[len(statuses)-1].Nick == "siltthelo" &&
			slices.ContainsFunc(statuses, func(status ircconn.Status) bool { return status.Phase == domain.PhaseWaiting })
	})
}

func TestTwoRenamesAtOnceLeaveYouWithTheNickThatWasTaken(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Hold("mira")
	for round, free := range []string{"alder", "birch", "cedar", "dogwood", "elm", "fir", "gorse", "hazel"} {
		var taking sync.WaitGroup
		var freeNick, takenNick string
		var freeErr, takenErr error
		taking.Go(func() { freeNick, freeErr = session.Rename(t.Context(), free) })
		taking.Go(func() { takenNick, takenErr = session.Rename(t.Context(), "mira") })
		taking.Wait()
		if _, refused := errors.AsType[ircconn.RefusedError](takenErr); !refused || takenNick != "" {
			t.Fatalf("round %d: taking a nick in use gave %q (%v), want a refusal", round, takenNick, takenErr)
		}
		want := free
		if freeErr != nil {
			if _, refused := errors.AsType[ircconn.RefusedError](freeErr); !refused {
				t.Fatalf("round %d: taking %s failed with %v", round, free, freeErr)
			}
			got, err := session.Rename(t.Context(), free)
			if err != nil || got != free {
				t.Fatalf("round %d: taking %s once the other change was over gave %q (%v)", round, free, got, err)
			}
		} else if freeNick != free {
			t.Fatalf("round %d: taking %s reported %q", round, free, freeNick)
		}
		sink.waitFor(t, "the nick "+want, lastNick(want))
		sent, err := session.Say(t.Context(), "#chat", "round over", ircconn.SayOptions{})
		if err != nil || len(sent) != 1 || sent[0].Nick != want || !slices.Contains(server.Members("#chat"), want) {
			t.Fatalf("round %d: after both changes the line went out as %+v (%v) with %v in the channel, want %s", round, sent, err, server.Members("#chat"), want)
		}
	}
}

func TestAListThatIsStillComingKeepsTheNextOneOut(t *testing.T) {
	server, session, _ := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Join("a", "#busy")
	server.HoldAnswers()
	slow, err := session.List(t.Context(), "", 50)
	if err != nil || slow.Complete || slow.Total != 2 || len(slow.Channels) != 2 {
		t.Fatalf("a list the server did not finish gave %+v (%v), want the channels that arrived, marked unfinished", slow, err)
	}
	_, err = session.List(t.Context(), "#b*", 50)
	if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || !strings.HasPrefix(refused.Reason, "The server is still sending") {
		t.Fatalf("a second list while the first is still coming said %v, want it kept out", err)
	}
	server.ReleaseAnswers()
	if _, err := session.Whois(t.Context(), "zeph"); err != nil {
		t.Fatal(err)
	}
	some, err := session.List(t.Context(), "#b*", 50)
	if err != nil || !some.Complete || some.Total != 1 || some.Channels[0].Name != "#busy" {
		t.Fatalf("a list after the first one ended gave %+v (%v), want only #busy", some, err)
	}
}

func TestAListThatNeverWentOutOrWasCutOffLeavesTheNextOneFree(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := session.List(gone, "", 50); !errors.Is(err, context.Canceled) {
		t.Fatalf("a list that was called off before it went out said %v", err)
	}
	server.HoldAnswers()
	if slow, err := session.List(t.Context(), "", 50); err != nil || slow.Complete || slow.Total != 1 {
		t.Fatalf("the list after one that never went out gave %+v (%v), want the one channel, marked unfinished", slow, err)
	}
	server.DropConnections()
	sink.waitFor(t, "the join after the reconnect", func(lines []ircconn.Line, _ []ircconn.Status) bool { return selfJoins(lines, "#chat") == 2 })
	server.ReleaseAnswers()
	if all, err := session.List(t.Context(), "", 50); err != nil || !all.Complete || all.Total != 1 {
		t.Fatalf("a list on the next connection gave %+v (%v), want the whole list", all, err)
	}
}

func TestAListTheServerRefusesSaysWhyEachTime(t *testing.T) {
	_, session, _ := chatting(t, modern, simnet.Options{ListLimit: 1}, time.Minute)
	if all, err := session.List(t.Context(), "", 50); err != nil || !all.Complete {
		t.Fatalf("the list the server allows gave %+v (%v)", all, err)
	}
	for range 2 {
		_, err := session.List(t.Context(), "", 50)
		if refused, ok := errors.AsType[ircconn.RefusedError](err); !ok || refused.Reason != "Server load is temporarily too heavy. Please wait a while and try again." {
			t.Fatalf("a list past the limit of the server said %v, want the reason the server gave", err)
		}
	}
}

func TestIgnoredPeopleAreNotHeard(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	server.Join("mira", "#chat")
	heard := func() []string {
		var texts []string
		for _, line := range sink.settled(t, session) {
			if line.Kind.Conversational() && (line.Nick == "zeph" || line.Nick == "mira") {
				texts = append(texts, line.Nick+": "+line.Text)
			}
		}
		return texts
	}
	for _, check := range []struct {
		masks []string
		want  []string
	}{
		{[]string{"ZEPH!*@*"}, []string{"mira: hello"}},
		{[]string{"*!*@zeph.sim"}, []string{"mira: hello"}},
		{[]string{"z?ph!*@*.sim", "nobody!*@*"}, []string{"mira: hello"}},
		{[]string{"zep!*@*", "*!*@zeph"}, []string{"zeph: hello", "zeph: psst", "zeph: waves", "mira: hello"}},
		{nil, []string{"zeph: hello", "zeph: psst", "zeph: waves", "mira: hello"}},
	} {
		session.SetIgnored(check.masks)
		before := len(heard())
		server.Say("zeph", "#chat", "hello")
		server.Notice("zeph", "silt", "psst")
		server.Say("zeph", "silt", "\x01ACTION waves\x01")
		server.Say("mira", "#chat", "hello")
		if got := heard()[before:]; !slices.Equal(got, check.want) {
			t.Errorf("ignoring %v let through %v, want %v", check.masks, got, check.want)
		}
	}
}

func TestAMaskNeverHidesTheServerItself(t *testing.T) {
	server, session, sink := chatting(t, modern, simnet.Options{}, time.Minute)
	session.SetIgnored([]string{"sim*!*@*", "*.test!*@*"})
	server.Notice("simone", "silt", "hello from simone")
	server.Notice("sim.blabbrr.test", "silt", "maintenance at noon")
	sink.waitFor(t, "the notice from the server", hasLine(func(line ircconn.Line) bool { return line.Text == "maintenance at noon" }))
	if lines := sink.settled(t, session); slices.ContainsFunc(lines, func(line ircconn.Line) bool { return line.Text == "hello from simone" }) {
		t.Fatalf("a person the mask covers was heard: %+v", lines)
	}
}

func TestMasksAreCompletedFromWhatWasTyped(t *testing.T) {
	for _, check := range []struct{ typed, want string }{
		{"zeph", "zeph!*@*"},
		{" zeph ", "zeph!*@*"},
		{"zeph!ident", "zeph!ident@*"},
		{"ident@host.name", "*!ident@host.name"},
		{"*!*@host.name", "*!*@host.name"},
		{"zeph!@", "zeph!*@*"},
		{strings.Repeat("x", 196), strings.Repeat("x", 196) + "!*@*"},
	} {
		if got, valid := ircconn.NormalMask(check.typed); !valid || got != check.want {
			t.Errorf("NormalMask(%q) = %q (%t), want %q", check.typed, got, valid, check.want)
		}
	}
	for _, typed := range []string{"", "two words", "a,b", "two\nlines", "back\rwards", "*", "!", "@", "*!*@*", "?*!*@?", strings.Repeat("x", 197), "ident@" + strings.Repeat("x", 193)} {
		if got, valid := ircconn.NormalMask(typed); valid {
			t.Errorf("NormalMask(%q) = %q, want it refused", typed, got)
		}
	}
}

func TestANoticeYouSendShowsOnceAsANotice(t *testing.T) {
	for _, kind := range []network{modern, echoOnly, plain} {
		t.Run(kind.name, func(t *testing.T) {
			var command atomic.Value
			server, session, sink := chatting(t, kind, simnet.Options{}, time.Minute)
			server.OnHeard(func(said simnet.Heard) { command.Store(said.Command) })
			sent, err := session.Say(t.Context(), "#chat", "heads \x02up\x02", ircconn.SayOptions{Notice: true})
			if err != nil || len(sent) != 1 || sent[0].Kind != domain.KindNotice || sent[0].Text != "heads up" || !sent[0].Self || (sent[0].MsgID != "") != kind.ids {
				t.Fatalf("sent = %+v (%v), want one notice of your own", sent, err)
			}
			if extra := ownTalk(sink.settled(t, session)); len(extra) != 0 {
				t.Fatalf("the server's copy of the notice arrived as another line: %+v", extra)
			}
			if heard := command.Load(); heard != "NOTICE" {
				t.Fatalf("the line went to the server as %v, want a NOTICE", heard)
			}
		})
	}
}
