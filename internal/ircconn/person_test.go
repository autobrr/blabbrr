package ircconn_test

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

// heardPerson waits for a change the session reported and returns it with
// how many changes came before it.
func (r *recorder) heardPerson(t *testing.T, what string, match func(domain.PersonChange) bool) (domain.PersonChange, int) {
	t.Helper()
	var found domain.PersonChange
	index := -1
	// waitFor holds the recorder's lock while it checks.
	r.waitFor(t, what, func([]ircconn.Line, []ircconn.Status) bool {
		if index = slices.IndexFunc(r.people, match); index >= 0 {
			found = r.people[index]
		}
		return index >= 0
	})
	return found, index
}

func memberOf(session *ircconn.Session, channel, nick string) domain.Member {
	for _, member := range session.Members(channel) {
		if member.Nick == nick {
			return member
		}
	}
	return domain.Member{}
}

func TestSessionReportsAccountAwayAndHostChangesOfPeopleInItsChannels(t *testing.T) {
	server := startNetwork(t, simnet.Options{})
	server.Join("zeph", "#chat")
	server.Join("zeph", "#side")
	server.Join("loner", "#elsewhere")
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Realname: "Silt Reader", Channels: []ircconn.Channel{{Name: "#chat"}, {Name: "#side"}}})
	sink.waitFor(t, "both member lists", func([]ircconn.Line, []ircconn.Status) bool {
		return session.MembersListed("#chat") && session.MembersListed("#side")
	})

	// The person's own JOIN names the real name they registered with.
	sink.waitFor(t, "own extended join", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Self && line.Target == "#chat" && line.Realname == "Silt Reader" && line.Account == ""
	}))
	if own := memberOf(session, "#chat", "silt"); own.Realname != "Silt Reader" {
		t.Fatalf("the member list has the person as %+v", own)
	}

	// An extended JOIN carries the account and the real name.
	server.SetRealname("mira", "Mira of Simnet")
	server.SignIn("mira", "miraacct")
	server.Join("mira", "#chat")
	server.Join("anon", "#chat")
	sink.waitFor(t, "the joins of mira and anon", func(lines []ircconn.Line, _ []ircconn.Status) bool {
		signedIn := slices.ContainsFunc(lines, func(line ircconn.Line) bool {
			return line.Kind == domain.KindJoin && line.Nick == "mira" && line.Account == "miraacct" && line.Realname == "Mira of Simnet"
		})
		signedOut := slices.ContainsFunc(lines, func(line ircconn.Line) bool {
			return line.Kind == domain.KindJoin && line.Nick == "anon" && line.Account == "" && line.Realname == "anon"
		})
		return signedIn && signedOut
	})
	if mira := memberOf(session, "#chat", "mira"); mira.Account != "miraacct" || mira.Realname != "Mira of Simnet" {
		t.Fatalf("the member list has mira as %+v", mira)
	}

	// Signing in and out.
	server.AccountNotify("zeph", "zephacct")
	signedIn, _ := sink.heardPerson(t, "zeph signing in", func(change domain.PersonChange) bool {
		return change.Kind == domain.PersonAccount && change.Nick == "zeph" && change.Account != ""
	})
	if signedIn.Account != "zephacct" || signedIn.User != "zeph@zeph.sim" || signedIn.Self || !slices.Equal(signedIn.Channels, []string{"#chat", "#side"}) || signedIn.Time == 0 {
		t.Fatalf("zeph signing in was reported as %+v", signedIn)
	}
	sink.waitFor(t, "zeph's account in the member list", func([]ircconn.Line, []ircconn.Status) bool {
		return memberOf(session, "#chat", "zeph").Account == "zephacct" && memberOf(session, "#side", "zeph").Account == "zephacct"
	})
	server.AccountNotify("zeph", "")
	if _, at := sink.heardPerson(t, "zeph signing out", func(change domain.PersonChange) bool {
		return change.Kind == domain.PersonAccount && change.Nick == "zeph" && change.Account == ""
	}); at != 1 {
		t.Fatalf("signing out came as change %d, want it right after signing in", at)
	}
	sink.waitFor(t, "zeph signed out in the member list", func([]ircconn.Line, []ircconn.Status) bool {
		return memberOf(session, "#chat", "zeph").Account == ""
	})

	// Going away and coming back.
	server.AwayNotify("zeph", "out for lunch")
	if away, _ := sink.heardPerson(t, "zeph going away", func(change domain.PersonChange) bool {
		return change.Kind == domain.PersonAway && change.Away != ""
	}); away.Nick != "zeph" || away.Away != "out for lunch" || away.User != "zeph@zeph.sim" || !slices.Equal(away.Channels, []string{"#chat", "#side"}) {
		t.Fatalf("zeph going away was reported as %+v", away)
	}
	server.AwayNotify("zeph", "")
	if _, at := sink.heardPerson(t, "zeph coming back", func(change domain.PersonChange) bool {
		return change.Kind == domain.PersonAway && change.Nick == "zeph" && change.Away == ""
	}); at != 3 {
		t.Fatalf("coming back came as change %d, want it right after going away", at)
	}

	// A new user name and host, which later lines and the member list use.
	server.ChangeHost("zeph", "z", "cloak.example")
	if moved, _ := sink.heardPerson(t, "zeph's new host", func(change domain.PersonChange) bool { return change.Kind == domain.PersonHost }); moved.Nick != "zeph" || moved.User != "zeph@zeph.sim" || moved.Ident != "z" || moved.Host != "cloak.example" || moved.Self || !slices.Equal(moved.Channels, []string{"#chat", "#side"}) {
		t.Fatalf("zeph's new host was reported as %+v", moved)
	}
	sink.waitFor(t, "zeph's new host in the member list", func([]ircconn.Line, []ircconn.Status) bool {
		zeph := memberOf(session, "#side", "zeph")
		return zeph.User == "z" && zeph.Host == "cloak.example"
	})
	server.Say("zeph", "#chat", "from the cloak")
	sink.waitFor(t, "a line from the new host", hasLine(func(line ircconn.Line) bool {
		return line.Text == "from the cloak" && line.User == "z@cloak.example"
	}))

	// The person's own host change is marked as theirs.
	server.ChangeHost("silt", "s", "home.example")
	if own, _ := sink.heardPerson(t, "the person's own new host", func(change domain.PersonChange) bool {
		return change.Kind == domain.PersonHost && change.Nick == "silt"
	}); !own.Self || own.User != "silt@silt.sim" || own.Ident != "s" || own.Host != "home.example" {
		t.Fatalf("the person's own new host was reported as %+v", own)
	}

	// Someone in no shared channel is never reported.
	server.AwayNotify("loner", "gone")
	server.AccountNotify("loner", "loneracct")
	server.ChangeHost("loner", "l", "far.example")
	server.Say("zeph", "#chat", "after the loner")
	sink.waitFor(t, "a later line", hasLine(func(line ircconn.Line) bool { return line.Text == "after the loner" }))
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if slices.ContainsFunc(sink.people, func(change domain.PersonChange) bool { return change.Nick == "loner" }) {
		t.Fatalf("a stranger's changes were reported: %+v", sink.people)
	}
}

// A network without these capabilities sends plain joins, and the session
// reports no account or real name for them.
func TestSessionReadsPlainJoinsFromANetworkWithoutExtendedJoin(t *testing.T) {
	server := startNetwork(t, simnet.Options{Lacks: []string{"extended-join", "account-notify", "away-notify", "chghost"}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#chat"}}})
	sink.waitFor(t, "the member list", func([]ircconn.Line, []ircconn.Status) bool { return session.MembersListed("#chat") })
	server.SignIn("mira", "miraacct")
	server.Join("mira", "#chat")
	sink.waitFor(t, "mira's plain join", hasLine(func(line ircconn.Line) bool {
		return line.Kind == domain.KindJoin && line.Nick == "mira" && line.Account == "" && line.Realname == "" && line.User == "mira@mira.sim"
	}))
	server.AwayNotify("mira", "gone")
	server.AccountNotify("mira", "other")
	server.ChangeHost("mira", "m", "cloak.example")
	server.Say("mira", "#chat", "still here")
	sink.waitFor(t, "a later line", hasLine(func(line ircconn.Line) bool { return line.Text == "still here" }))
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.people) != 0 {
		t.Fatalf("a network that offers none of the notices reported %+v", sink.people)
	}
}
