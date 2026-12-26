package bouncer

import (
	"context"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// ErrOwnCall marks a command that has its own bouncer call, so the change it
// makes is saved and shown everywhere.
var ErrOwnCall = errors.New("bouncer: this command has its own call")

type RawOutcome int

const (
	// RawForwarded went to the server. Replies arrive until Done closes.
	RawForwarded RawOutcome = iota
	// RawAnswered was handled by blabbrr, which already passed on the reply.
	RawAnswered
	// RawDetach asks the downstream client to disconnect. The network stays
	// connected.
	RawDetach
	// RawLocal belongs to the downstream connection itself, such as CAP or
	// PASS, and never reaches the network.
	RawLocal
)

type RawResult struct {
	Outcome RawOutcome
	// Done closes once every reply has been passed to the caller.
	Done <-chan struct{}
}

// Raw takes one line a downstream IRC client sent for a network and passes
// the replies that answer it to reply, which must not block.
//
// QUIT detaches only the client. AWAY sets the person's own away message, so
// it outlasts auto away. PRIVMSG, NOTICE, JOIN, PART and NICK return
// ErrOwnCall. Everything else goes to the server as typed.
func (b *Bouncer) Raw(ctx context.Context, id domain.NetworkID, line string, reply func(ircconn.Answer)) (RawResult, error) {
	command, params, err := ircconn.ParseCommand(line)
	if err != nil {
		return RawResult{}, fmt.Errorf("%w: a raw line is one line of text", ErrInvalid)
	}
	answered := RawResult{Outcome: RawAnswered, Done: closed()}
	switch command {
	case "QUIT":
		return RawResult{Outcome: RawDetach, Done: closed()}, nil
	case "CAP", "PASS", "USER", "AUTHENTICATE", "PONG":
		return RawResult{Outcome: RawLocal, Done: closed()}, nil
	case "PRIVMSG", "NOTICE", "JOIN", "PART", "NICK":
		return RawResult{}, fmt.Errorf("%w: %s", ErrOwnCall, command)
	case "AWAY":
		text := ""
		if len(params) > 0 {
			text = params[0]
		}
		if len(text) > domain.MaxAwayLength {
			return RawResult{}, fmt.Errorf("%w: an away message is at most %d characters", ErrInvalid, domain.MaxAwayLength)
		}
		if _, err := b.away(ctx, id, text); err != nil {
			return RawResult{}, err
		}
		running, err := b.running(id)
		if err != nil {
			return RawResult{}, err
		}
		nick := b.statusOf(running).Nick
		if text == "" {
			reply(ircconn.Answer{Command: "305", Params: []string{nick, "You are no longer marked as being away"}})
		} else {
			reply(ircconn.Answer{Command: "306", Params: []string{nick, "You have been marked as being away"}})
		}
		return answered, nil
	}
	return afterMove(ctx, b, id, gateWaitIRC, func() (RawResult, error) { return b.forward(ctx, id, line, reply) })
}

func (b *Bouncer) forward(ctx context.Context, id domain.NetworkID, line string, reply func(ircconn.Answer)) (RawResult, error) {
	session, sent, err := b.speaker(id)
	if err != nil {
		return RawResult{}, err
	}
	defer sent()
	done, err := session.Passthrough(ctx, line, reply)
	switch {
	case errors.Is(err, ircconn.ErrOperatorPrompt):
		return RawResult{}, fmt.Errorf("%w: sign in as an operator from On connect", ErrInvalid)
	case errors.Is(err, ircconn.ErrTooLong):
		return RawResult{}, fmt.Errorf("%w: the line is too long", ErrInvalid)
	case err != nil:
		return RawResult{}, b.offline(err)
	}
	return RawResult{Outcome: RawForwarded, Done: done}, nil
}

func closed() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}
