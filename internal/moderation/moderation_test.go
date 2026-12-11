package moderation

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var servers = map[string]map[string]string{
	"solanum":  {"PREFIX": "(ov)@+", "CHANMODES": "eIbq,k,flj,CFLMPQScgimnprstuz", "EXTBAN": "$,ajrxz", "TOPICLEN": "390"},
	"unreal":   {"PREFIX": "(qaohv)~&@%+", "CHANMODES": "beI,fkL,lFH,cdimnprstzCDGKMNOPQRSTVZ", "EXTBAN": "~,acfjmnpqrtCGOST"},
	"inspircd": {"PREFIX": "(Yqaohv)!~&@%+", "CHANMODES": "IXbegw,k,FHJLfjl,ACKMNOPQRSTcimnprstz", "EXTBAN": ",ACNOQRSTUcjmnprsuwz"},
	"plain":    {"PREFIX": "(ov)@+", "CHANMODES": "b,k,l,imnpst"},
	"keyed":    {"PREFIX": "(ov)@+", "CHANMODES": "b,k,l,imnpst", "KEYLEN": "8"},
	"bare":     {"PREFIX": "(ov)@+", "CHANMODES": "b,,,ns"},
}

func present(roles ...domain.Role) Person {
	return Person{Host: "user.example", Roles: roles, Present: true}
}

func signedIn() Person {
	them := present()
	them.Account = "spamco"
	return them
}

func TestTheServerSaysWhatItCanDoByAccount(t *testing.T) {
	cases := map[string]string{
		"solanum":  "ban $a:, quiet $a:",
		"unreal":   "ban ~a:",
		"inspircd": "ban R:",
		"plain":    "",
		"bare":     "",
	}
	for name, want := range cases {
		masks := ServerFrom(servers[name]).AccountMasks()
		var got []string
		for _, kind := range slices.Sorted(maps.Keys(masks)) {
			got = append(got, string(kind)+" "+masks[kind])
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: by account it offers %v, want %s", name, got, want)
		}
	}
	if got := ServerFrom(map[string]string{"CHANMODES": "e,k,l,imnpst", "EXTBAN": "$,a"}).AccountMasks(); got != nil {
		t.Errorf("a server with no ban list bans no account, got %v", got)
	}
}

func lines(steps []Step) string {
	var all []string
	for _, step := range steps {
		all = append(all, step.Command+" "+strings.Join(step.Params, " "))
	}
	return strings.Join(all, " | ")
}

func TestEachServerGetsTheLinesItUnderstands(t *testing.T) {
	cases := []struct {
		name   string
		server string
		me     domain.Role
		them   Person
		action Action
		want   string
	}{
		{"a kick carries its reason", "solanum", domain.RoleOp, present(), Action{Kind: Kick, Nick: "spammer", Reason: " flooding "}, "KICK #c spammer flooding"},
		{"a kick with no reason sends none", "solanum", domain.RoleOp, present(), Action{Kind: Kick, Nick: "spammer"}, "KICK #c spammer"},
		{"a ban names the nick by default", "solanum", domain.RoleOp, present(), Action{Kind: Ban, Nick: "spammer"}, "MODE #c +b spammer!*@*"},
		{"a ban can reach the host", "solanum", domain.RoleOp, present(), Action{Kind: Ban, Nick: "spammer", Reach: ReachHost}, "MODE #c +b *!*@user.example"},
		{"a ban that kicks bans first", "unreal", domain.RoleHalfop, present(), Action{Kind: Ban, Nick: "spammer", Kick: true, Reason: "bye"}, "MODE #c +b spammer!*@* | KICK #c spammer bye"},
		{"a ban for someone who left does not kick", "solanum", domain.RoleOp, Person{}, Action{Kind: Ban, Nick: "spammer", Kick: true}, "MODE #c +b spammer!*@*"},
		{"solanum bans an account with its own extban", "solanum", domain.RoleOp, signedIn(), Action{Kind: Ban, Nick: "spammer", Reach: ReachAccount}, "MODE #c +b $a:spamco"},
		{"unreal bans an account", "unreal", domain.RoleOp, signedIn(), Action{Kind: Ban, Nick: "spammer", Reach: ReachAccount}, "MODE #c +b ~a:spamco"},
		{"inspircd bans an account with R, since its a is something else", "inspircd", domain.RoleOp, signedIn(), Action{Kind: Ban, Nick: "spammer", Reach: ReachAccount}, "MODE #c +b R:spamco"},
		{"solanum quiets an account on its quiet list", "solanum", domain.RoleOp, signedIn(), Action{Kind: Quiet, Nick: "spammer", Reach: ReachAccount}, "MODE #c +q $a:spamco"},
		{"a ban can take a mask as it is", "solanum", domain.RoleOp, Person{}, Action{Kind: Ban, Mask: "$a:troll"}, "MODE #c +b $a:troll"},
		{"lifting a ban removes the same mask", "solanum", domain.RoleOp, Person{}, Action{Kind: Unban, Nick: "spammer"}, "MODE #c -b spammer!*@*"},
		{"solanum quiets with its own list", "solanum", domain.RoleOp, present(), Action{Kind: Quiet, Nick: "loud"}, "MODE #c +q loud!*@*"},
		{"unreal quiets with an extban", "unreal", domain.RoleOp, present(), Action{Kind: Quiet, Nick: "loud"}, "MODE #c +b ~q:loud!*@*"},
		{"inspircd quiets with its mute extban, since its q is a rank", "inspircd", domain.RoleOp, present(), Action{Kind: Quiet, Nick: "loud"}, "MODE #c +b m:loud!*@*"},
		{"lifting a quiet uses the same form", "unreal", domain.RoleOp, present(), Action{Kind: Unquiet, Nick: "loud"}, "MODE #c -b ~q:loud!*@*"},
		{"op is a mode on the nick", "solanum", domain.RoleOp, present(), Action{Kind: Op, Nick: "friend"}, "MODE #c +o friend"},
		{"voice from a half-operator", "unreal", domain.RoleHalfop, present(), Action{Kind: Voice, Nick: "friend"}, "MODE #c +v friend"},
		{"taking voice", "solanum", domain.RoleOp, present(domain.RoleVoice), Action{Kind: Devoice, Nick: "friend"}, "MODE #c -v friend"},
		{"anyone may try the topic", "solanum", "", Person{}, Action{Kind: Topic, Text: " Welcome "}, "TOPIC #c Welcome"},
		{"an empty topic clears it", "solanum", domain.RoleOp, Person{}, Action{Kind: Topic}, "TOPIC #c "},
		{"an invite names the nick first", "solanum", "", Person{}, Action{Kind: Invite, Nick: "friend"}, "INVITE friend #c"},
		{"giving op to someone who has it does nothing", "solanum", domain.RoleOp, present(domain.RoleOp, domain.RoleVoice), Action{Kind: Op, Nick: "friend"}, ""},
		{"taking op from someone without it does nothing", "solanum", domain.RoleOp, present(domain.RoleVoice), Action{Kind: Deop, Nick: "friend"}, ""},
		{"voice for an op who lacks it is still sent", "solanum", domain.RoleOp, present(domain.RoleOp), Action{Kind: Voice, Nick: "friend"}, "MODE #c +v friend"},
		{"moderation on", "solanum", domain.RoleOp, Person{}, Action{Kind: Moderated, On: true}, "MODE #c +m"},
		{"invite-only off", "unreal", domain.RoleHalfop, Person{}, Action{Kind: InviteOnly}, "MODE #c -i"},
		{"a topic lock", "inspircd", domain.RoleOp, Person{}, Action{Kind: TopicLock, On: true}, "MODE #c +t"},
		{"a key", "solanum", domain.RoleOp, Person{}, Action{Kind: Key, On: true, Text: " hunter2 "}, "MODE #c +k hunter2"},
		{"lifting a key repeats it", "solanum", domain.RoleOp, Person{}, Action{Kind: Key, Text: "hunter2"}, "MODE #c -k hunter2"},
		{"lifting a key blabbrr never saw", "solanum", domain.RoleOp, Person{}, Action{Kind: Key}, "MODE #c -k *"},
		{"a user limit", "plain", domain.RoleOp, Person{}, Action{Kind: Limit, On: true, Text: "50"}, "MODE #c +l 50"},
		{"no user limit", "plain", domain.RoleOp, Person{}, Action{Kind: Limit, Text: "50"}, "MODE #c -l"},
		{"lifting an exception", "solanum", domain.RoleOp, Person{}, Action{Kind: Unexempt, Mask: "*!*@friend.example"}, "MODE #c -e *!*@friend.example"},
		{"lifting an invite exception", "unreal", domain.RoleOp, Person{}, Action{Kind: Uninvex, Mask: "$a:friend"}, "MODE #c -I $a:friend"},
		{"lifting a quiet from its list", "unreal", domain.RoleOp, Person{}, Action{Kind: Unquiet, Mask: "loud!*@*"}, "MODE #c -b ~q:loud!*@*"},
	}
	for _, each := range cases {
		steps, err := ServerFrom(servers[each.server]).Plan(Seat{Channel: "#c", Joined: true, Me: each.me, Them: each.them}, each.action)
		if err != nil {
			t.Errorf("%s: refused with %v", each.name, err)
			continue
		}
		if got := lines(steps); got != each.want {
			t.Errorf("%s: sent %q, want %q", each.name, got, each.want)
		}
	}
}

func TestWhatCannotBeDoneIsRefusedInPlainWords(t *testing.T) {
	cases := []struct {
		name   string
		server string
		me     domain.Role
		them   Person
		action Action
		want   string
	}{
		{"voice cannot kick", "solanum", domain.RoleVoice, present(), Action{Kind: Kick, Nick: "x"}, "You need to be at least a half-operator in #c to kick someone."},
		{"a half-operator cannot give op", "unreal", domain.RoleHalfop, present(), Action{Kind: Op, Nick: "x"}, "You need to be at least an operator in #c to give op."},
		{"a half-operator cannot kick an op", "unreal", domain.RoleHalfop, present(domain.RoleOp), Action{Kind: Kick, Nick: "boss"}, "boss outranks you in #c."},
		{"an op cannot quiet the owner", "unreal", domain.RoleOp, present(domain.RoleOwner), Action{Kind: Quiet, Nick: "boss"}, "boss outranks you in #c."},
		{"a server without quiet says so", "plain", domain.RoleOp, present(), Action{Kind: Quiet, Nick: "x"}, "This server has no way to quiet someone. Ban them instead."},
		{"no one to kick", "solanum", domain.RoleOp, Person{}, Action{Kind: Kick}, "Say who to kick."},
		{"no ban to lift", "solanum", domain.RoleOp, Person{}, Action{Kind: Unban}, "Say whose ban to lift."},
		{"a kick for someone who is not there", "solanum", domain.RoleOp, Person{}, Action{Kind: Kick, Nick: "gone"}, "gone is not in #c."},
		{"op for someone who is not there", "solanum", domain.RoleOp, Person{}, Action{Kind: Op, Nick: "gone"}, "gone is not in #c."},
		{"an invite for someone already there", "solanum", domain.RoleOp, present(), Action{Kind: Invite, Nick: "here"}, "here is already in #c."},
		{"a host ban before the host is known", "solanum", domain.RoleOp, Person{Present: true}, Action{Kind: Ban, Nick: "x", Reach: ReachHost}, "blabbrr does not know where x connects from yet. Ban the nick instead."},
		{"an account ban before the account is known", "solanum", domain.RoleOp, present(), Action{Kind: Ban, Nick: "x", Reach: ReachAccount}, "blabbrr does not know which account x is signed in to."},
		{"an account ban where the server has none", "plain", domain.RoleOp, signedIn(), Action{Kind: Ban, Nick: "x", Reach: ReachAccount}, "This server cannot ban by account."},
		{"an account quiet where quiets are extbans", "unreal", domain.RoleOp, signedIn(), Action{Kind: Quiet, Nick: "x", Reach: ReachAccount}, "This server cannot quiet by account."},
		{"a mask for everyone", "solanum", domain.RoleOp, Person{}, Action{Kind: Ban, Mask: "*!*@*"}, "*!*@* would match everyone."},
		{"a nick that hides a second command", "solanum", domain.RoleOp, present(), Action{Kind: Kick, Nick: "x\r\nQUIT"}, `"x\r\nQUIT" is not a nick.`},
		{"a topic that is too long", "solanum", domain.RoleOp, Person{}, Action{Kind: Topic, Text: strings.Repeat("é", 391)}, "A topic can be at most 390 characters here."},
		{"a topic on two lines", "solanum", domain.RoleOp, Person{}, Action{Kind: Topic, Text: "one\ntwo"}, "A topic has to be one line."},
		{"nothing to do", "solanum", domain.RoleOp, Person{}, Action{}, "Say what to do."},
		{"a channel you are not in", "solanum", "", Person{}, Action{Kind: Topic, Text: "hi"}, "You are not in #c."},
		{"something blabbrr does not know", "solanum", domain.RoleOp, Person{}, Action{Kind: "smite", Nick: "x"}, "blabbrr does not know how to smite."},
		{"voice cannot moderate", "solanum", domain.RoleVoice, Person{}, Action{Kind: Moderated, On: true}, "You need to be at least a half-operator in #c to change who may talk."},
		{"a key with a space", "solanum", domain.RoleOp, Person{}, Action{Kind: Key, On: true, Text: "two words"}, "A key cannot have spaces or commas, or start with a colon."},
		{"a key that starts with a colon", "solanum", domain.RoleOp, Person{}, Action{Kind: Key, On: true, Text: ":x"}, "A key cannot have spaces or commas, or start with a colon."},
		{"an empty key", "solanum", domain.RoleOp, Person{}, Action{Kind: Key, On: true}, "Say what the key should be."},
		{"a key that is too long", "keyed", domain.RoleOp, Person{}, Action{Kind: Key, On: true, Text: "abcdefghi"}, "A key can be at most 8 characters here."},
		{"a limit of zero", "solanum", domain.RoleOp, Person{}, Action{Kind: Limit, On: true, Text: "0"}, "A user limit has to be a whole number above zero."},
		{"a limit that is not a number", "solanum", domain.RoleOp, Person{}, Action{Kind: Limit, On: true, Text: "lots"}, "A user limit has to be a whole number above zero."},
		{"no exception list here", "plain", domain.RoleOp, Person{}, Action{Kind: Unexempt, Mask: "x!*@*"}, "This server has no way to lift an exception."},
		{"no exception named", "solanum", domain.RoleOp, Person{}, Action{Kind: Unexempt}, "Say which exception to lift."},
	}
	for _, each := range cases {
		steps, err := ServerFrom(servers[each.server]).Plan(Seat{Channel: "#c", Joined: each.want != "You are not in #c.", Me: each.me, Them: each.them}, each.action)
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s: planned %q, want a refusal", each.name, lines(steps))
			continue
		}
		if got := strings.TrimPrefix(err.Error(), ErrRefused.Error()+": "); got != each.want {
			t.Errorf("%s: said %q, want %q", each.name, got, each.want)
		}
	}
}

func TestWhatYouMayDoFollowsYourRankAndTheServer(t *testing.T) {
	cases := []struct {
		server string
		me     domain.Role
		want   []Kind
	}{
		{"solanum", "", []Kind{Topic, Invite}},
		{"solanum", domain.RoleVoice, []Kind{Topic, Invite}},
		{"unreal", domain.RoleHalfop, []Kind{Kick, Ban, Unban, Quiet, Unquiet, Voice, Devoice, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit, Unexempt, Uninvex}},
		{"solanum", domain.RoleOp, []Kind{Kick, Ban, Unban, Quiet, Unquiet, Op, Deop, Voice, Devoice, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit, Unexempt, Uninvex}},
		{"plain", domain.RoleOp, []Kind{Kick, Ban, Unban, Op, Deop, Voice, Devoice, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit}},
		{"inspircd", domain.RoleOwner, []Kind{Kick, Ban, Unban, Quiet, Unquiet, Op, Deop, Voice, Devoice, Topic, Invite, Moderated, InviteOnly, TopicLock, Key, Limit, Unexempt, Uninvex}},
		{"bare", domain.RoleOp, []Kind{Kick, Ban, Unban, Op, Deop, Voice, Devoice, Topic, Invite}},
	}
	for _, each := range cases {
		if got := ServerFrom(servers[each.server]).Powers(each.me); !slices.Equal(got, each.want) {
			t.Errorf("%s as %q may %v, want %v", each.server, each.me, got, each.want)
		}
	}
}

func TestAStepIsSettledOnlyByItsOwnAnswer(t *testing.T) {
	plan := func(action Action, them Person) Step {
		steps, err := ServerFrom(servers["unreal"]).Plan(Seat{Channel: "#c", Joined: true, Me: domain.RoleOp, Them: them}, action)
		if err != nil || len(steps) == 0 {
			t.Fatalf("planning %+v failed: %v", action, err)
		}
		return steps[0]
	}
	kick := plan(Action{Kind: Kick, Nick: "Spammer"}, present())
	quiet := plan(Action{Kind: Quiet, Nick: "loud"}, present())
	op := plan(Action{Kind: Op, Nick: "friend"}, present())
	topic := plan(Action{Kind: Topic, Text: "hi"}, Person{})
	invite := plan(Action{Kind: Invite, Nick: "friend"}, Person{})
	moderated := plan(Action{Kind: Moderated, On: true}, Person{})
	key := plan(Action{Kind: Key, On: true, Text: "hunter2"}, Person{})
	unlimited := plan(Action{Kind: Limit}, Person{})
	cases := []struct {
		name    string
		step    Step
		reply   Reply
		settled bool
		refusal string
	}{
		{"the kick echo from me", kick, Reply{Nick: "ME", Command: "KICK", Params: []string{"#C", "spammer", "bye"}}, true, ""},
		{"a kick by someone else", kick, Reply{Nick: "other", Command: "KICK", Params: []string{"#c", "spammer"}}, false, ""},
		{"a kick of someone else", kick, Reply{Nick: "me", Command: "KICK", Params: []string{"#c", "friend"}}, false, ""},
		{"a quiet the server wrote its own way", quiet, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "+b", "~quiet:loud!*@*"}}, true, ""},
		{"a ban is not the quiet being lifted", quiet, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "-b", "~quiet:loud!*@*"}}, false, ""},
		{"op inside a longer change", op, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "+vo", "x", "friend"}}, true, ""},
		{"op for someone else", op, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "+o", "x"}}, false, ""},
		{"the topic echo", topic, Reply{Nick: "me", Command: "TOPIC", Params: []string{"#c", "hi"}}, true, ""},
		{"the invite answer", invite, Reply{Command: "341", Params: []string{"me", "friend", "#c"}}, true, ""},
		{"not an operator", kick, Reply{Command: "482", Params: []string{"me", "#c", "You're not channel operator"}}, true, "You need to be a channel operator in #c for that."},
		{"not an operator elsewhere", kick, Reply{Command: "482", Params: []string{"me", "#other", "You're not channel operator"}}, false, ""},
		{"a send error in the same channel is not about the kick", kick, Reply{Command: "404", Params: []string{"me", "#c", "Cannot send to channel"}}, false, ""},
		{"they left first", kick, Reply{Command: "441", Params: []string{"me", "Spammer", "#c", "They aren't on that channel"}}, true, "Spammer is not in #c."},
		{"a protected user", kick, Reply{Command: "484", Params: []string{"me", "spammer", "#c", "Cannot kick protected user"}}, true, "Spammer is protected in #c."},
		{"an unknown mode letter", quiet, Reply{Command: "472", Params: []string{"me", "b", "is unknown mode char to me"}}, true, "This server does not know that mode."},
		{"anything else is passed on", invite, Reply{Command: "518", Params: []string{"me", "friend", "#c", "Invites are off"}}, true, "The server said no: Invites are off"},
		{"a welcome line", kick, Reply{Command: "001", Params: []string{"me", "#c"}}, false, ""},
		{"moderation turned on", moderated, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "+nm"}}, true, ""},
		{"moderation turned off is not turning it on", moderated, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "-m"}}, false, ""},
		{"the key the server echoes", key, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "+k", "hunter2"}}, true, ""},
		{"a key already set", key, Reply{Command: "467", Params: []string{"me", "#c", "Channel key already set"}}, true, "The server said no: Channel key already set"},
		{"the limit lifted", unlimited, Reply{Nick: "me", Command: "MODE", Params: []string{"#c", "-l"}}, true, ""},
	}
	for _, each := range cases {
		settled, err := each.step.Settles(each.reply, "me")
		refusal := ""
		if err != nil {
			if !errors.Is(err, ErrRefused) {
				t.Errorf("%s: %v is not a refusal", each.name, err)
			}
			refusal = strings.TrimPrefix(err.Error(), ErrRefused.Error()+": ")
		}
		if settled != each.settled || refusal != each.refusal {
			t.Errorf("%s: settled=%v %q, want settled=%v %q", each.name, settled, refusal, each.settled, each.refusal)
		}
	}
	if err := quiet.Unanswered(); !errors.Is(err, ErrNoAnswer) || !strings.Contains(err.Error(), "may be set already") {
		t.Errorf("a quiet with no answer says %v", err)
	}
}
