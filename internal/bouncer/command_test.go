package bouncer

import (
	"errors"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/moderation"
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
		{"\u0085 /me waves", channel, command{kind: commandAction, target: "#lounge", text: "waves"}},
		{"\uFEFF//slash at the start", channel, command{kind: commandSay, target: "#lounge", text: "/slash at the start"}},
		{"\u0085hello", channel, command{kind: commandSay, target: "#lounge", text: "\u0085hello"}},
		{"/msg NickServ  help  register", server, command{kind: commandMessage, target: "NickServ", text: "help  register"}},
		{"/query zeph hi", channel, command{kind: commandMessage, target: "zeph", text: "hi", opens: true}},
		{"/join #redacted", server, command{kind: commandJoin, target: "#redacted"}},
		{"/join beyondhd s3cret", server, command{kind: commandJoin, target: "#beyondhd", key: "s3cret"}},
		{"/part", channel, command{kind: commandPart, target: "#lounge"}},
		{"/part see you later", channel, command{kind: commandPart, target: "#lounge", text: "see you later"}},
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
