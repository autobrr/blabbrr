package bouncer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	// An IRC client has nothing that sends its message again.
	gateWaitIRC = 90 * time.Second
	gateCheck   = 20 * time.Millisecond
)

type movingError struct{}

func (movingError) Error() string { return "this network is moving off soju. Try again in a moment" }
func (movingError) Unwrap() error { return ErrOffline }

// ErrMoving refuses to send while soju may be paused. Nothing went out, so the same request can be made again.
var ErrMoving error = movingError{}

var errMovingChange = fmt.Errorf("%w: this network is moving off soju. Wait until that finishes", ErrInvalid)

var errReturningChange = fmt.Errorf("%w: this network is going back to soju. Until it is there you can only change its password, certificate, name and website", ErrInvalid)

// returnNow ends the wait before the next attempt to go back to soju.
func (n *network) returnNow() {
	select {
	case n.returning <- struct{}{}:
	default:
	}
}

func (b *Bouncer) holdSends(running *network) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if running.held == nil {
		running.held = make(chan struct{})
	}
}

func (b *Bouncer) releaseSends(running *network) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if running.held != nil {
		close(running.held)
		running.held = nil
	}
}

func (b *Bouncer) holds(running *network) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return running.held != nil
}

func (b *Bouncer) awaitGate(ctx context.Context, id domain.NetworkID) error {
	for {
		b.mu.RLock()
		var held chan struct{}
		if running := b.networks[id]; running != nil {
			held = running.held
		}
		b.mu.RUnlock()
		if held == nil {
			return nil
		}
		select {
		case <-held:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// afterMove runs work once no move holds the network. A move can begin between
// the wait and the work, which then ends in ErrMoving before anything went out
// and waits again.
func afterMove[T any](ctx context.Context, b *Bouncer, id domain.NetworkID, patience time.Duration, work func() (T, error)) (T, error) {
	waiting, cancel := context.WithTimeoutCause(ctx, patience, ErrMoving)
	defer cancel()
	for {
		var none T
		if err := b.awaitGate(waiting, id); err != nil {
			return none, err
		}
		if done, err := work(); !errors.Is(err, ErrMoving) {
			return done, err
		}
	}
}

// speaker returns the session to send on and counts the send until done is called.
func (b *Bouncer) speaker(id domain.NetworkID) (session *ircconn.Session, done func(), err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	running := b.networks[id]
	if session, err = sessionOn(running); err != nil {
		return nil, nil, err
	}
	running.sending++
	return session, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		running.sending--
	}, nil
}

func sessionOn(running *network) (*ircconn.Session, error) {
	switch {
	case running == nil:
		return nil, ErrOffline
	case running.held != nil:
		return nil, ErrMoving
	case running.session == nil:
		return nil, ErrOffline
	}
	return running.session, nil
}

func (b *Bouncer) awaitSpeakers(ctx context.Context, running *network) error {
	for {
		b.mu.RLock()
		sending := running.sending
		b.mu.RUnlock()
		if sending == 0 {
			return nil
		}
		if !rest(ctx, gateCheck) {
			return context.Cause(ctx)
		}
	}
}
