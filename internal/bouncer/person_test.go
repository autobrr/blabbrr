package bouncer

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func TestPersonChangesAndExtendedJoinsReachTheAttachedClientInOrder(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	networks, err := started.bouncer.Networks(ctx)
	if err != nil || len(networks) != 1 {
		t.Fatalf("the networks are %+v %v", networks, err)
	}
	id := networks[0].ID
	// Only an IRC client attached to the network hears person changes. A
	// client of another network and the web stream do not.
	attached, err := started.bouncer.OpenDownstream(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer attached.Close()
	client := started
	client.events = attached.Events
	second, err := started.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "second", Address: started.server.Addr(), Nick: "elsewhere"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := started.bouncer.OpenDownstream(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	change := func(what string, kind domain.PersonChangeKind, match func(domain.PersonChange) bool) domain.PersonChange {
		t.Helper()
		event := client.waitFor(t, what, func(event domain.Event) bool {
			changed, ok := event.(domain.PersonChanged)
			return ok && changed.Change.Kind == kind && match(changed.Change)
		})
		changed := event.(domain.PersonChanged)
		if changed.Network != id || changed.Change.Time == 0 {
			t.Fatalf("%s came as %+v, want it on network %d with a time", what, changed, id)
		}
		return changed.Change
	}

	// The away notice that follows a JOIN stays behind it.
	started.server.SetRealname("mira", "Mira of Simnet")
	started.server.SignIn("mira", "miraacct")
	started.server.Join("mira", "#lounge")
	started.server.AwayNotify("mira", "back soon")
	var join domain.Message
	away := client.waitFor(t, "mira's away notice", func(event domain.Event) bool {
		switch event := event.(type) {
		case domain.MessageAppended:
			if event.Message.Kind == domain.KindJoin && event.Message.Nick == "mira" {
				join = event.Message
			}
		case domain.PersonChanged:
			return event.Change.Kind == domain.PersonAway
		}
		return false
	}).(domain.PersonChanged).Change
	if join.ID == 0 {
		t.Fatal("the away notice came before the JOIN it followed")
	}
	if want := (domain.Origin{User: "mira@mira.sim", Account: "miraacct", Command: "JOIN", Realname: "Mira of Simnet"}); join.Origin != want {
		t.Fatalf("the live JOIN has the origin %+v, want %+v", join.Origin, want)
	}
	if away.Nick != "mira" || away.Away != "back soon" || away.User != "mira@mira.sim" || !slices.Equal(away.Channels, []string{"#lounge"}) || away.Self {
		t.Fatalf("the away notice came as %+v", away)
	}
	// History keeps the account of the JOIN and leaves the real name out.
	stored, err := started.reader.Message(ctx, join.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := (domain.Origin{User: "mira@mira.sim", Account: "miraacct", Command: "JOIN"}); stored.Origin != want {
		t.Fatalf("the stored JOIN has the origin %+v, want %+v", stored.Origin, want)
	}

	started.server.AwayNotify("mira", "")
	change("mira coming back", domain.PersonAway, func(change domain.PersonChange) bool { return change.Nick == "mira" && change.Away == "" })
	started.server.AccountNotify("mira", "other")
	if signedIn := change("mira's new account", domain.PersonAccount, func(domain.PersonChange) bool { return true }); signedIn.Account != "other" || signedIn.Nick != "mira" {
		t.Fatalf("the account notice came as %+v", signedIn)
	}
	started.server.AccountNotify("mira", "")
	change("mira signing out", domain.PersonAccount, func(change domain.PersonChange) bool { return change.Account == "" })
	started.server.ChangeHost("mira", "m", "cloak.example")
	if moved := change("mira's new host", domain.PersonHost, func(domain.PersonChange) bool { return true }); moved.User != "mira@mira.sim" || moved.Ident != "m" || moved.Host != "cloak.example" {
		t.Fatalf("the host notice came as %+v", moved)
	}

	// A JOIN that history skips still carries its account and real name.
	if err := started.bouncer.SetLogging(ctx, history.LoggingChange{Rule: history.EventRule{"join": "skip"}}); err != nil {
		t.Fatal(err)
	}
	started.server.SetRealname("ivy", "Ivy Green")
	started.server.SignIn("ivy", "ivyacct")
	started.server.Join("ivy", "#lounge")
	// ivy joined after every change above, so a subscriber that reaches the
	// JOIN has been past them all.
	ivyJoined := func(from string) func(domain.Event) bool {
		return func(event domain.Event) bool {
			if person, changed := event.(domain.PersonChanged); changed {
				t.Errorf("%s got the person change %+v", from, person)
			}
			unlogged, ok := event.(domain.ActivityUnlogged)
			return ok && unlogged.Message.Nick == "ivy"
		}
	}
	skipped := started.waitFor(t, "ivy's unlogged join", ivyJoined("the web stream")).(domain.ActivityUnlogged).Message
	if skipped.Origin.Account != "ivyacct" || skipped.Origin.Realname != "Ivy Green" {
		t.Fatalf("the unlogged JOIN has the origin %+v", skipped.Origin)
	}
	elsewhere := started
	elsewhere.events = other.Events
	elsewhere.waitFor(t, "ivy's unlogged join on the other client", ivyJoined("a client of another network"))

	// A client that attaches now starts from what the changes left.
	down, err := started.bouncer.OpenDownstream(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	if len(down.Channels) != 1 || down.Channels[0].Name != "#lounge" {
		t.Fatalf("the client starts in %+v", down.Channels)
	}
	members := make(map[string]domain.Member)
	for _, member := range down.Channels[0].Members {
		members[member.Nick] = member
	}
	if mira := members["mira"]; mira.User != "m" || mira.Host != "cloak.example" || mira.Account != "" || mira.Realname != "Mira of Simnet" {
		t.Fatalf("the client starts with mira as %+v", mira)
	}
	if own := members["reader"]; own.Realname != "reader" || own.Host != "reader.sim" {
		t.Fatalf("the client starts with the person as %+v", own)
	}
	if want := (domain.Member{Nick: "reader", User: "reader", Host: "reader.sim", Realname: "reader"}); down.Self != want {
		t.Fatalf("the client starts knowing the person as %+v, want %+v", down.Self, want)
	}
}
