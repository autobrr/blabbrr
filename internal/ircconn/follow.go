package ircconn

import (
	"context"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Session) Follow(ctx context.Context, name string) (alreadyJoined bool, err error) {
	folded := domain.Fold(name)
	if s.online() && s.seat(name, "").Joined {
		return true, nil
	}
	channel, known := s.configured(name)
	if !known {
		channel = Channel{Name: name}
	}
	var refused error
	err = s.inquire(ctx, s.timing.AnswerWait, func(m ircmsg.Message) bool {
		switch m.Command {
		case "JOIN":
			return len(m.Params) > 0 && domain.Fold(m.Params[0]) == folded && s.isSelf(m.Nick())
		case "403", "405", "407", "437", "470", "471", "473", "474", "475", "476", "477", "479", "489":
			if len(m.Params) < 3 || domain.Fold(m.Params[1]) != folded {
				return false
			}
		case "FAIL":
			if len(m.Params) < 4 || m.Params[0] != "JOIN" || domain.Fold(m.Params[2]) != folded {
				return false
			}
		default:
			return false
		}
		refused = RefusedError{Target: name, Reason: Plain(m.Params[len(m.Params)-1])}
		return true
	}, func() error { return s.join(channel) })
	if err != nil {
		return false, err
	}
	return false, refused
}
