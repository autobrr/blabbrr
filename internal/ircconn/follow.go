package ircconn

import (
	"context"
	"errors"

	"github.com/ergochat/irc-go/ircmsg"
)

var ErrChannelConflict = errors.New("this channel name conflicts with another conversation on this network")

func (s *Session) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.registered {
		return 0
	}
	return s.generation
}

func (s *Session) FoldChannel(name string) string {
	return s.support().Fold(name)
}

func (s *Session) Follow(ctx context.Context, name string) (uint64, error) {
	generation := s.Generation()
	if generation == 0 {
		return 0, ErrOffline
	}
	mapping := s.support()
	folded := mapping.Fold(name)
	seat := s.roster.Seat(name, "", "")
	channel, known := s.configured(name)
	if (seat.Joined && mapping.Fold(seat.Name) != folded) || (known && mapping.Fold(channel.Name) != folded) {
		return 0, ErrChannelConflict
	}
	if seat.Joined {
		return generation, nil
	}
	if !known {
		channel = Channel{Name: name}
	}
	var refused error
	err := s.inquire(ctx, s.timing.AnswerWait, func(m ircmsg.Message) bool {
		switch m.Command {
		case "JOIN":
			return len(m.Params) > 0 && mapping.Fold(m.Params[0]) == folded && s.isSelf(m.Nick())
		case "403", "405", "407", "437", "470", "471", "473", "474", "475", "476", "477", "479", "489":
			if len(m.Params) < 3 || mapping.Fold(m.Params[1]) != folded {
				return false
			}
		case "FAIL":
			if len(m.Params) < 4 || m.Params[0] != "JOIN" || mapping.Fold(m.Params[2]) != folded {
				return false
			}
		default:
			return false
		}
		refused = RefusedError{Target: name, Reason: Plain(m.Params[len(m.Params)-1])}
		return true
	}, func() error {
		s.stopRetrying(name)
		return s.join(channel)
	})
	if err != nil {
		return 0, err
	}
	return generation, refused
}
