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
	cancelSave atomic.Pointer[context.CancelCauseFunc]
	nick       string
	invites    bool
	mapping    ircconn.Support
	pending    map[string]string
	ready      ircconn.Status
	failed     error
	done       chan struct{}
	held       []func(networkSink)
	live       *networkSink
	forwarding atomic.Pointer[networkSink]
	released   chan struct{}
}

func newDirectTrial(config domain.NetworkConfig, cancelSave context.CancelCauseFunc) *directTrial {
	trial := &directTrial{nick: config.Nick, invites: len(config.Invites) > 0, pending: make(map[string]string), done: make(chan struct{}), released: make(chan struct{})}
	trial.cancelSave.Store(&cancelSave)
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
	if t.failed != nil || t.ready.Phase == domain.PhaseReady && len(t.pending) == 0 {
		select {
		case <-t.done:
		default:
			close(t.done)
		}
	}
}

func (t *directTrial) reject(err error, deliver func(networkSink)) {
	if cancel := t.cancelSave.Load(); cancel != nil {
		(*cancel)(err)
	}
	t.accept(false, func() error { return err }, deliver)
}

func (t *directTrial) Status(s ircconn.Status) {
	deliver := func(live networkSink) { live.Status(s) }
	if s.Untrusted != "" {
		t.reject(s.Untrusted, deliver)
		return
	}
	if s.Phase == domain.PhaseWaiting || s.Phase == domain.PhaseStopped {
		t.reject(fmt.Errorf("%w: could not stay connected to the direct IRC server. Check the server, TLS and login details", ErrInvalid), deliver)
		return
	}
	t.accept(false, func() error {
		if s.Phase == domain.PhaseJoining {
			t.mapping = s.Support
		}
		if s.Phase == domain.PhaseReady {
			if s.Support.Fold(s.Nick) != s.Support.Fold(t.nick) {
				return fmt.Errorf("%w: the nick is unavailable. Pause the upstream in soju or choose another nick", ErrInvalid)
			}
			t.ready = s
		}
		return nil
	}, deliver)
}

func (t *directTrial) Line(line ircconn.Line) {
	if live := t.forwarding.Load(); live != nil {
		live.Line(line)
		return
	}
	deliver := func(live networkSink) { live.Line(line) }
	if line.Left || line.Self && (line.Kind == domain.KindNick || line.Kind == domain.KindPart) {
		t.reject(fmt.Errorf("%w: the nick or channel membership changed during the switch", ErrInvalid), deliver)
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
		return nil
	}, deliver)
}

func (t *directTrial) Members(channel string) {
	t.accept(true, nil, func(live networkSink) { live.Members(channel) })
}

func (t *directTrial) Person(change domain.PersonChange) {
	t.accept(true, nil, func(live networkSink) { live.Person(change) })
}

func (t *directTrial) Topic(channel string, topic domain.Topic) {
	t.accept(true, nil, func(live networkSink) { live.Topic(channel, topic) })
}

func (t *directTrial) support(s ircconn.Support) {
	t.accept(true, nil, func(live networkSink) { live.enqueue(func(_ context.Context, r *network) { r.live.support(s) }) })
}

func (t *directTrial) release() {
	t.cancelSave.Store(nil)
	for _, deliver := range t.held {
		deliver(*t.live)
	}
	t.held = nil
	t.pending = nil
	close(t.released)
	t.forwarding.Store(t.live)
}
