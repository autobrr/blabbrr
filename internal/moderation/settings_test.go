package moderation

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func replies(lines ...string) []Reply {
	var all []Reply
	for _, line := range lines {
		fields := strings.Fields(line)
		all = append(all, Reply{Command: fields[0], Params: append([]string{"me"}, fields[1:]...)})
	}
	return all
}

func read(t *testing.T, server string, answers []Reply) (string, string) {
	t.Helper()
	reading, err := ServerFrom(servers[server]).Read(Seat{Channel: "#c", Joined: true})
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	for _, ask := range reading.Asks() {
		asked = append(asked, ask.Command+" "+strings.Join(ask.Params, " "))
	}
	for _, answer := range answers {
		reading.Take(answer)
	}
	shown, err := json.Marshal(reading.Settings())
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(asked, " | "), string(shown)
}

func TestSettingsAreReadTheWayEachServerKeepsThem(t *testing.T) {
	cases := []struct {
		name    string
		server  string
		answers []Reply
		asks    string
		want    string
	}{
		{
			"solanum keeps quiets in a list of their own",
			"solanum",
			replies(
				"324 #c +ntkl hunter2 50", "329 #c 1700000000",
				"367 #c troll!*@* op!o@host 1700000000", "368 #c End",
				"728 #c q loud!*@* op 1700000001", "729 #c q End",
				"348 #c *!*@friend.example op 0", "349 #c End",
				"346 #c $a:pal op 1700000002", "347 #c End",
			),
			"MODE #c | MODE #c +b | MODE #c +q | MODE #c +e | MODE #c +I",
			`{"moderated":false,"inviteOnly":false,"topicLock":true,"key":"hunter2","limit":50,"lists":[` +
				`{"name":"bans","entries":[{"mask":"troll!*@*","by":"op","at":"2023-11-14T22:13:20Z"}]},` +
				`{"name":"quiets","entries":[{"mask":"loud!*@*","by":"op","at":"2023-11-14T22:13:21Z"}]},` +
				`{"name":"exemptions","entries":[{"mask":"*!*@friend.example","by":"op"}]},` +
				`{"name":"invexes","entries":[{"mask":"$a:pal","by":"op","at":"2023-11-14T22:13:22Z"}]}]}`,
		},
		{
			"unreal keeps quiets among the bans",
			"unreal",
			replies("324 #c +mi", "367 #c ~q:loud!*@* op 0", "367 #c troll!*@* op 0", "368 #c End", "348 #c x!*@* op 0", "349 #c End", "347 #c End"),
			"MODE #c | MODE #c +b | MODE #c +e | MODE #c +I",
			`{"moderated":true,"inviteOnly":true,"topicLock":false,"lists":[` +
				`{"name":"bans","entries":[{"mask":"troll!*@*","by":"op"}]},` +
				`{"name":"quiets","entries":[{"mask":"loud!*@*","by":"op"}]},` +
				`{"name":"exemptions","entries":[{"mask":"x!*@*","by":"op"}]},` +
				`{"name":"invexes","entries":[]}]}`,
		},
		{
			"inspircd mutes with m: and keeps a forward mode with an argument",
			"inspircd",
			replies("324 #c +Lnt #elsewhere", "367 #c m:loud!*@* op 0", "368 #c End", "349 #c End", "347 #c End"),
			"MODE #c | MODE #c +b | MODE #c +e | MODE #c +I",
			`{"moderated":false,"inviteOnly":false,"topicLock":true,"lists":[` +
				`{"name":"bans","entries":[]},{"name":"quiets","entries":[{"mask":"loud!*@*","by":"op"}]},{"name":"exemptions","entries":[]},{"name":"invexes","entries":[]}]}`,
		},
		{
			"a server that keeps only bans",
			"plain",
			replies("324 #c +n", "368 #c End"),
			"MODE #c | MODE #c +b",
			`{"moderated":false,"inviteOnly":false,"topicLock":false,"lists":[{"name":"bans","entries":[]}]}`,
		},
		{
			"a list only operators may see",
			"unreal",
			replies("324 #c +nt", "368 #c End", "482 #c You're not channel operator", "482 #c You're not channel operator"),
			"MODE #c | MODE #c +b | MODE #c +e | MODE #c +I",
			`{"moderated":false,"inviteOnly":false,"topicLock":true,"lists":[{"name":"bans","entries":[]},{"name":"quiets","entries":[]},` +
				`{"name":"exemptions","entries":[],"note":"Only channel operators can see this here."},` +
				`{"name":"invexes","entries":[],"note":"Only channel operators can see this here."}]}`,
		},
		{
			"a list the server does not know, answered before the list ahead of it",
			"unreal",
			replies("324 #c +n", "368 #c End", "472 I is unknown mode char to me", "349 #c End"),
			"MODE #c | MODE #c +b | MODE #c +e | MODE #c +I",
			`{"moderated":false,"inviteOnly":false,"topicLock":false,"lists":[{"name":"bans","entries":[]},{"name":"quiets","entries":[]},` +
				`{"name":"exemptions","entries":[]},{"name":"invexes","entries":[],"note":"This server does not keep this list."}]}`,
		},
		{
			"answers that never came",
			"solanum",
			replies("367 #c early!*@* op 0"),
			"MODE #c | MODE #c +b | MODE #c +q | MODE #c +e | MODE #c +I",
			`{"moderated":false,"inviteOnly":false,"topicLock":false,"lists":[` +
				`{"name":"bans","entries":[{"mask":"early!*@*","by":"op"}],"note":"The server did not send this list in time."},` +
				`{"name":"quiets","entries":[],"note":"The server did not send this list in time."},` +
				`{"name":"exemptions","entries":[],"note":"The server did not send this list in time."},` +
				`{"name":"invexes","entries":[],"note":"The server did not send this list in time."}],` +
				`"note":"The server did not say how the channel is set."}`,
		},
		{
			"answers about another channel",
			"plain",
			replies("324 #other +m", "367 #other x!*@* op 0", "368 #other End", "324 #c +i", "368 #c End"),
			"MODE #c | MODE #c +b",
			`{"moderated":false,"inviteOnly":true,"topicLock":false,"lists":[{"name":"bans","entries":[]}]}`,
		},
	}
	for _, each := range cases {
		asks, got := read(t, each.server, each.answers)
		if asks != each.asks {
			t.Errorf("%s: asked %q, want %q", each.name, asks, each.asks)
		}
		if got != each.want {
			t.Errorf("%s:\n got %s\nwant %s", each.name, got, each.want)
		}
	}
}

func TestAReadingIsDoneOnlyWhenEveryAnswerIsIn(t *testing.T) {
	if _, err := ServerFrom(servers["plain"]).Read(Seat{Channel: "#c"}); Sentence(err) != "You are not in #c." {
		t.Errorf("reading a channel you are not in says %v", err)
	}
	reading, err := ServerFrom(servers["plain"]).Read(Seat{Channel: "#c", Joined: true})
	if err != nil {
		t.Fatal(err)
	}
	if reading.Done() {
		t.Fatal("done before any answer")
	}
	for _, answer := range replies("324 #c +n", "001 #c hi", "368 #c End") {
		if answer.Command == "001" {
			if reading.Take(answer) {
				t.Error("took a line that is not about the channel settings")
			}
			continue
		}
		if !reading.Take(answer) {
			t.Errorf("did not take %v", answer)
		}
	}
	if !reading.Done() {
		t.Error("not done after every answer")
	}
	if reading.Take(Reply{Command: "368", Params: []string{"me", "#c", "End"}}) {
		t.Error("took a second end of the ban list")
	}
}
