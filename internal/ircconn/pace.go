package ircconn

import (
	"context"
	"math/rand/v2"
	"net"
	"time"
)

// pace slows down reconnects to a server that keeps closing the connection
// soon after it opens, as a ban or a reconnect throttle does. Reconnects after
// a longer connection, or while the server cannot be reached, keep the usual
// delay. One goroutine dials at a time, so it needs no lock.
type pace struct {
	opened time.Time
	short  int
}

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

func (p *pace) dial(ctx context.Context, timing Timing, dial dialFunc) dialFunc {
	return func(attempt context.Context, network, address string) (net.Conn, error) {
		if err := sleep(ctx, p.wait(timing)); err != nil {
			return nil, err
		}
		conn, err := dial(attempt, network, address)
		if err == nil {
			p.opened = time.Now()
		}
		return conn, err
	}
}

// wait returns how long to hold the next attempt back. The library already
// waits the usual delay.
func (p *pace) wait(timing Timing) time.Duration {
	opened := p.opened
	p.opened = time.Time{}
	if opened.IsZero() {
		return 0
	}
	if time.Since(opened) >= timing.Settled {
		p.short = 0
		return 0
	}
	p.short++
	if p.short == 1 {
		return 0
	}
	delay := timing.ReconnectDelay
	for range p.short - 1 {
		delay = min(delay*2, timing.MaxBackoff)
	}
	return time.Until(opened.Add(delay + rand.N(delay/4+1))) //nolint:gosec // G404: reconnect jitter is not a secret
}

func sleep(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
