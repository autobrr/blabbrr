package bouncer

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestTheComposerUnderstandsTheCommandsOfAChatClient(t *testing.T) {
	channel := domain.Buffer{Name: "#lounge", Kind: domain.BufferChannel}
	server := domain.Buffer{Name: domain.ServerBufferName, Kind: domain.BufferServer}
	private := domain.Buffer{Name: "mira", Kind: domain.BufferQuery}
	for _, check := range []struct {
		text   string
		buffer domain.Buffer
		want   command
	}{
		{"hello there", channel, command{kind: commandSay, target: "#lounge", text: "hello there"}},
		{"//slash at the start", channel, command{kind: commandSay, target: "#lounge", text: "/slash at the start"}},
		{"/me waves", channel, command{kind: commandAction, target: "#lounge", text: "waves"}},
		{"/msg NickServ  help  register", server, command{kind: commandMessage, target: "NickServ", text: "help  register"}},
		{"/query zeph hi", channel, command{kind: commandMessage, target: "zeph", text: "hi", opens: true}},
		{"/join #redacted", server, command{kind: commandJoin, target: "#redacted"}},
		{"/join beyondhd s3cret", server, command{kind: commandJoin, target: "#beyondhd", key: "s3cret"}},
		{"/join #ops,#help s3cret,hunter2", server, command{kind: commandJoin, target: "#ops,#help", key: "s3cret,hunter2"}},
		{"/join #ops, #help s3cret", server, command{kind: commandJoin, target: "#ops,#help", key: "s3cret"}},
		{"/join #ops, #help s3cret, hunter2", server, command{kind: commandJoin, target: "#ops,#help", key: "s3cret, hunter2"}},
		{"/join ops,help s3cret", server, command{kind: commandJoin, target: "#ops,#help", key: "s3cret"}},
		{"/join #ops,", server, command{kind: commandJoin, target: "#ops"}},
		{"/join #ops,,#help s3cret,,hunter2", server, command{kind: commandJoin, target: "#ops,,#help", key: "s3cret,,hunter2"}},
		{"/part #ops, #help see you", server, command{kind: commandPart, target: "#ops,#help", text: "see you"}},
		{"/part #ops, bye", server, command{kind: commandPart, target: "#ops", text: "bye"}},
		{"/part", channel, command{kind: commandPart, target: "#lounge", here: true}},
		{"/part see you later", channel, command{kind: commandPart, target: "#lounge", text: "see you later", here: true}},
		{"/part #help bye", server, command{kind: commandPart, target: "#help", text: "bye"}},
		{"/quote MODE silt +B", server, command{kind: commandQuote, text: "MODE silt +B"}},
		{"/RAW WHOIS zeph", server, command{kind: commandQuote, text: "WHOIS zeph"}},
		{"/notice #lounge  heads  up", server, command{kind: commandNotice, target: "#lounge", text: "heads  up"}},
		{"/nick wanderer", channel, command{kind: commandNick, target: "wanderer"}},
		{"/whois zeph", channel, command{kind: commandWhois, target: "zeph"}},
		{"/whois zeph zeph", server, command{kind: commandWhois, target: "zeph"}},
		{"/whois", private, command{kind: commandWhois, target: "mira"}},
		{"/away", channel, command{kind: commandAway, text: "Away"}},
		{"/away back at  five", channel, command{kind: commandAway, text: "back at  five"}},
		{"/away " + strings.Repeat("z", 300), channel, command{kind: commandAway, text: strings.Repeat("z", 300)}},
		{"/nick " + strings.Repeat("n", 64), channel, command{kind: commandNick, target: strings.Repeat("n", 64)}},
		{"/back", server, command{kind: commandAway}},
		{"/ignore", channel, command{kind: commandIgnore}},
		{"/ignore troll", channel, command{kind: commandIgnore, target: "troll!*@*"}},
		{"/IGNORE *!*@host.example", server, command{kind: commandIgnore, target: "*!*@host.example"}},
		{"/unignore troll", channel, command{kind: commandUnignore, target: "troll!*@*"}},
		{"/UnIgnore troll", channel, command{kind: commandUnignore, target: "troll!*@*"}},
		{"/list", channel, command{kind: commandList}},
		{"/list *linux*", server, command{kind: commandList, text: "*linux*"}},
		{"/mode +m", channel, command{kind: commandModerate, target: "#lounge", action: moderation.Action{Kind: moderation.Moderated, On: true}}},
		{"/mode #help -i", server, command{kind: commandModerate, target: "#help", action: moderation.Action{Kind: moderation.InviteOnly}}},
		{"/mode +k hunter2", channel, command{kind: commandModerate, target: "#lounge", action: moderation.Action{Kind: moderation.Key, On: true, Text: "hunter2"}}},
		{"/mode +l 50", channel, command{kind: commandModerate, target: "#lounge", action: moderation.Action{Kind: moderation.Limit, On: true, Text: "50"}}},
		{"/mode -b *!*@troll.example", channel, command{kind: commandModerate, target: "#lounge", action: moderation.Action{Kind: moderation.Unban, Mask: "*!*@troll.example"}}},
		{"/mode reader  +x", channel, command{kind: commandQuote, text: "MODE reader +x"}},
		{"/mode reader -i", server, command{kind: commandQuote, text: "MODE reader -i"}},
		{"/mode +o zeph", channel, command{kind: commandModerate, target: "#lounge", action: moderation.Action{Kind: moderation.Op, Nick: "zeph"}}},
		{"/mode -e $a:friend", channel, command{kind: commandModerate, target: "#lounge", action: moderation.Action{Kind: moderation.Unexempt, Mask: "$a:friend"}}},
	} {
		got, err := parseCommand(check.text, check.buffer)
		if err != nil || got != check.want {
			t.Errorf("%q in %s gave %+v (%v), want %+v", check.text, check.buffer.Name, got, err, check.want)
		}
	}
}

func TestTheComposerRefusesWhatItCannotSend(t *testing.T) {
	channel := domain.Buffer{Name: "#lounge", Kind: domain.BufferChannel}
	server := domain.Buffer{Name: domain.ServerBufferName, Kind: domain.BufferServer}
	for _, check := range []struct {
		text   string
		buffer domain.Buffer
		want   error
	}{
		{"hello server", server, ErrNotSendable},
		{"/me waves", server, ErrInvalid},
		{"/me", channel, ErrInvalid},
		{"/msg NickServ", server, ErrInvalid},
		{"/msg NickServ,ChanServ identify hunter2", server, ErrInvalid},
		{"/query zeph,mira hi", channel, ErrInvalid},
		{"/join", server, ErrInvalid},
		{"/join ,", server, ErrInvalid},
		{"/join ops, help", server, ErrInvalid},
		{"/join #ops, #help, s3cret", server, ErrInvalid},
		{"/part", server, ErrInvalid},
		{"/quote", server, ErrInvalid},
		{"/", channel, ErrInvalid},
		{"/notice zeph", channel, ErrInvalid},
		{"/notice", channel, ErrInvalid},
		{"/notice zeph,mira hi", channel, ErrInvalid},
		{"/nick", channel, ErrInvalid},
		{"/nick two words", channel, ErrInvalid},
		{"/nick a,b", channel, ErrInvalid},
		{"/whois", channel, ErrInvalid},
		{"/whois", server, ErrInvalid},
		{"/whois a,b", channel, ErrInvalid},
		{"/whois *", channel, ErrInvalid},
		{"/unignore", channel, ErrInvalid},
		{"/ignore two words", channel, ErrInvalid},
		{"/ignore a,b", channel, ErrInvalid},
		{"/list #a #b", channel, ErrInvalid},
		{"/list #a\n#b", channel, ErrInvalid},
		{"/away back at\nfive", channel, ErrInvalid},
		{"/away " + strings.Repeat("z", 301), channel, ErrInvalid},
		{"/nick " + strings.Repeat("n", 65), channel, ErrInvalid},
		{"/nick new\nNICK other", channel, ErrInvalid},
		{"/whois zeph\nQUIT", channel, ErrInvalid},
		{"/nick new\nother", channel, ErrInvalid},
		{"/whois " + strings.Repeat("n", 65), channel, ErrInvalid},
		{"/list " + strings.Repeat("#", 65), channel, ErrInvalid},
		{"/ignore *", channel, ErrInvalid},
		{"/ignore *!*@*", channel, ErrInvalid},
		{"/mode", channel, ErrInvalid},
		{"/mode +mi", channel, ErrInvalid},
		{"/mode +x", channel, ErrInvalid},
		{"/mode +e friend", channel, ErrInvalid},
		{"/mode reader", channel, ErrInvalid},
		{"/mode +m", server, ErrInvalid},
	} {
		if _, err := parseCommand(check.text, check.buffer); !errors.Is(err, check.want) {
			t.Errorf("%q in %s gave %v, want %v", check.text, check.buffer.Name, err, check.want)
		}
	}
}

func TestAPasswordSentToABotIsNotKeptInTheHistory(t *testing.T) {
	for _, check := range []struct{ text, want string }{
		{"IDENTIFY silt hunter2", "IDENTIFY ••••••"},
		{"identify irckey123", "identify ••••••"},
		{"register hunter2 me@x.y", "register ••••••"},
		{"help register", "help register"},
		{"identify", "identify"},
		{"enter #red silt key123", "enter #red silt key123"},
	} {
		if got := withoutSecrets(check.text); got != check.want {
			t.Errorf("withoutSecrets(%q) = %q, want %q", check.text, got, check.want)
		}
	}
}

func TestSeveralChannelsInOneCommandAreSeparateRooms(t *testing.T) {
	c := startChat(t)
	before := c.savedChannels(t)
	joined := c.command(t, c.status, "/join #ops,,help s3cret,, hunter2")
	ops, help := c.bufferNamed(t, "#ops"), c.bufferNamed(t, "#help")
	if joined.Opened != ops.ID {
		t.Errorf("opened room %d, want #ops (%d)", joined.Opened, ops.ID)
	}
	if got, want := c.savedChannels(t), append(slices.Clone(before), "#ops", "#help"); !slices.Equal(got, want) {
		t.Errorf("saved %q, want %q", got, want)
	}
	networks, err := c.bouncer.store.Networks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if keys := networks[0].Config.Secrets.ChannelKeys; keys["#ops"] != "s3cret" || keys["#help"] != "hunter2" {
		t.Errorf("the keys went to the wrong channels: %v", keys)
	}

	c.command(t, c.status, "/part #ops, #help see you")
	if got := c.savedChannels(t); !slices.Equal(got, before) {
		t.Errorf("saved %q after leaving both, want %q", got, before)
	}
	for _, room := range []domain.Buffer{ops, help} {
		if left := c.bufferNamed(t, room.Name); !left.Closed {
			t.Errorf("%s is still open", room.Name)
		}
	}
}

func TestAnUnclearJoinListKeepsTheSavedKeyAndJoinsNothing(t *testing.T) {
	var mu guard.Mutex
	var joins []string
	c := startChatOn(t, simnet.Options{Received: func(line string) {
		if words := strings.Fields(line); len(words) > 1 && words[0] == "JOIN" {
			mu.Lock()
			defer mu.Unlock()
			joins = append(joins, words[1])
		}
	}})
	c.command(t, c.status, "/join ops original")
	c.waitFor(t, "own JOIN of #ops", ownLine(domain.KindJoin, c.bufferNamed(t, "#ops").ID))
	saved := c.savedChannels(t)
	mu.Lock()
	sent := slices.Clone(joins)
	mu.Unlock()

	request := SendRequest{Buffer: c.status, Text: "/join ops, help", ClientTag: "unclear"}
	if _, err := c.bouncer.Send(t.Context(), request); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unclear list got %v, want a refusal", err)
	}
	c.command(t, c.status, "/whois reader")
	networks, err := c.bouncer.store.Networks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if key := networks[0].Config.Secrets.ChannelKeys["#ops"]; key != "original" {
		t.Errorf("the key of #ops became %q", key)
	}
	if got := c.savedChannels(t); !slices.Equal(got, saved) {
		t.Errorf("saved %q, want %q", got, saved)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(joins, sent) {
		t.Errorf("sent JOIN for %q, want %q", joins, sent)
	}
}

func TestLeavingSeveralChannelsAsksOnceForAutobrr(t *testing.T) {
	for _, list := range []string{"#ops,#help", "#help,#ops", "#help, #ops,#HELP"} {
		t.Run(list, func(t *testing.T) {
			var mu guard.Mutex
			var parts []string
			c := startChatOn(t, simnet.Options{Received: func(line string) {
				if words := strings.Fields(line); len(words) > 1 && words[0] == "PART" {
					mu.Lock()
					defer mu.Unlock()
					parts = append(parts, words[1])
				}
			}})
			left := func() []string {
				c.command(t, c.status, "/whois reader")
				mu.Lock()
				defer mu.Unlock()
				return slices.Sorted(slices.Values(parts))
			}
			before := c.savedChannels(t)
			c.command(t, c.status, "/join #ops,#help s3cret,hunter2")
			rooms := []domain.Buffer{c.bufferNamed(t, "#ops"), c.bufferNamed(t, "#help")}
			for _, room := range rooms {
				c.waitFor(t, "own JOIN of "+room.Name, ownLine(domain.KindJoin, room.ID))
			}
			networks, err := c.bouncer.store.Networks(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			joined := networks[0].Config
			grant := history.AutobrrGrant{Network: networks[0].ID, Channels: []string{"#ops"}}
			if err := c.bouncer.store.GrantAutobrr(t.Context(), grant, [32]byte{1}, joined); err != nil {
				t.Fatal(err)
			}
			untouched := func(when string) {
				t.Helper()
				networks, err := c.bouncer.store.Networks(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if got := networks[0].Config; !slices.Equal(got.Channels, joined.Channels) || !got.Secrets.Equal(joined.Secrets) {
					t.Errorf("%s changed the saved channels to %v", when, got.Channels)
				}
				for _, room := range rooms {
					if c.bufferNamed(t, room.Name).Closed {
						t.Errorf("%s closed %s", when, room.Name)
					}
				}
				if sent := left(); len(sent) != 0 {
					t.Errorf("%s sent PART for %q", when, sent)
				}
			}
			request := SendRequest{Buffer: c.status, Text: "/part " + list, ClientTag: "leave-both"}
			_, err = c.bouncer.Send(t.Context(), request)
			warning, ok := errors.AsType[*history.AutobrrRevocationError](err)
			if !ok {
				t.Fatalf("leaving a channel autobrr reads got %v, want a warning", err)
			}
			untouched("the warning")
			request.ConfirmAutobrr = "stale"
			if _, err := c.bouncer.Send(t.Context(), request); err == nil {
				t.Error("a stale confirmation was accepted")
			}
			untouched("a stale confirmation")
			request.ConfirmAutobrr = warning.Revision
			if _, err := c.bouncer.Send(t.Context(), request); err != nil {
				t.Fatalf("leaving after confirming: %v", err)
			}
			if got := c.savedChannels(t); !slices.Equal(got, before) {
				t.Errorf("saved %q after leaving both, want %q", got, before)
			}
			for _, room := range rooms {
				if !c.bufferNamed(t, room.Name).Closed {
					t.Errorf("%s is still open", room.Name)
				}
			}
			if got, want := left(), []string{"#help", "#ops"}; !slices.Equal(got, want) {
				t.Errorf("sent PART for %q, want %q", got, want)
			}
		})
	}
}

func TestLeavingChannelsAnOlderServerSavedTogetherKeepsThemGone(t *testing.T) {
	for _, test := range []struct {
		name            string
		inside, granted bool
		text            string
		parts           []string
	}{
		{"no grant", false, false, "/part #help, #ops", []string{"PART #help", "PART #ops"}},
		{"read by autobrr", false, true, "/part #help, #ops", []string{"PART #help", "PART #ops"}},
		{"from their room", true, false, "/part #ops,#help", []string{"PART #ops", "PART #help"}},
		{"from their room, read by autobrr", true, true, "/part #ops,#help", []string{"PART #ops", "PART #help"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			granted := test.granted
			var mu guard.Mutex
			var wire []string
			c := startChatOn(t, simnet.Options{Received: func(line string) {
				if words := strings.Fields(line); len(words) > 1 && (words[0] == "JOIN" || words[0] == "PART") {
					mu.Lock()
					defer mu.Unlock()
					wire = append(wire, words[0]+" "+words[1])
				}
			}})
			sent := func() []string {
				c.command(t, c.status, "/whois reader")
				mu.Lock()
				defer mu.Unlock()
				lines := wire
				wire = nil
				return lines
			}
			ctx := t.Context()
			network := c.network(t)
			together, err := c.bouncer.joinChannel(ctx, network, "#ops,#help", "s3cret,hunter2", false)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"#ops", "#help"} {
				eventually(t, "joining "+name, func() bool { return slices.Contains(c.server.Members(name), "reader") })
			}
			c.command(t, c.status, "/join #kept,#other key1,key2")
			if granted {
				c.command(t, c.status, "/join #ops s3cret")
			}
			networks, err := c.bouncer.store.Networks(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if granted {
				grant := history.AutobrrGrant{Network: network, Channels: []string{"#ops"}}
				if err := c.bouncer.store.GrantAutobrr(ctx, grant, [32]byte{1}, networks[0].Config); err != nil {
					t.Fatal(err)
				}
			}
			saved := c.savedChannels(t)
			sent()

			request := SendRequest{Buffer: c.status, Text: test.text, ClientTag: "leave-both"}
			if test.inside {
				request.Buffer = together
			}
			_, err = c.bouncer.Send(ctx, request)
			if warning, warned := errors.AsType[*history.AutobrrRevocationError](err); warned != granted {
				t.Fatalf("leaving got %v", err)
			} else if warned {
				if got := c.savedChannels(t); !slices.Equal(got, saved) {
					t.Errorf("the warning left %q saved, want %q", got, saved)
				}
				if got := sent(); len(got) != 0 {
					t.Errorf("the warning sent %q", got)
				}
				request.ConfirmAutobrr = warning.Revision
				_, err = c.bouncer.Send(ctx, request)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := sent(); !slices.Equal(got, test.parts) {
				t.Errorf("sent %q, want %q", got, test.parts)
			}
			if got, want := c.savedChannels(t), []string{"#lounge", "#kept", "#other"}; !slices.Equal(got, want) {
				t.Errorf("saved %q, want %q", got, want)
			}
			if networks, err = c.bouncer.store.Networks(ctx); err != nil {
				t.Fatal(err)
			}
			if got, want := networks[0].Config.Secrets.ChannelKeys, map[string]string{"#kept": "key1", "#other": "key2"}; !maps.Equal(got, want) {
				t.Errorf("saved the keys %v, want %v", got, want)
			}
			for _, name := range []string{"#ops,#help", "#ops", "#help"} {
				if !c.bufferNamed(t, name).Closed {
					t.Errorf("%s is still open", name)
				}
			}

			c.server.DropConnections()
			for _, name := range []string{"#lounge", "#kept", "#other"} {
				eventually(t, "the reconnect to "+name, func() bool { return slices.Contains(c.server.Members(name), "reader") })
			}
			if got, want := slices.Sorted(slices.Values(sent())), []string{"JOIN #kept", "JOIN #lounge", "JOIN #other"}; !slices.Equal(got, want) {
				t.Errorf("reconnecting sent %q, want %q", got, want)
			}
		})
	}
}

func TestLeavingOneChannelOfASavedPairKeepsThePair(t *testing.T) {
	c := startChat(t)
	if _, err := c.bouncer.joinChannel(t.Context(), c.network(t), "#ops,#help", "", false); err != nil {
		t.Fatal(err)
	}
	saved := c.savedChannels(t)
	c.command(t, c.status, "/part #ops")
	if got := c.savedChannels(t); !slices.Equal(got, saved) {
		t.Errorf("saved %q after leaving one of them, want %q", got, saved)
	}
}

func TestLeavingARoomNamedAfterTwoChannelsClosesThatRoom(t *testing.T) {
	c := startChat(t)
	before := c.savedChannels(t)
	network := c.bufferNamed(t, "#lounge").Network
	id, err := c.bouncer.joinChannel(t.Context(), network, "#ops,#help", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c.command(t, id, "/part")
	if got := c.savedChannels(t); !slices.Equal(got, before) {
		t.Errorf("saved %q after leaving the room, want %q", got, before)
	}
	if !c.bufferNamed(t, "#ops,#help").Closed {
		t.Error("the room is still open")
	}
}
