package ircconn_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func refusal(err error) string {
	if !errors.Is(err, moderation.ErrRefused) {
		return ""
	}
	return strings.TrimPrefix(err.Error(), moderation.ErrRefused.Error()+": ")
}

func TestModerationRunsOnTheServerAndComesBackAsPlainAnswers(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{
		{Name: "#mod", TopicLocked: true, Access: map[string]string{"silt": "o"}},
		{Name: "#help", TopicLocked: true, Access: map[string]string{"silt": "v"}},
	}})
	for _, nick := range []string{"spammer", "boss", "friend", "pal", "loud"} {
		server.Join(nick, "#mod")
	}
	server.Mode("ChanServ", "#mod", "+q", "boss")
	server.Join("lurker", "#help")
	server.Hold("outsider")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#mod"}, {Name: "#help"}}})
	present := func(channel, nick string) bool {
		return slices.ContainsFunc(session.Members(channel), func(member domain.Member) bool { return member.Nick == nick })
	}
	sink.waitFor(t, "op in #mod and voice in #help", func([]ircconn.Line, []ircconn.Status) bool {
		return slices.Contains(session.Members("#mod"), domain.Member{Nick: "silt", Role: domain.RoleOp, User: "silt", Host: "silt.sim", Prefix: "@", Realname: "silt"}) &&
			slices.Contains(session.Members("#help"), domain.Member{Nick: "silt", Role: domain.RoleVoice, User: "silt", Host: "silt.sim", Prefix: "+", Realname: "silt"}) && present("#mod", "loud")
	})
	if got := session.Powers("#help"); !slices.Equal(got, []moderation.Kind{moderation.Topic, moderation.Invite}) {
		t.Fatalf("with voice in #help you may %v, want only the topic and invites", got)
	}
	if got := session.Powers("#mod"); !slices.Contains(got, moderation.Kick) || !slices.Contains(got, moderation.Op) || !slices.Contains(got, moderation.Quiet) {
		t.Fatalf("as op in #mod you may %v, want kicks, op and quiets", got)
	}
	if got := session.Powers("#elsewhere"); got != nil {
		t.Fatalf("in a channel you are not in you may %v, want nothing", got)
	}
	moderate := func(channel string, action moderation.Action) error {
		t.Helper()
		return session.Moderate(t.Context(), channel, action)
	}

	if err := moderate("#mod", moderation.Action{Kind: moderation.Kick, Nick: "spammer", Reason: "flooding"}); err != nil {
		t.Fatalf("kicking spammer: %v", err)
	}
	if present("#mod", "spammer") || slices.Contains(server.Members("#mod"), "spammer") {
		t.Fatal("spammer is still in #mod after the kick was confirmed")
	}
	if got := refusal(moderate("#mod", moderation.Action{Kind: moderation.Kick, Nick: "boss"})); got != "boss outranks you in #mod." {
		t.Fatalf("kicking the owner said %q", got)
	}

	if err := moderate("#mod", moderation.Action{Kind: moderation.Ban, Nick: "friend", Reach: moderation.ReachHost, Kick: true, Reason: "bye"}); err != nil {
		t.Fatalf("banning friend by host: %v", err)
	}
	server.Join("friend", "#mod")
	if slices.Contains(server.Members("#mod"), "friend") {
		t.Fatal("friend came back through a ban on their host")
	}
	if !errors.Is(moderate("#mod", moderation.Action{Kind: moderation.Ban, Mask: "*!*@friend.sim"}), moderation.ErrNoAnswer) {
		t.Fatal("a ban that is set already should come back as unanswered, since the server stays quiet")
	}
	if err := moderate("#mod", moderation.Action{Kind: moderation.Unban, Mask: "*!*@friend.sim"}); err != nil {
		t.Fatalf("lifting the ban: %v", err)
	}
	server.Join("friend", "#mod")
	if !slices.Contains(server.Members("#mod"), "friend") {
		t.Fatal("friend still cannot join after the ban was lifted")
	}

	if err := moderate("#mod", moderation.Action{Kind: moderation.Quiet, Nick: "loud"}); err != nil {
		t.Fatalf("quieting loud: %v", err)
	}
	server.Say("loud", "#mod", "LOUD NOISES")
	server.Say("pal", "#mod", "after the noise")
	sink.waitFor(t, "pal speaking", hasLine(func(line ircconn.Line) bool { return line.Text == "after the noise" }))
	sink.mu.Lock()
	heardLoud := slices.ContainsFunc(sink.lines, func(line ircconn.Line) bool { return line.Text == "LOUD NOISES" })
	sink.mu.Unlock()
	if heardLoud {
		t.Fatal("a quieted nick still reached the channel")
	}

	if err := moderate("#mod", moderation.Action{Kind: moderation.Op, Nick: "pal"}); err != nil {
		t.Fatalf("giving pal op: %v", err)
	}
	sink.waitFor(t, "pal as op", func([]ircconn.Line, []ircconn.Status) bool {
		return slices.Contains(session.Members("#mod"), domain.Member{Nick: "pal", Role: domain.RoleOp, User: "pal", Host: "pal.sim", Prefix: "@"})
	})
	if err := moderate("#mod", moderation.Action{Kind: moderation.Op, Nick: "pal"}); err != nil {
		t.Fatalf("giving op again should do nothing, got %v", err)
	}

	if err := moderate("#mod", moderation.Action{Kind: moderation.Topic, Text: "Be kind"}); err != nil {
		t.Fatalf("setting the topic as op: %v", err)
	}
	if got := refusal(moderate("#help", moderation.Action{Kind: moderation.Topic, Text: "mine now"})); got != "You need to be a channel operator in #help for that." {
		t.Fatalf("setting a locked topic with voice said %q", got)
	}
	if got := refusal(moderate("#help", moderation.Action{Kind: moderation.Kick, Nick: "lurker"})); got != "You need to be at least a half-operator in #help to kick someone." {
		t.Fatalf("kicking with voice said %q", got)
	}

	if err := moderate("#mod", moderation.Action{Kind: moderation.Invite, Nick: "outsider"}); err != nil {
		t.Fatalf("inviting outsider: %v", err)
	}
	if got := refusal(moderate("#mod", moderation.Action{Kind: moderation.Invite, Nick: "nobody"})); got != "No one is using the nick nobody right now." {
		t.Fatalf("inviting someone who is not online said %q", got)
	}
}

func TestModerationWhileOfflineSaysSo(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Close()
	session, _ := startSession(t, server, ircconn.Config{Nick: "silt"})
	if err := session.Moderate(t.Context(), "#mod", moderation.Action{Kind: moderation.Kick, Nick: "x"}); !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("moderating with no connection said %v", err)
	}
}

func TestChannelSettingsAreReadAndChangedOnTheServer(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{
		{Name: "#mod", TopicLocked: true, Access: map[string]string{"silt": "o"}},
		{Name: "#help", Access: map[string]string{"silt": "v"}},
	}})
	server.Join("loud", "#mod")
	server.Join("pal", "#mod")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#mod"}, {Name: "#help"}}})
	opped := func([]ircconn.Line, []ircconn.Status) bool {
		return slices.Contains(session.Members("#mod"), domain.Member{Nick: "silt", Role: domain.RoleOp, User: "silt", Host: "silt.sim", Prefix: "@", Realname: "silt"}) &&
			slices.Contains(session.Members("#help"), domain.Member{Nick: "silt", Role: domain.RoleVoice, User: "silt", Host: "silt.sim", Prefix: "+", Realname: "silt"})
	}
	sink.waitFor(t, "op in #mod and voice in #help", opped)
	read := func(channel string) moderation.Settings {
		t.Helper()
		settings, err := session.Settings(t.Context(), channel)
		if err != nil {
			t.Fatalf("reading the settings of %s: %v", channel, err)
		}
		return settings
	}
	moderate := func(action moderation.Action) {
		t.Helper()
		if err := session.Moderate(t.Context(), "#mod", action); err != nil {
			t.Fatalf("%s: %v", action.Kind, err)
		}
	}
	names := func(lists []moderation.List) []moderation.ListName {
		var all []moderation.ListName
		for _, list := range lists {
			all = append(all, list.Name)
		}
		return all
	}

	first := read("#mod")
	if !first.TopicLock || first.Moderated || first.InviteOnly || first.Key != "" || first.Limit != 0 {
		t.Fatalf("a fresh #mod with a locked topic reads as %+v", first)
	}
	if got := names(first.Lists); !slices.Equal(got, []moderation.ListName{moderation.Bans, moderation.Quiets, moderation.Exemptions, moderation.Invexes}) {
		t.Fatalf("the lists read are %v", got)
	}

	moderate(moderation.Action{Kind: moderation.Ban, Nick: "troll"})
	moderate(moderation.Action{Kind: moderation.Quiet, Nick: "loud"})
	if err := session.Quote(t.Context(), "MODE #mod +e *!*@pal.sim"); err != nil {
		t.Fatal(err)
	}
	moderate(moderation.Action{Kind: moderation.Moderated, On: true})
	moderate(moderation.Action{Kind: moderation.InviteOnly, On: true})
	moderate(moderation.Action{Kind: moderation.Limit, On: true, Text: "40"})
	moderate(moderation.Action{Kind: moderation.Key, On: true, Text: "hunter2"})
	set := read("#mod")
	if !set.Moderated || !set.InviteOnly || !set.TopicLock || set.Key != "hunter2" || set.Limit != 40 {
		t.Fatalf("after the changes #mod reads as %+v", set)
	}
	entries := make(map[moderation.ListName][]string)
	for _, list := range set.Lists {
		for _, entry := range list.Entries {
			entries[list.Name] = append(entries[list.Name], entry.Mask+" by "+entry.By)
		}
	}
	want := map[moderation.ListName][]string{moderation.Bans: {"troll!*@* by ChanServ"}, moderation.Quiets: {"loud!*@* by ChanServ"}, moderation.Exemptions: {"*!*@pal.sim by ChanServ"}, moderation.Invexes: nil}
	for name, masks := range want {
		if !slices.Equal(entries[name], masks) {
			t.Fatalf("the %s list reads %v, want %v", name, entries[name], masks)
		}
	}

	server.Say("loud", "#mod", "can anyone hear me")
	server.Say("pal", "#mod", "a moderated channel is quiet")
	server.Join("late", "#mod")
	server.Mode("ChanServ", "#mod", "+v", "pal")
	server.Say("pal", "#mod", "voiced now")
	sink.waitFor(t, "a voiced person talking in the moderated channel", hasLine(func(line ircconn.Line) bool { return line.Text == "voiced now" }))
	sink.mu.Lock()
	heard := slices.ContainsFunc(sink.lines, func(line ircconn.Line) bool {
		return line.Text == "can anyone hear me" || line.Text == "a moderated channel is quiet"
	})
	sink.mu.Unlock()
	if heard || slices.Contains(server.Members("#mod"), "late") {
		t.Fatal("the server did not hold the moderated channel and its key")
	}

	moderate(moderation.Action{Kind: moderation.InviteOnly})
	server.DropConnections()
	sink.waitFor(t, "back in #mod with the key after a reconnect", func(lines []ircconn.Line, statuses []ircconn.Status) bool {
		joins := 0
		for _, line := range lines {
			if line.Kind == domain.KindJoin && line.Self && line.Target == "#mod" {
				joins++
			}
		}
		return joins >= 2 && opped(lines, statuses)
	})

	moderate(moderation.Action{Kind: moderation.Key, Text: "hunter2"})
	moderate(moderation.Action{Kind: moderation.Limit})
	moderate(moderation.Action{Kind: moderation.Unexempt, Mask: "*!*@pal.sim"})
	moderate(moderation.Action{Kind: moderation.Unquiet, Mask: "loud!*@*"})
	cleared := read("#mod")
	if cleared.Key != "" || cleared.Limit != 0 || len(cleared.Lists[1].Entries) != 0 || len(cleared.Lists[2].Entries) != 0 {
		t.Fatalf("after lifting the key, the limit, the exception and the quiet, #mod reads as %+v", cleared)
	}
	if !errors.Is(session.Moderate(t.Context(), "#mod", moderation.Action{Kind: moderation.Limit}), moderation.ErrNoAnswer) {
		t.Fatal("lifting a limit that is gone should come back unanswered")
	}

	help := read("#help")
	if help.TopicLock || len(help.Lists) != 4 {
		t.Fatalf("#help reads as %+v", help)
	}
	if got := refusal(session.Moderate(t.Context(), "#help", moderation.Action{Kind: moderation.Moderated, On: true})); got != "You need to be at least a half-operator in #help to change who may talk." {
		t.Fatalf("moderating #help with voice said %q", got)
	}
	if _, err := session.Settings(t.Context(), "#elsewhere"); refusal(err) != "You are not in #elsewhere." {
		t.Fatalf("reading a channel you are not in said %v", err)
	}
}

func TestChannelSettingsWhileOfflineSaySo(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Close()
	session, _ := startSession(t, server, ircconn.Config{Nick: "silt"})
	if _, err := session.Settings(t.Context(), "#mod"); !errors.Is(err, ircconn.ErrOffline) {
		t.Fatalf("reading settings with no connection said %v", err)
	}
}

func TestABanByAccountFollowsThePersonToAnyNick(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#acct", Access: map[string]string{"silt": "o"}}}})
	server.SignIn("zeph", "zephacct")
	server.Join("zeph", "#acct")
	server.Join("anon", "#acct")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#acct"}}})
	accountOf := func(nick string) string {
		for _, member := range session.Members("#acct") {
			if member.Nick == nick {
				return member.Account
			}
		}
		return "absent"
	}
	sink.waitFor(t, "the accounts of the people already there, from WHO", func([]ircconn.Line, []ircconn.Status) bool {
		return accountOf("zeph") == "zephacct" && accountOf("anon") == "" && slices.Contains(session.Powers("#acct"), moderation.Ban)
	})
	server.SignIn("bitowl", "brracct")
	server.Join("bitowl", "#acct")
	sink.waitFor(t, "the account of someone who joins, from the join itself", func([]ircconn.Line, []ircconn.Status) bool {
		return accountOf("bitowl") == "brracct"
	})
	if got := session.AccountMasks(); len(got) != 1 || got[moderation.Ban] != "~a:" {
		t.Fatalf("simnet bans accounts with ~a: and quiets none by account, got %v", got)
	}

	if err := session.Moderate(t.Context(), "#acct", moderation.Action{Kind: moderation.Ban, Nick: "zeph", Reach: moderation.ReachAccount, Kick: true}); err != nil {
		t.Fatalf("banning zeph by account: %v", err)
	}
	sink.waitFor(t, "zeph kicked", func([]ircconn.Line, []ircconn.Status) bool { return accountOf("zeph") == "absent" })
	server.SignIn("zeph_away", "zephacct")
	server.Join("zeph_away", "#acct")
	server.Join("zeph", "#acct")
	server.Join("late", "#acct")
	sink.waitFor(t, "a later join", func([]ircconn.Line, []ircconn.Status) bool { return accountOf("late") == "" })
	if accountOf("zeph_away") != "absent" || accountOf("zeph") != "absent" {
		t.Fatalf("the account ban kept out neither nick: %v", session.Members("#acct"))
	}
	if err := session.Moderate(t.Context(), "#acct", moderation.Action{Kind: moderation.Ban, Nick: "anon", Reach: moderation.ReachAccount}); !errors.Is(err, moderation.ErrRefused) {
		t.Fatalf("banning someone with no account by account said %v", err)
	}
}

func TestAskingABigChannelWhoIsSignedInKeepsTheConnection(t *testing.T) {
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#crowd"}}})
	for index := range 2000 {
		server.Join("lurker"+strconv.Itoa(index), "#crowd")
	}
	server.SignIn("last", "lastacct")
	server.Join("last", "#crowd")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#crowd"}}})
	var seen []ircconn.Status
	sink.waitFor(t, "the account of the last of 2000 people, from WHO", func(_ []ircconn.Line, statuses []ircconn.Status) bool {
		seen = statuses
		return slices.ContainsFunc(session.Members("#crowd"), func(member domain.Member) bool { return member.Account == "lastacct" })
	})
	for _, status := range seen {
		if status.Phase == domain.PhaseWaiting {
			t.Fatalf("the connection dropped while the server answered: %+v", status)
		}
	}
}
