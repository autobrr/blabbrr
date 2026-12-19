package ircserver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// notices returns the ACCOUNT, AWAY and CHGHOST lines among lines, each as
// its source, command and parameters.
func notices(lines []ircmsg.Message) []string {
	var found []string
	for _, line := range lines {
		switch line.Command {
		case "ACCOUNT", "AWAY", "CHGHOST":
			found = append(found, strings.Join(append([]string{line.Source, line.Command}, line.Params...), " "))
		}
	}
	return found
}

// upTo reads until a PRIVMSG with text and returns it with every line before
// it. Lines reach a client in the order the network sent them, so everything
// the network sent earlier is among them.
func (c *ircClient) upTo(text string) (ircmsg.Message, []ircmsg.Message) {
	c.t.Helper()
	return c.expect("the line "+text, func(message ircmsg.Message) bool { return message.Command == "PRIVMSG" && last(message) == text })
}

func TestAccountAwayAndHostChangesReachOnlyTheClientsThatAskedForThem(t *testing.T) {
	w := startWorld(t, testLimits)
	w.network.Join("zeph", "#lounge")
	w.waitFor(t, "zeph's join", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Kind == domain.KindJoin && appended.Message.Nick == "zeph"
	})

	account := "zeph!zeph@zeph.sim ACCOUNT "
	away := "zeph!zeph@zeph.sim AWAY"
	host := "zeph!zeph@zeph.sim CHGHOST z cloak.example"
	ownHost := "reader!reader@reader.sim CHGHOST r home.example"
	clients := []struct {
		name  string
		caps  []string
		wants []string
	}{
		{"halloy", []string{"account-notify", "away-notify", "chghost", "extended-join", "server-time"}, []string{account + "zephacct", account + "*", away + " out for lunch", away, host, ownHost}},
		// A second client with the same capabilities gets the same lines.
		{"goguma", []string{"account-notify", "away-notify", "chghost", "extended-join", "server-time"}, []string{account + "zephacct", account + "*", away + " out for lunch", away, host, ownHost}},
		{"accounts", []string{"account-notify"}, []string{account + "zephacct", account + "*"}},
		{"aways", []string{"away-notify"}, []string{away + " out for lunch", away}},
		{"hosts", []string{"chghost"}, []string{host, ownHost}},
		{"irssi", nil, nil},
	}
	attached := make([]*ircClient, len(clients))
	for index, each := range clients {
		attached[index] = w.dial(t, each.name)
		attached[index].signInSASL("silt", w.token, each.caps...)
		attached[index].sync("ready")
	}

	w.network.AccountNotify("zeph", "zephacct")
	w.network.AccountNotify("zeph", "")
	w.network.AwayNotify("zeph", "out for lunch")
	w.network.AwayNotify("zeph", "")
	w.network.ChangeHost("zeph", "z", "cloak.example")
	w.network.ChangeHost("reader", "r", "home.example")
	w.network.Say("zeph", "#lounge", "from the cloak")

	for index, each := range clients {
		client := attached[index]
		marker, before := client.upTo("from the cloak")
		if got := notices(before); !slices.Equal(got, each.wants) {
			t.Errorf("%s with %v got the notices %q, want %q", each.name, each.caps, got, each.wants)
		}
		// Whatever the client asked for, later lines come from the new host.
		if marker.Source != "zeph!z@cloak.example" {
			t.Errorf("%s got the line after the host change from %s", each.name, marker.Source)
		}
		timed := slices.Contains(each.caps, "server-time")
		for _, line := range before {
			if len(notices([]ircmsg.Message{line})) == 0 {
				continue
			}
			if present, _ := line.GetTag("time"); present != timed || len(line.AllTags()) > 1 {
				t.Errorf("%s with %v got the notice %s, want a time tag only with server-time", each.name, each.caps, render([]ircmsg.Message{line}))
			}
		}
	}

	// The person's own new host shows in the client's own lines from then
	// on, also for a client that never asked for chghost.
	irssi := attached[len(attached)-1]
	irssi.send("NICK reader2")
	for index, each := range clients {
		if nick := attached[index].expectCommand("NICK"); nick.Source != "reader!r@home.example" || last(nick) != "reader2" {
			t.Errorf("%s got its own nick change as %s", each.name, render([]ircmsg.Message{nick}))
		}
	}
	// A client that attaches afterwards starts from the new hosts.
	late := w.dial(t, "late")
	late.signInSASL("silt", w.token, "userhost-in-names", "chghost", "account-notify", "away-notify")
	if join := late.expectCommand("JOIN"); join.Source != "reader2!r@home.example" {
		t.Fatalf("a client that attached later joined as %s", join.Source)
	}
	if names := strings.Fields(last(late.expectCommand("353"))); !slices.Contains(names, "zeph!z@cloak.example") || !slices.Contains(names, "reader2!r@home.example") {
		t.Fatalf("a client that attached later got the names %v", names)
	}
	if got := notices(late.sync("caught up")); got != nil {
		t.Fatalf("a client that attached later got the old notices %q again", got)
	}
}

func TestExtendedJoinAddsTheAccountAndRealNameOnlyForClientsThatAskedForIt(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{LabelAll: true, Accounts: map[string]string{"cleo": "hunter2"}})
	ctx := t.Context()
	// A second network, where the person registers with a real name and
	// signs in to an account.
	second, err := w.chat.AddNetwork(ctx, domain.NetworkConfig{
		Name: "second", Address: w.network.Addr(), Nick: "cleo", Realname: "Cleo Reader", Account: "cleo",
		Channels: []domain.ChannelConfig{{Name: "#lounge"}}, Secrets: domain.NetworkSecrets{AccountPassword: "hunter2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "cleo joining #lounge", func() bool {
		buffer, err := w.store.Reader().BufferNamed(ctx, second.ID, "#lounge")
		if err != nil {
			return false
		}
		members, listed, err := w.chat.Roster(ctx, buffer.ID)
		return err == nil && listed && slices.ContainsFunc(members, func(member domain.Member) bool { return member.Nick == "cleo" })
	})

	joinOf := func(client *ircClient, nick, channel string) []string {
		t.Helper()
		join, _ := client.expect(nick+"'s JOIN of "+channel, func(message ircmsg.Message) bool {
			return message.Command == "JOIN" && message.Nick() == nick && message.Params[0] == channel
		})
		return join.Params
	}
	check := func(client *ircClient, what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s got %s as JOIN %q, want %q", client.name, what, got, want)
		}
	}

	// The JOINs that bring a client up to date name the person's own
	// account and real name, or * and the nick when the network has none.
	modern := w.dial(t, "halloy")
	modern.signInSASL("silt/second", w.token, "extended-join")
	check(modern, "its own replayed JOIN", joinOf(modern, "cleo", "#lounge"), "#lounge", "cleo", "Cleo Reader")
	legacy := w.dial(t, "irssi")
	legacy.signInPass("silt/second", password)
	check(legacy, "its own replayed JOIN", joinOf(legacy, "cleo", "#lounge"), "#lounge")
	nameless := w.dial(t, "senpai")
	nameless.signInSASL("silt/simnet", w.token, "extended-join")
	check(nameless, "its own replayed JOIN", joinOf(nameless, "reader", "#lounge"), "#lounge", "*", "reader")
	modern.sync("ready")
	legacy.sync("ready")

	// Other people's JOINs carry what the network said of them.
	w.network.SetRealname("mira", "Mira of Simnet")
	w.network.SignIn("mira", "miraacct")
	w.network.Join("mira", "#lounge")
	w.network.Join("anon", "#lounge")
	check(modern, "a signed-in JOIN", joinOf(modern, "mira", "#lounge"), "#lounge", "miraacct", "Mira of Simnet")
	check(modern, "a signed-out JOIN", joinOf(modern, "anon", "#lounge"), "#lounge", "*", "anon")
	check(legacy, "a signed-in JOIN", joinOf(legacy, "mira", "#lounge"), "#lounge")
	check(legacy, "a signed-out JOIN", joinOf(legacy, "anon", "#lounge"), "#lounge")

	// The person's own JOIN reaches every client in the form it asked for.
	legacy.send("JOIN #elsewhere")
	check(modern, "its own live JOIN", joinOf(modern, "cleo", "#elsewhere"), "#elsewhere", "cleo", "Cleo Reader")
	check(legacy, "its own live JOIN", joinOf(legacy, "cleo", "#elsewhere"), "#elsewhere")

	// A capability asked for after signing in counts from then on.
	legacy.send("CAP REQ :extended-join")
	if ack := legacy.expectCommand("CAP"); ack.Params[1] != "ACK" {
		t.Fatalf("a late CAP REQ answered %s", render([]ircmsg.Message{ack}))
	}
	w.network.Join("late", "#lounge")
	check(legacy, "a JOIN after asking", joinOf(legacy, "late", "#lounge"), "#lounge", "*", "late")
	legacy.send("CAP REQ :-extended-join")
	legacy.expectCommand("CAP")
	w.network.Join("later", "#lounge")
	check(legacy, "a JOIN after giving it up", joinOf(legacy, "later", "#lounge"), "#lounge")

	// History keeps the account of a JOIN. The nick stands in for the real
	// name, which is not kept.
	playback := w.dial(t, "goguma")
	playback.signInSASL("silt/second", w.token, "extended-join", "draft/chathistory", "draft/event-playback", "batch")
	playback.send("CHATHISTORY LATEST #lounge * 20")
	_, lines := playback.readBatch("chathistory")
	stored := slices.IndexFunc(lines, func(line ircmsg.Message) bool { return line.Command == "JOIN" && line.Nick() == "mira" })
	if stored < 0 {
		t.Fatalf("the history lacks mira's JOIN: %s", render(lines))
	}
	check(playback, "a stored JOIN", lines[stored].Params, "#lounge", "miraacct", "mira")
	plain := w.dial(t, "weechat")
	plain.signInSASL("silt/second", w.token, "draft/chathistory", "draft/event-playback", "batch")
	plain.send("CHATHISTORY LATEST #lounge * 20")
	_, lines = plain.readBatch("chathistory")
	for _, line := range lines {
		if line.Command == "JOIN" && len(line.Params) != 1 {
			t.Errorf("a client without extended-join got the stored %s", render([]ircmsg.Message{line}))
		}
	}
}

// A network without extended-join says nothing of accounts and real names,
// so a client that asked for it gets * and the nick.
func TestExtendedJoinFallsBackWhenTheNetworkSendsPlainJoins(t *testing.T) {
	w := startWorldOn(t, testLimits, simnet.Options{LabelAll: true, Lacks: []string{"extended-join", "account-notify", "away-notify", "chghost"}})
	client := w.dial(t, "halloy")
	client.signInSASL("silt", w.token, "extended-join", "account-notify", "away-notify", "chghost")
	if join := client.expectCommand("JOIN"); !slices.Equal(join.Params, []string{"#lounge", "*", "reader"}) {
		t.Fatalf("the replayed JOIN is %s", render([]ircmsg.Message{join}))
	}
	client.sync("ready")
	w.network.SignIn("zeph", "zephacct")
	w.network.Join("zeph", "#lounge")
	if join := client.expectCommand("JOIN"); join.Source != "zeph!zeph@zeph.sim" || !slices.Equal(join.Params, []string{"#lounge", "*", "zeph"}) {
		t.Fatalf("a plain JOIN from the network went out as %s", render([]ircmsg.Message{join}))
	}
}

// personClient is an attached client in #lounge on network 3 whose queued
// lines the test reads.
func personClient(t *testing.T, enabled ...string) *attached {
	t.Helper()
	c := fakeClient(t, enabled...)
	c.nick = "reader"
	return &attached{
		c:         c,
		tagPrefix: "irc-test-",
		network:   domain.NetworkStatus{ID: 3},
		watch:     &networkWatch{c: c},
		selfUser:  "reader@reader.sim",
		buffers:   make(map[domain.BufferID]domain.Buffer),
		joined:    map[string]string{"#lounge": "#lounge"},
		pending:   make(map[domain.BufferID]time.Time),
	}
}

func TestPersonChangesNeedASharedChannelOnTheClientsOwnNetwork(t *testing.T) {
	everything := []string{"account-notify", "away-notify", "chghost", "server-time"}
	at := domain.UnixMilli(time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC).UnixMilli())
	zeph := func(change domain.PersonChange) domain.PersonChange {
		change.Nick, change.User, change.Time = "zeph", "zeph@zeph.sim", at
		return change
	}
	for _, test := range []struct {
		name    string
		network domain.NetworkID
		change  domain.PersonChange
		want    string
	}{
		{"a sign-in", 3, zeph(domain.PersonChange{Kind: domain.PersonAccount, Account: "zephacct", Channels: []string{"#lounge"}}), "@time=2026-03-04T05:06:07.000Z :zeph!zeph@zeph.sim ACCOUNT zephacct"},
		{"a sign-out", 3, zeph(domain.PersonChange{Kind: domain.PersonAccount, Channels: []string{"#lounge"}}), "@time=2026-03-04T05:06:07.000Z :zeph!zeph@zeph.sim ACCOUNT *"},
		{"going away", 3, zeph(domain.PersonChange{Kind: domain.PersonAway, Away: "out for lunch", Channels: []string{"#lounge"}}), "@time=2026-03-04T05:06:07.000Z :zeph!zeph@zeph.sim AWAY :out for lunch"},
		{"coming back", 3, zeph(domain.PersonChange{Kind: domain.PersonAway, Channels: []string{"#lounge"}}), "@time=2026-03-04T05:06:07.000Z :zeph!zeph@zeph.sim AWAY"},
		{"a new host", 3, zeph(domain.PersonChange{Kind: domain.PersonHost, Ident: "z", Host: "cloak.example", Channels: []string{"#lounge"}}), "@time=2026-03-04T05:06:07.000Z :zeph!zeph@zeph.sim CHGHOST z cloak.example"},
		{"a channel named in another case", 3, zeph(domain.PersonChange{Kind: domain.PersonAway, Away: "gone", Channels: []string{"#elsewhere", "#LOUNGE"}}), "@time=2026-03-04T05:06:07.000Z :zeph!zeph@zeph.sim AWAY gone"},
		{"only a channel the client is not in", 3, zeph(domain.PersonChange{Kind: domain.PersonAway, Away: "gone", Channels: []string{"#elsewhere"}}), ""},
		{"no channel at all", 3, zeph(domain.PersonChange{Kind: domain.PersonAccount, Account: "zephacct"}), ""},
		{"another network of the same user", 4, zeph(domain.PersonChange{Kind: domain.PersonHost, Ident: "z", Host: "cloak.example", Channels: []string{"#lounge"}}), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := personClient(t, everything...)
			if !a.event(domain.PersonChanged{Network: test.network, Change: test.change}) {
				t.Fatal("the client was dropped")
			}
			var got string
			if lines := queued(t, a.c); len(lines) > 0 {
				got = strings.Trim(render(lines), "[]")
			}
			if got != test.want {
				t.Fatalf("the client got %q, want %q", got, test.want)
			}
			// A client that asked for nothing gets nothing.
			plain := personClient(t)
			plain.event(domain.PersonChanged{Network: test.network, Change: test.change})
			if lines := queued(t, plain.c); len(lines) > 0 {
				t.Fatalf("a client without the capability got %s", render(lines))
			}
		})
	}
}

func TestThePersonsOwnHostChangeUpdatesTheClientsOwnLines(t *testing.T) {
	lounge := domain.Buffer{ID: 1, Network: 3, Kind: domain.BufferChannel, Name: "#lounge"}
	own := func(change domain.PersonChange) domain.Event {
		change.Nick, change.User, change.Self = "reader", "reader@reader.sim", true
		return domain.PersonChanged{Network: 3, Change: change}
	}
	for _, enabled := range [][]string{{"chghost", "account-notify", "extended-join"}, {"extended-join"}} {
		a := personClient(t, enabled...)
		a.buffers[lounge.ID] = lounge
		// The person is in no channel with themselves by name, and the
		// change still counts.
		a.event(own(domain.PersonChange{Kind: domain.PersonHost, Ident: "r", Host: "home.example"}))
		a.event(own(domain.PersonChange{Kind: domain.PersonAccount, Account: "readeracct"}))
		a.message(domain.Message{Buffer: lounge.ID, Kind: domain.KindMessage, Nick: "reader", Text: "mine", Self: true}, lounge)
		a.message(domain.Message{Buffer: lounge.ID, Kind: domain.KindJoin, Nick: "reader", Self: true}, domain.Buffer{ID: 2, Network: 3, Kind: domain.BufferChannel, Name: "#second"})
		lines := queued(t, a.c)
		asked := slices.Contains(enabled, "chghost")
		if got, want := notices(lines), []string{"reader!reader@reader.sim CHGHOST r home.example", "reader!reader@reader.sim ACCOUNT readeracct"}; asked && !slices.Equal(got, want) || !asked && got != nil {
			t.Fatalf("a client with %v got the notices %q", enabled, got)
		}
		speech, join := lines[len(lines)-2], lines[len(lines)-1]
		if speech.Source != "reader!r@home.example" || last(speech) != "mine" {
			t.Fatalf("a client with %v got its own line as %s", enabled, render([]ircmsg.Message{speech}))
		}
		// The JOIN came without an account, and a sign-in reported
		// elsewhere does not give it one.
		if join.Source != "reader!r@home.example" || !slices.Equal(join.Params, []string{"#second", "*", "reader"}) {
			t.Fatalf("a client with %v got its own JOIN as %s", enabled, render([]ircmsg.Message{join}))
		}
	}
}

// Two users on one network each hear of the people in their own channels,
// and of nobody the other user alone shares a channel with.
func TestEndToEndPersonChangesStayWithTheUserWhoSharesTheChannel(t *testing.T) {
	s := startSite(t)
	ada, bryn := s.ada, s.bryn
	s.network.Join("zeph", "#lounge")
	s.network.Join("quill", "#ada-only")
	s.network.Join("brook", "#bryn-only")
	caps := []string{"account-notify", "away-notify", "chghost", "extended-join", "server-time"}
	adaIRC := s.dial(t, "senpai")
	adaIRC.leak = bryn.secrets.inIRC
	adaIRC.signInSASL("ada", ada.password, caps...)
	adaIRC.sync("ready")
	brynIRC := s.dial(t, "weechat")
	brynIRC.leak = ada.secrets.inIRC
	brynIRC.signInSASL("bryn/bnet", bryn.password, caps...)
	brynIRC.sync("ready")

	s.network.AwayNotify("quill", "a secret for ada")
	s.network.AccountNotify("quill", "quillacct")
	s.network.ChangeHost("quill", "q", "ada.example")
	s.network.AwayNotify("brook", "a secret for bryn")
	s.network.AccountNotify("brook", "brookacct")
	s.network.ChangeHost("brook", "b", "bryn.example")
	s.network.AwayNotify("zeph", "shared lunch")
	s.network.ChangeHost("ada", "a", "home.example")
	s.network.Say("zeph", "#lounge", "the end")

	shared := []string{"zeph!zeph@zeph.sim AWAY shared lunch", "ada!ada@ada.sim CHGHOST a home.example"}
	for _, tc := range []struct {
		client *ircClient
		want   []string
	}{
		{adaIRC, append([]string{"quill!quill@quill.sim AWAY a secret for ada", "quill!quill@quill.sim ACCOUNT quillacct", "quill!quill@quill.sim CHGHOST q ada.example"}, shared...)},
		{brynIRC, append([]string{"brook!brook@brook.sim AWAY a secret for bryn", "brook!brook@brook.sim ACCOUNT brookacct", "brook!brook@brook.sim CHGHOST b bryn.example"}, shared...)},
	} {
		_, before := tc.client.upTo("the end")
		if got := notices(before); !slices.Equal(got, tc.want) {
			t.Errorf("%s got the notices %q, want %q", tc.client.name, got, tc.want)
		}
	}

	// A JOIN in one user's channel reaches that user's client alone, with
	// the account and real name.
	s.network.SetRealname("mole", "Mole of Simnet")
	s.network.SignIn("mole", "moleacct")
	s.network.Join("mole", "#ada-only")
	s.network.Say("zeph", "#lounge", "after the join")
	_, before := adaIRC.upTo("after the join")
	if !has(before, "JOIN", func(join ircmsg.Message) bool {
		return join.Nick() == "mole" && slices.Equal(join.Params, []string{"#ada-only", "moleacct", "Mole of Simnet"})
	}) {
		t.Fatalf("ada's client did not get mole's JOIN: %s", render(before))
	}
	if _, before := brynIRC.upTo("after the join"); has(before, "JOIN", nil) {
		t.Fatalf("bryn's client got a JOIN from ada's channel: %s", render(before))
	}
}

// The person's own JOIN goes out with the account and real name it came
// with, from history and live alike, whatever the network said of them since.
func TestThePersonsOwnJoinGoesOutAsItCame(t *testing.T) {
	lounge := domain.Buffer{ID: 1, Network: 3, Kind: domain.BufferChannel, Name: "#lounge"}
	for _, test := range []struct {
		name   string
		origin domain.Origin
		want   []string
	}{
		{"a plain JOIN", domain.Origin{User: "reader@reader.sim"}, []string{"#lounge", "*", "reader"}},
		{"a signed-in JOIN", domain.Origin{User: "reader@reader.sim", Account: "oldacct", Realname: "Reader Then"}, []string{"#lounge", "oldacct", "Reader Then"}},
		{"a signed-out JOIN", domain.Origin{User: "reader@reader.sim", Realname: "Reader Then"}, []string{"#lounge", "*", "Reader Then"}},
		{"a JOIN with an empty real name", domain.Origin{User: "reader@reader.sim", Account: "oldacct"}, []string{"#lounge", "oldacct", "reader"}},
	} {
		a := personClient(t, "extended-join", "account-tag", "account-notify")
		a.buffers[lounge.ID] = lounge
		delete(a.joined, "#lounge")
		// The person signs in to another account after the JOIN was sent.
		a.event(domain.PersonChanged{Network: 3, Change: domain.PersonChange{Kind: domain.PersonAccount, Nick: "reader", Account: "neweracct", Self: true}})
		queued(t, a.c)
		join := domain.Message{ID: 9, Buffer: lounge.ID, Kind: domain.KindJoin, Nick: "reader", Self: true, Origin: test.origin}
		stored, ok := a.render(join, lounge)
		a.message(join, lounge)
		live := queued(t, a.c)
		if !ok || len(live) != 1 {
			t.Fatalf("%s went out as %s", test.name, render(live))
		}
		for from, line := range map[string]ircmsg.Message{"history": stored, "the network": live[0]} {
			if !slices.Equal(line.Params, test.want) || line.HasTag("account") != (test.origin.Account != "") {
				t.Errorf("%s from %s went out as %s, want JOIN %q", test.name, from, render([]ircmsg.Message{line}), test.want)
			}
		}
	}
}

// The client's own prefix belongs to one network connection. The next
// connection brings its own with the person's JOIN.
func TestTheClientsOwnPrefixEndsWithTheNetworkConnection(t *testing.T) {
	lounge := domain.Buffer{ID: 1, Network: 3, Kind: domain.BufferChannel, Name: "#lounge"}
	a := personClient(t, "extended-join")
	a.buffers[lounge.ID] = lounge
	a.phase, a.markers = domain.PhaseReady, make(map[string]*marker)
	a.event(domain.PersonChanged{Network: 3, Change: domain.PersonChange{Kind: domain.PersonHost, Nick: "reader", User: "reader@reader.sim", Ident: "r", Host: "home.example", Self: true}})
	command := func(lines []ircmsg.Message, name string) ircmsg.Message {
		t.Helper()
		index := slices.IndexFunc(lines, func(line ircmsg.Message) bool { return line.Command == name })
		if index < 0 {
			t.Fatalf("no %s in %s", name, render(lines))
		}
		return lines[index]
	}

	// The PART that ends the connection still comes from the prefix it had.
	a.networkChanged(domain.NetworkStatus{ID: 3, Nick: "reader", Phase: domain.PhaseWaiting})
	if part := command(queued(t, a.c), "PART"); part.Source != "reader!r@home.example" {
		t.Fatalf("the PART came from %q", part.Source)
	}

	// Until the network says who the person is now, nothing claims the old
	// host.
	a.networkChanged(domain.NetworkStatus{ID: 3, Nick: "reader_", Phase: domain.PhaseJoining})
	if nick := command(queued(t, a.c), "NICK"); nick.Source != "reader" {
		t.Fatalf("before the next JOIN the NICK came from %q", nick.Source)
	}

	join := domain.Message{ID: 9, Buffer: lounge.ID, Kind: domain.KindJoin, Nick: "reader_", Self: true, Origin: domain.Origin{User: "reader@elsewhere.example"}}
	// History reads the same line and leaves the prefix alone.
	if _, ok := a.render(join, lounge); !ok {
		t.Fatal("the JOIN did not render")
	}
	if got := a.selfSource("reader_"); got != "reader_" {
		t.Fatalf("rendering history set the prefix to %q", got)
	}
	a.message(join, lounge)
	a.networkChanged(domain.NetworkStatus{ID: 3, Nick: "reader", Phase: domain.PhaseReady})
	if nick := command(queued(t, a.c), "NICK"); nick.Source != "reader_!reader@elsewhere.example" {
		t.Fatalf("after the next JOIN the NICK came from %q", nick.Source)
	}
}
