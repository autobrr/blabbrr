package bouncer

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

type directTrial struct {
	mu         guard.Mutex
	nick       string
	invites    bool
	mapping    ircconn.Support
	pending    map[string]string
	ready      bool
	failed     error
	done       chan struct{}
	held       []func(networkSink)
	live       *networkSink
	forwarding atomic.Pointer[networkSink]
	released   chan struct{}
}

func newDirectTrial(config domain.NetworkConfig) *directTrial {
	trial := &directTrial{nick: config.Nick, invites: len(config.Secrets.InviteCommands) > 0, pending: make(map[string]string), done: make(chan struct{}), released: make(chan struct{})}
	for _, ch := range config.Channels {
		trial.pending[domain.Fold(ch.Name)] = ch.Name
	}
	return trial
}

func (t *directTrial) accept(hold bool, inspect func() error, deliver func(networkSink)) {
	t.mu.Lock()
	live := t.live
	if live != nil {
		t.mu.Unlock()
		<-t.released
		deliver(*live)
		return
	}
	defer t.mu.Unlock()
	if t.failed != nil {
		return
	}
	if len(t.held) >= 4096 {
		t.failed = fmt.Errorf("%w: too much incoming traffic while waiting for the selected channels. Try fewer channels", ErrInvalid)
	} else {
		if inspect != nil {
			t.failed = inspect()
		}
		if hold && t.failed == nil {
			t.held = append(t.held, deliver)
		}
	}
	if t.failed != nil || t.ready && len(t.pending) == 0 {
		select {
		case <-t.done:
		default:
			close(t.done)
		}
	}
}

func (t *directTrial) Status(s ircconn.Status) {
	t.accept(false, func() error {
		switch s.Phase {
		case domain.PhaseJoining:
			t.mapping = s.Support
		case domain.PhaseReady:
			if s.Support.Fold(s.Nick) != s.Support.Fold(t.nick) {
				return fmt.Errorf("%w: the nick is unavailable. Pause the upstream in soju or choose another nick", ErrInvalid)
			}
			t.ready = true
		case domain.PhaseWaiting, domain.PhaseStopped:
			return fmt.Errorf("%w: could not stay connected to the direct IRC server. Check the server, TLS and login details", ErrInvalid)
		case domain.PhaseConnecting, domain.PhaseAuthenticating:
		}
		return nil
	}, func(live networkSink) { live.Status(s) })
}

func (t *directTrial) Line(line ircconn.Line) {
	if live := t.forwarding.Load(); live != nil {
		live.Line(line)
		return
	}
	awaitInvite := t.invites && line.InviteOnly
	t.accept(!awaitInvite, func() error {
		key := domain.Fold(line.Target)
		if name, ok := t.pending[key]; ok && t.mapping.Fold(name) == t.mapping.Fold(line.Target) {
			if line.Kind == domain.KindError && !awaitInvite {
				return fmt.Errorf("%w: could not join %s. Check the key and invites", ErrInvalid, line.Target)
			}
			if line.Self && line.Kind == domain.KindJoin {
				delete(t.pending, key)
			}
		}
		if line.Left || line.Self && (line.Kind == domain.KindNick || line.Kind == domain.KindPart) {
			return fmt.Errorf("%w: the nick or channel membership changed during the switch", ErrInvalid)
		}
		return nil
	}, func(live networkSink) { live.Line(line) })
}

func (t *directTrial) Members(channel string) {
	t.accept(true, nil, func(live networkSink) { live.Members(channel) })
}

func (t *directTrial) Topic(channel string, topic domain.Topic) {
	t.accept(true, nil, func(live networkSink) { live.Topic(channel, topic) })
}

func (t *directTrial) support(s ircconn.Support) {
	t.accept(true, nil, func(live networkSink) { live.enqueue(func(_ context.Context, r *network) { r.live.support(s) }) })
}

func (t *directTrial) release() {
	for _, deliver := range t.held {
		deliver(*t.live)
	}
	t.held = nil
	t.pending = nil
	close(t.released)
	t.forwarding.Store(t.live)
}
