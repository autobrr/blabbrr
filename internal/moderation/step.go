package moderation

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const unconfirmed = "The server did not answer in time. Look in the channel to see if it went through."

type Step struct {
	Command string
	Params  []string
	channel string
	target  string
	sign    byte
	letter  byte
	rank    bool
	silence string
}

type Reply struct {
	Nick    string
	Command string
	Params  []string
}

var unrelated = map[int]bool{404: true, 405: true, 471: true, 473: true, 474: true, 475: true, 477: true}

func (s Step) Settles(reply Reply, me string) (bool, error) {
	if code, err := strconv.Atoi(reply.Command); err == nil {
		return s.answered(code, reply.Params)
	}
	if domain.Fold(reply.Nick) != domain.Fold(me) || reply.Command != s.Command || len(reply.Params) == 0 || domain.Fold(reply.Params[0]) != domain.Fold(s.channel) {
		return false, nil
	}
	switch s.Command {
	case "KICK":
		return len(reply.Params) >= 2 && domain.Fold(reply.Params[1]) == domain.Fold(s.target), nil
	case "TOPIC":
		return true, nil
	case "MODE":
		return len(reply.Params) >= 2 && s.changedBy(reply.Params[1], reply.Params[2:]), nil
	}
	return false, nil
}

func (s Step) Unanswered() error {
	return fmt.Errorf("%w: %s", ErrNoAnswer, s.silence)
}

func (s Step) changedBy(changes string, arguments []string) bool {
	adding := true
	found := false
	for index := range len(changes) {
		switch letter := changes[index]; {
		case letter == '+' || letter == '-':
			adding = letter == '+'
		case letter == s.letter && adding == (s.sign == '+'):
			found = true
		}
	}
	if !found || !s.rank {
		return found
	}
	for _, argument := range arguments {
		if domain.Fold(argument) == domain.Fold(s.target) {
			return true
		}
	}
	return false
}

func (s Step) answered(code int, params []string) (bool, error) {
	if code == 341 {
		return s.Command == "INVITE" && len(params) >= 3 && domain.Fold(params[1]) == domain.Fold(s.target) && domain.Fold(params[2]) == domain.Fold(s.channel), nil
	}
	if code < 400 || code > 599 || unrelated[code] || len(params) < 2 {
		return false, nil
	}
	if !s.mentioned(code, params[1:len(params)-1]) {
		return false, nil
	}
	return true, s.refusal(code, params[len(params)-1])
}

func (s Step) mentioned(code int, middle []string) bool {
	for _, param := range middle {
		folded := domain.Fold(param)
		switch {
		case folded == domain.Fold(s.channel), s.target != "" && folded == domain.Fold(s.target):
			return true
		case code == 472 && s.letter != 0 && param == string(s.letter):
			return true
		case code == 461 && strings.EqualFold(param, s.Command):
			return true
		}
	}
	return false
}

func (s Step) refusal(code int, said string) error {
	switch code {
	case 482:
		return refuse("You need to be a channel operator in %s for that.", s.channel)
	case 441:
		return refuse("%s is not in %s.", s.target, s.channel)
	case 401:
		return refuse("No one is using the nick %s right now.", s.target)
	case 403:
		return refuse("%s does not exist.", s.channel)
	case 442:
		return refuse("You are not in %s.", s.channel)
	case 443:
		return refuse("%s is already in %s.", s.target, s.channel)
	case 478:
		return refuse("The list for %s is full. Lift an old entry first.", s.channel)
	case 472:
		return refuse("This server does not know that mode.")
	case 484:
		return refuse("%s is protected in %s.", s.target, s.channel)
	case 481:
		return refuse("Only a server operator can do that.")
	}
	if said = strings.TrimSpace(said); said != "" {
		return refuse("The server said no: %s", said)
	}
	return refuse("The server said no.")
}
