package roster_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/roster"
)

const me = "silt"

func event(command, nick string, params ...string) roster.Event {
	return roster.Event{Command: command, Nick: nick, Me: me, Params: params}
}

func joined(t *testing.T, names string, support ...string) *roster.Roster {
	t.Helper()
	tracked := roster.New()
	if len(support) > 0 {
		tracked.Apply(event("005", "", append([]string{me}, append(support, "are supported by this server")...)...))
	}
	tracked.Apply(event("JOIN", me, "#chat"))
	if got := tracked.Apply(event("353", "", me, "=", "#chat", names)); got != nil {
		t.Fatalf("a part of the names list should change nothing on its own, got %v", got)
	}
	if got := tracked.Apply(event("366", "", me, "#chat", "End of /NAMES list")); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("the end of the names list should change #chat, got %v", got)
	}
	return tracked
}

func member(nick string, role domain.Role) domain.Member {
	return domain.Member{Nick: nick, Role: role}
}

// ranked is a member with the symbols of every rank they hold.
func ranked(nick string, role domain.Role, prefix string) domain.Member {
	return domain.Member{Nick: nick, Role: role, Prefix: prefix}
}

func TestMembersComeInRoleOrderWithEveryKindOfPrefix(t *testing.T) {
	tracked := joined(t, "plain ~boss &adm @+both %half +voice nick!user@host silt Zed @op", "PREFIX=(qaohv)~&@%+", "CHANTYPES=#")
	want := []domain.Member{
		ranked("boss", domain.RoleOwner, "~"),
		ranked("adm", domain.RoleAdmin, "&"),
		ranked("both", domain.RoleOp, "@+"),
		ranked("op", domain.RoleOp, "@"),
		ranked("half", domain.RoleHalfop, "%"),
		ranked("voice", domain.RoleVoice, "+"),
		{Nick: "nick", User: "user", Host: "host"},
		member("plain", ""),
		member("silt", ""),
		member("Zed", ""),
	}
	if got := tracked.Members("#CHAT"); !slices.Equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	if tracked.Role("#chat", "BOTH") != domain.RoleOp || tracked.Role("#chat", "nobody") != "" || tracked.Role("#elsewhere", "op") != "" {
		t.Error("a role is looked up without regard to case, and is empty for someone who is not there")
	}
}

func TestModesMoveRolesAndSkipTheArgumentsOfOtherModes(t *testing.T) {
	tracked := joined(t, "@+both plain other")
	changed := tracked.Apply(event("MODE", "ChanServ", "#chat", "+bkl-o+v", "*!*@spam", "secret", "50", "both", "plain"))
	if !slices.Equal(changed, []string{"#chat"}) {
		t.Fatalf("a mode change that moves a role should change #chat, got %v", changed)
	}
	if tracked.Role("#chat", "both") != domain.RoleVoice || tracked.Role("#chat", "plain") != domain.RoleVoice {
		t.Errorf("losing op keeps voice, and the voice goes to the right nick after the ban, key and limit: both is %q, plain is %q",
			tracked.Role("#chat", "both"), tracked.Role("#chat", "plain"))
	}
	tracked.Apply(event("MODE", "ChanServ", "#chat", "-l+o", "other"))
	if tracked.Role("#chat", "other") != domain.RoleOp {
		t.Errorf("removing a limit takes no argument, so op goes to other, got %q", tracked.Role("#chat", "other"))
	}
	if got := tracked.Apply(event("MODE", "ChanServ", "#chat", "-l+m")); got != nil {
		t.Errorf("modes that move no role change nothing, got %v", got)
	}
	if got := tracked.Apply(event("MODE", me, me, "+i")); got != nil {
		t.Errorf("a mode on yourself is not a channel change, got %v", got)
	}
}

func TestComingAndGoingKeepsTheListTrue(t *testing.T) {
	tracked := joined(t, "@op plain silt")
	tracked.Apply(event("JOIN", "guest", "#chat"))
	if got := tracked.Apply(event("NICK", "op", "Operator")); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("a rename should name the channels it touched, got %v", got)
	}
	if got := tracked.Apply(event("QUIT", "plain", "bye")); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("a quit should name the channels the nick left, got %v", got)
	}
	tracked.Apply(event("KICK", "Operator", "#chat", "guest", "out"))
	want := []domain.Member{ranked("Operator", domain.RoleOp, "@"), member("silt", "")}
	if got := tracked.Members("#chat"); !slices.Equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	if got := tracked.Apply(event("QUIT", "stranger", "bye")); got != nil {
		t.Errorf("a quit by someone in none of your channels changes nothing, got %v", got)
	}
	if got := tracked.Apply(event("PART", "stranger", "#chat")); got != nil {
		t.Errorf("a part by someone not in the list changes nothing, got %v", got)
	}
	tracked.Apply(event("JOIN", me, "#chat"))
	if got := tracked.Members("#chat"); !slices.Equal(got, []domain.Member{member("silt", "")}) {
		t.Errorf("joining again starts the list over until the server sends the names, got %v", got)
	}
	tracked.Apply(event("353", "", me, "=", "#chat", "@Operator silt"))
	tracked.Apply(event("366", "", me, "#chat", "End"))
	if got := tracked.Apply(event("PART", me, "#chat")); !slices.Equal(got, []string{"#chat"}) || len(tracked.Members("#chat")) != 0 {
		t.Errorf("leaving a channel forgets its members, got %v and %v", got, tracked.Members("#chat"))
	}
}

func TestANamesListReplacesTheOldOneAndIgnoresChannelsYouAreNotIn(t *testing.T) {
	tracked := joined(t, "@op plain silt")
	tracked.Apply(event("353", "", me, "=", "#chat", "silt +newcomer"))
	tracked.Apply(event("366", "", me, "#chat", "End"))
	want := []domain.Member{ranked("newcomer", domain.RoleVoice, "+"), member("silt", "")}
	if got := tracked.Members("#chat"); !slices.Equal(got, want) {
		t.Fatalf("a fresh names list should replace the old one, want %v, got %v", want, got)
	}
	tracked.Apply(event("353", "", me, "=", "#other", "@someone"))
	if got := tracked.Apply(event("366", "", me, "#other", "End")); got != nil || len(tracked.Members("#other")) != 0 {
		t.Errorf("names of a channel you are not in are not kept, got %v", got)
	}
	if got := tracked.Reset(); !slices.Equal(got, []string{"#chat"}) || len(tracked.Members("#chat")) != 0 {
		t.Errorf("a reset forgets every channel and names them, got %v", got)
	}
}

func TestAServerWithItsOwnPrefixesStillGetsRoles(t *testing.T) {
	tracked := joined(t, "!founder *staff @op +voice", "PREFIX=(Yyov)!*@+")
	want := []domain.Member{
		ranked("founder", domain.RoleAdmin, "!"),
		ranked("staff", domain.RoleAdmin, "*"),
		ranked("op", domain.RoleOp, "@"),
		ranked("voice", domain.RoleVoice, "+"),
	}
	if got := tracked.Members("#chat"); !slices.Equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func TestASeatSaysWhereSomeoneConnectsFromAndEveryRankTheyHold(t *testing.T) {
	tracked := joined(t, "@silt @+both!b@both.example plain!p@plain.example quiet")
	if got := tracked.Seat("#elsewhere", me, "both"); got.Joined {
		t.Fatalf("a channel you are not in has no seat, got %+v", got)
	}
	seat := tracked.Seat("#CHAT", "SILT", "BOTH")
	if !seat.Joined || seat.Me != domain.RoleOp || !seat.Them.Present || seat.Them.Host != "both.example" || !slices.Equal(seat.Them.Roles, []domain.Role{domain.RoleOp, domain.RoleVoice}) {
		t.Fatalf("the seat in #chat is %+v, want you as op and both as op and voice from both.example", seat)
	}
	if got := tracked.Seat("#chat", me, "quiet").Them; !got.Present || got.Host != "" || got.Roles != nil {
		t.Fatalf("someone listed without a host is there with no host and no rank, got %+v", got)
	}
	if got := tracked.Seat("#chat", me, "gone").Them; got.Present {
		t.Fatalf("someone who is not there is not present, got %+v", got)
	}

	tracked.Apply(roster.Event{Command: "JOIN", Nick: "new", Host: "new.example", Me: me, Params: []string{"#chat"}})
	if got := tracked.Seat("#chat", me, "new").Them.Host; got != "new.example" {
		t.Fatalf("someone who joins brings their host, got %q", got)
	}
	if got := tracked.Apply(roster.Event{Command: "CHGHOST", Nick: "plain", Me: me, Params: []string{"p", "cloak.example"}}); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("a new host changes the channels they are in, got %v", got)
	}
	tracked.Apply(event("NICK", "plain", "renamed"))
	if got := tracked.Seat("#chat", me, "renamed").Them.Host; got != "cloak.example" {
		t.Fatalf("a new nick keeps the new host, got %q", got)
	}
	tracked.Apply(event("MODE", "", "#chat", "-o", "both"))
	if got := tracked.Seat("#chat", me, "both").Them.Roles; !slices.Equal(got, []domain.Role{domain.RoleVoice}) {
		t.Fatalf("taking op leaves voice, got %v", got)
	}
}

func TestTheRosterLearnsWhichAccountEachPersonUses(t *testing.T) {
	tracked := joined(t, "@op plain quiet silt")
	accounts := func() map[string]string {
		found := make(map[string]string)
		for _, each := range tracked.Members("#chat") {
			found[each.Nick] = each.Account
		}
		return found
	}
	ask := roster.WhoAsk("#chat")
	if len(ask) != 2 || ask[0] != "#chat" || !strings.HasPrefix(ask[1], "%tcna,") {
		t.Fatalf("the WHO asks for the token, the channel, the nick and the account, got %v", ask)
	}
	token := strings.TrimPrefix(ask[1], "%tcna,")
	tracked.Apply(event("354", "", me, token, "#chat", "op", "opaccount"))
	tracked.Apply(event("354", "", me, token, "#chat", "plain", "0"))
	tracked.Apply(event("354", "", me, "999", "#chat", "quiet", "someone"))
	if got := accounts()["op"]; got != "" {
		t.Fatalf("accounts wait for the end of the WHO list, got %q", got)
	}
	if got := tracked.Apply(event("315", "", me, "#chat", "End of WHO list")); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("the end of the WHO list changes #chat once, got %v", got)
	}
	if got := accounts(); got["op"] != "opaccount" || got["plain"] != "" || got["quiet"] != "" {
		t.Fatalf("after the WHO list the accounts are %v, want op signed in and the other answers ignored", got)
	}
	if got := tracked.Apply(event("315", "", me, "#chat", "End of WHO list")); got != nil {
		t.Errorf("a WHO list blabbrr did not ask for changes nothing, got %v", got)
	}

	tracked.Apply(event("JOIN", "guest", "#chat", "guestaccount", "A Guest"))
	tracked.Apply(event("JOIN", "anon", "#chat", "*", "Nobody"))
	if got := accounts(); got["guest"] != "guestaccount" || got["anon"] != "" {
		t.Fatalf("a join says which account comes in, got %v", got)
	}
	if got := tracked.Apply(event("ACCOUNT", "anon", "anonaccount")); !slices.Equal(got, []string{"#chat"}) || accounts()["anon"] != "anonaccount" {
		t.Fatalf("signing in later shows up, got %v and %v", got, accounts())
	}
	if got := tracked.Apply(event("ACCOUNT", "guest", "*")); !slices.Equal(got, []string{"#chat"}) || accounts()["guest"] != "" {
		t.Fatalf("signing out shows up, got %v and %v", got, accounts())
	}
	if got := tracked.Apply(event("ACCOUNT", "anon", "anonaccount")); got != nil {
		t.Errorf("the same account again changes nothing, got %v", got)
	}

	tracked.Apply(event("353", "", me, "=", "#chat", "@op plain anon silt"))
	tracked.Apply(event("366", "", me, "#chat", "End"))
	if got := accounts(); got["op"] != "opaccount" || got["anon"] != "anonaccount" {
		t.Fatalf("a fresh names list keeps the accounts it cannot know, got %v", got)
	}
	if got := tracked.Seat("#chat", me, "op").Them.Account; got != "opaccount" {
		t.Fatalf("a seat says which account someone uses, got %q", got)
	}
}

func TestTheRosterKeepsTheUserNameForDownstreamClients(t *testing.T) {
	tracked := joined(t, "@op silt")
	tracked.Apply(roster.Event{Command: "JOIN", Nick: "guest", User: "~g", Host: "guest.example", Me: me, Params: []string{"#chat"}})
	tracked.Apply(roster.Event{Command: "JOIN", Me: me, Nick: me, Params: []string{"#second"}})
	if got := tracked.Channels(); !slices.Equal(got, []string{"#chat", "#second"}) {
		t.Fatalf("the joined channels are %v", got)
	}
	tracked.Apply(roster.Event{Command: "CHGHOST", Nick: "guest", Me: me, Params: []string{"guest", "cloak.example"}})
	members := tracked.Members("#chat")
	if !slices.Contains(members, domain.Member{Nick: "guest", User: "guest", Host: "cloak.example"}) {
		t.Fatalf("a new user name and host did not stick: %+v", members)
	}
}

func TestTheRosterKeepsRealNamesAndSaysWhichChannelsSomeoneShares(t *testing.T) {
	tracked := joined(t, "@op silt")
	realnames := func(channel string) map[string]string {
		found := make(map[string]string)
		for _, each := range tracked.Members(channel) {
			found[each.Nick] = each.Realname
		}
		return found
	}
	tracked.Apply(event("JOIN", "guest", "#chat", "guestaccount", "A Guest"))
	tracked.Apply(event("JOIN", "plain", "#chat"))
	if got := realnames("#chat"); got["guest"] != "A Guest" || got["plain"] != "" || got["op"] != "" {
		t.Fatalf("only an extended join says a real name, got %v", got)
	}

	tracked.Apply(event("353", "", me, "=", "#chat", "@op guest plain silt"))
	tracked.Apply(event("366", "", me, "#chat", "End"))
	if got := realnames("#chat")["guest"]; got != "A Guest" {
		t.Fatalf("a fresh names list keeps the real names it cannot know, got %q", got)
	}

	tracked.Apply(event("JOIN", me, "#second", "*", "Silt Itself"))
	tracked.Apply(event("JOIN", "guest", "#second", "guestaccount", "A Guest"))
	if got := tracked.Shared("guest"); !slices.Equal(got, []string{"#chat", "#second"}) {
		t.Fatalf("guest shares %v, want both channels in order", got)
	}
	if got := tracked.Shared("PLAIN"); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("plain shares %v, want #chat whatever the case of the nick", got)
	}
	if got := tracked.Shared("nobody"); got != nil {
		t.Fatalf("a stranger shares %v, want nothing", got)
	}

	if got := tracked.Apply(event("SETNAME", "guest", "Renamed Guest")); got != nil {
		t.Errorf("a new real name changes no member list the chat view shows, got %v", got)
	}
	if first, second := realnames("#chat")["guest"], realnames("#second")["guest"]; first != "Renamed Guest" || second != "Renamed Guest" {
		t.Fatalf("a new real name shows in every shared channel, got %q and %q", first, second)
	}

	tracked.Apply(event("PART", "guest", "#second"))
	if got := tracked.Shared("guest"); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("after leaving #second guest shares %v", got)
	}
}

func TestSomeoneInAnUnfinishedMemberListAlreadySharesTheChannel(t *testing.T) {
	tracked := roster.New()
	tracked.Apply(event("JOIN", me, "#chat"))
	tracked.Apply(event("353", "", me, "=", "#chat", "@op guest silt"))
	tracked.Apply(event("353", "", me, "=", "#elsewhere", "stranger"))
	if got := tracked.Shared("guest"); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("before the list ends guest shares %v, want #chat", got)
	}
	if got := tracked.Shared("stranger"); got != nil {
		t.Fatalf("a list of a channel we are not in shares %v, want nothing", got)
	}
	tracked.Apply(event("366", "", me, "#chat", "End"))
	if got := tracked.Shared("guest"); !slices.Equal(got, []string{"#chat"}) {
		t.Fatalf("after the list ends guest shares %v, want #chat once", got)
	}
}

func TestAnUnfinishedMemberListFollowsWhoComesGoesAndRenames(t *testing.T) {
	tracked := roster.New()
	tracked.Apply(event("JOIN", me, "#chat"))
	tracked.Apply(event("353", "", me, "=", "#chat", "@op parts kicked quits renames silt"))
	tracked.Apply(event("PART", "parts", "#chat"))
	tracked.Apply(event("KICK", "op", "#chat", "kicked", "out"))
	tracked.Apply(event("QUIT", "quits", "gone"))
	tracked.Apply(event("NICK", "renames", "renamed"))
	tracked.Apply(event("JOIN", "late", "#chat", "lateaccount", "Late Comer"))
	tracked.Apply(event("JOIN", "op", "#chat"))
	for _, gone := range []string{"parts", "kicked", "quits", "renames"} {
		if got := tracked.Shared(gone); got != nil {
			t.Errorf("before the list ends %s shares %v, want nothing", gone, got)
		}
	}
	tracked.Apply(event("366", "", me, "#chat", "End"))
	var nicks []string
	members := make(map[string]domain.Member)
	for _, each := range tracked.Members("#chat") {
		nicks = append(nicks, each.Nick)
		members[each.Nick] = each
	}
	if want := []string{"op", "late", "renamed", "silt"}; !slices.Equal(nicks, want) {
		t.Fatalf("the finished list has %v, want %v", nicks, want)
	}
	if late := members["late"]; late.Account != "lateaccount" || late.Realname != "Late Comer" {
		t.Errorf("someone who joined during the list is kept as %+v", late)
	}
	if op := members["op"]; op.Role != domain.RoleOp {
		t.Errorf("a JOIN heard after the list named them cost op their rank: %+v", op)
	}
	for _, gone := range []string{"parts", "kicked", "quits", "renames"} {
		if got := tracked.Shared(gone); got != nil {
			t.Errorf("after the list ends %s shares %v, want nothing", gone, got)
		}
	}
}

func TestTheRosterKnowsThePersonFromAllTheirChannelsAtOnce(t *testing.T) {
	tracked := roster.New()
	if got := tracked.Self(); got != (domain.Member{}) {
		t.Fatalf("before any channel the roster knows the person as %+v", got)
	}
	tracked.Apply(roster.Event{Command: "JOIN", Nick: me, User: "s", Host: "silt.example", Me: me, Params: []string{"#plain"}})
	tracked.Apply(event("JOIN", me, "#known", "siltaccount", "Silt Itself"))
	tracked.Apply(event("JOIN", "guest", "#known", "guestaccount", "A Guest"))
	want := domain.Member{Nick: me, User: "s", Host: "silt.example", Account: "siltaccount", Realname: "Silt Itself"}
	if got := tracked.Self(); got != want {
		t.Fatalf("the roster knows the person as %+v, want %+v", got, want)
	}

	tracked.Apply(event("ACCOUNT", me, "*"))
	want.Account = ""
	if got := tracked.Self(); got != want {
		t.Fatalf("after signing out the roster knows the person as %+v, want %+v", got, want)
	}

	tracked.Apply(roster.Event{Command: "NICK", Nick: me, Me: "silt2", Params: []string{"silt2"}})
	want.Nick = "silt2"
	if got := tracked.Self(); got != want {
		t.Fatalf("after a new nick the roster knows the person as %+v, want %+v", got, want)
	}

	tracked.Reset()
	if got := tracked.Self(); got != (domain.Member{}) {
		t.Fatalf("after a reset the roster knows the person as %+v", got)
	}
}

func TestInlineNicksFollowChannelMembershipAndIRCBoundaries(t *testing.T) {
	r := joined(t, "silt Maple [afk] afk pine[away]~ A ø 林 𐐀 Cédar")
	r.Apply(event("JOIN", "Birch", "#elsewhere"))
	lines := []domain.Message{
		{Kind: domain.KindMessage, Text: "@maple, [MAPLE] and {afk}, pine{away}^"},
		{Kind: domain.KindNotice, Text: "A ø 林 𐐀 [𐐀] CÉDAR Birch"},
		{Kind: domain.KindAction, Text: "sees re-afk and afk_"},
		{Kind: domain.KindPart, Text: "silt"},
	}
	if got := r.InlineNicks("#Chat", lines); !slices.Equal(got, []string{"Cédar", "Maple", "[afk]", "pine[away]~", "𐐀"}) {
		t.Fatalf("unexpected names %v", got)
	}
	r.Apply(event("PART", "[afk]", "#chat"))
	if got := r.InlineNicks("#chat", lines); !slices.Equal(got, []string{"Cédar", "Maple", "afk", "pine[away]~", "𐐀"}) {
		t.Fatalf("after leaving %v", got)
	}
}
