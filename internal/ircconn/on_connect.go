package ircconn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type connectReply struct {
	step            int
	command, target string
	expires         time.Time
	fallback        bool
}

func (s *Session) joinsOnConnect(name string) bool {
	support := s.support()
	for _, m := range s.config.OnConnect {
		if m.Command == "SAJOIN" && (len(m.Params) == 1 || s.isSelf(m.Params[0])) && support.Fold(m.Params[len(m.Params)-1]) == support.Fold(name) {
			return true
		}
	}
	return false
}

func (s *Session) runConnect(ctx context.Context, connection string, deferred []Channel) {
	confirmed := false
	for i, m := range s.config.OnConnect {
		if ctx.Err() != nil {
			return
		}
		var err error
		if m.Command == "OPER" {
			err = s.SignInOperator(ctx, connection, m.Params[0], m.Params[1])
			confirmed = err == nil
		} else {
			if s.limiter.Wait(ctx) != nil {
				return
			}
			err = s.sendConnect(ctx, connection, i+1, m, confirmed, &deferred)
		}
		if err != nil && ctx.Err() == nil {
			reason := "The command could not be sent."
			switch {
			case errors.Is(err, ErrOperatorTLS):
				reason = "IRC operator sign-in needs verified TLS or a loopback connection."
			case errors.Is(err, ErrUnanswered):
				reason = "IRC operator sign-in timed out."
			case m.Command == "OPER":
				reason = "IRC operator sign-in failed."
			case m.Command == "SAJOIN":
				reason = "Skipped /sajoin. IRC operator status is required."
			}
			s.connectError(i+1, reason)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() == nil && s.connection == connection {
		for _, channel := range deferred {
			s.joinSavedLocked(channel.Name)
		}
	}
}

func (s *Session) sendConnect(ctx context.Context, connection string, step int, m ircmsg.Message, confirmed bool, deferred *[]Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || connection != s.connection || !s.registered {
		return ErrOffline
	}
	target := m.Params[0]
	reply := connectReply{step: step, command: m.Command, target: target, expires: time.Now().Add(s.timing.AnswerWait)}
	switch m.Command {
	case "MODE":
		m.Params = []string{s.conn.CurrentNick(), m.Params[1]}
	case "PRIVMSG":
		self := s.isSelf(target)
		if self || s.caps[echoCap] {
			s.expectLocked(&awaited{command: "PRIVMSG", target: target, payload: m.Params[1], hidden: true, private: true, selfCopy: self && s.caps[echoCap]})
		}
	case "SAJOIN":
		if !confirmed || !s.operator {
			return ErrRefused
		}
		reply.target = m.Params[len(m.Params)-1]
		if len(m.Params) == 1 || s.isSelf(target) {
			if index := slices.IndexFunc(*deferred, named(reply.target)); index >= 0 {
				if !slices.ContainsFunc(s.channels, named(reply.target)) {
					return nil
				}
				reply.fallback = true
			}
		}
	default:
		return ErrRefused
	}
	if err := s.conn.SendIRCMessage(m); err != nil {
		return err
	}
	if reply.fallback {
		*deferred = slices.DeleteFunc(*deferred, named(reply.target))
		time.AfterFunc(s.timing.AnswerWait, func() { s.expireJoin(connection, step) })
	}
	s.connectReplies = append(s.connectReplies, reply)
	return nil
}

func (s *Session) joinSavedLocked(name string) {
	if index := slices.IndexFunc(s.channels, named(name)); index >= 0 && !s.roster.Seat(name, "", "").Joined {
		_ = s.join(s.channels[index])
	}
}

func (s *Session) expireJoin(connection string, step int) {
	s.mu.Lock()
	i := slices.IndexFunc(s.connectReplies, func(r connectReply) bool { return r.step == step })
	if s.connection != connection || i < 0 {
		s.mu.Unlock()
		return
	}
	r := s.connectReplies[i]
	s.connectReplies = slices.Delete(s.connectReplies, i, i+1)
	s.joinSavedLocked(r.target)
	s.mu.Unlock()
	s.connectError(step, "The server did not confirm /sajoin in time.")
}

func (s *Session) connectError(step int, reason string) {
	s.sink.Line(Line{Kind: domain.KindError, Text: fmt.Sprintf("On connect step %d. %s", step, reason), Time: time.Now()})
}

func (s *Session) connectAnswer(m ircmsg.Message) bool {
	if len(s.config.OnConnect) == 0 || len(m.Params) == 0 || m.HasTag("batch") || m.HasTag("label") {
		return false
	}
	if m.Command == "JOIN" && !s.isSelf(m.Nick()) {
		return false
	}
	s.mu.Lock()
	index := slices.IndexFunc(s.connectReplies, func(r connectReply) bool {
		if !r.fallback && time.Now().After(r.expires) {
			return false
		}
		switch m.Command {
		case "JOIN":
			return r.command == "SAJOIN" && domain.Fold(m.Params[0]) == domain.Fold(r.target)
		case "FAIL":
			return strings.EqualFold(m.Params[0], r.command)
		case "421", "461", "400", "263":
			return len(m.Params) > 1 && strings.EqualFold(m.Params[1], r.command)
		case "501", "502":
			return r.command == "MODE"
		case "481":
			return r.command == "SAJOIN"
		case "401", "403", "404", "405", "476", "471", "473", "474", "475", "477", "482", "442", "443":
			return len(m.Params) > 1 && slices.ContainsFunc(m.Params[1:], func(param string) bool { return domain.Fold(param) == domain.Fold(r.target) })
		}
		return false
	})
	if index < 0 {
		s.mu.Unlock()
		return false
	}
	r := s.connectReplies[index]
	s.connectReplies = slices.Delete(s.connectReplies, index, index+1)
	if m.Command != "JOIN" && r.fallback {
		s.joinSavedLocked(r.target)
	}
	s.mu.Unlock()
	if m.Command != "JOIN" {
		s.connectError(r.step, "The server refused the command.")
	}
	return true
}
