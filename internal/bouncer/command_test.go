package bouncer

import (
	"errors"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/moderation"
)

func TestTheComposerUnderstandsTheCommandsOfAChatClient(t *testing.T) {
	channel := domain.Buffer{Name: "#lounge", Kind: domain.BufferChannel}
	server := domain.Buffer{Name: domain.ServerBufferName, Kind: domain.BufferServer}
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
		{"/part", channel, command{kind: commandPart, target: "#lounge"}},
		{"/part see you later", channel, command{kind: commandPart, target: "#lounge", text: "see you later"}},
		{"/part #help bye", server, command{kind: commandPart, target: "#help", text: "bye"}},
		{"/quote MODE silt +B", server, command{kind: commandQuote, text: "MODE silt +B"}},
		{"/RAW WHOIS zeph", server, command{kind: commandQuote, text: "WHOIS zeph"}},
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
		{"/dance", channel, ErrUnknownSlash},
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
