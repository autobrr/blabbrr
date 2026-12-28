package bouncer

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

type directTrial struct {
	mu         guard.Mutex
	cancelSave atomic.Pointer[context.CancelCauseFunc]
	nick       string
	invites    bool
	wait       time.Duration
	expiry     *time.Timer
	signedIn   bool
	mapping    ircconn.Support
	pending    map[string]string
	ready      ircconn.Status
	failed     error
	done       chan struct{}
	held       []func(networkSink)
	live       *networkSink
	forwarding atomic.Pointer[networkSink]
	released   chan struct{}
	// refused is set for a trial that goes on without the channels that keep us out.
	refused map[string]domain.MoveRoom
	// save keeps a message at once, whatever becomes of the trial.
	save    func(ircconn.Line)
	overdue bool
}

const (
	heldEvents    = 4096
	maxHeldEvents = 16 * heldEvents
)

type refusedLoginError string

func (e refusedLoginError) Error() string { return string(e) }

type lostTrialError string

func (e lostTrialError) Error() string { return string(e) }

func newLenientTrial(config domain.NetworkConfig, wait time.Duration, cancelSave context.CancelCauseFunc, save func(ircconn.Line)) *directTrial {
	trial := newDirectTrial(config, wait, cancelSave)
	trial.refused, trial.save = make(map[string]domain.MoveRoom), save
	return trial
}

func (t *directTrial) lenient() bool { return t.refused != nil }

func (t *directTrial) settledLocked() bool {
	if !t.lenient() {
		return t.ready.Phase == domain.PhaseReady && len(t.pending) == 0
	}
	if !t.signedIn {
		return false
	}
	if t.overdue {
		return true
	}
	for key := range t.pending {
		if room, refused := t.refused[key]; !refused || room.Needs == domain.NeedsInvite && t.invites {
			return false
		}
	}
	return true
}

func (t *directTrial) leftOutLocked() []domain.MoveRoom {
	rooms := make([]domain.MoveRoom, 0, len(t.pending))
	for key, name := range t.pending {
		room, refused := t.refused[key]
		if !refused {
			room.Reason = "The server did not answer in time."
		}
		room.Name = name
		rooms = append(rooms, room)
	}
	slices.SortFunc(rooms, func(a, b domain.MoveRoom) int { return strings.Compare(a.Name, b.Name) })
	return rooms
}

func newDirectTrial(config domain.NetworkConfig, wait time.Duration, cancelSave context.CancelCauseFunc) *directTrial {
	trial := &directTrial{nick: config.Nick, invites: len(config.Invites) > 0, wait: wait, pending: make(map[string]string), done: make(chan struct{}), released: make(chan struct{})}
	trial.cancelSave.Store(&cancelSave)
	for _, ch := range config.Channels {
		trial.pending[domain.Fold(ch.Name)] = ch.Name
	}
	return trial
}

func held() (bool, error) { return true, nil }

func (t *directTrial) accept(inspect func() (hold bool, err error), deliver func(networkSink)) {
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
	t.overdue = t.overdue || t.lenient() && t.signedIn && len(t.held) >= heldEvents
	if len(t.held) >= heldEvents && (!t.overdue || len(t.held) >= maxHeldEvents) {
		t.failed = fmt.Errorf("%w: too much incoming traffic while waiting for the selected channels. Try fewer channels", ErrInvalid)
	} else {
		var hold bool
		hold, t.failed = inspect()
		if hold && t.failed == nil {
			t.held = append(t.held, deliver)
		}
	}
	if t.failed != nil || t.settledLocked() {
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
	t.accept(func() (bool, error) { return false, err }, deliver)
}

func (t *directTrial) Status(s ircconn.Status) {
	deliver := func(live networkSink) { live.Status(s) }
	if s.Untrusted != "" {
		t.reject(s.Untrusted, deliver)
		return
	}
	if t.lenient() && s.LoginRefused != "" {
		t.reject(refusedLoginError(s.LoginRefused), deliver)
		return
	}
	if t.lenient() && s.Phase == domain.PhaseWaiting {
		t.reject(lostTrialError(s.Detail), deliver)
		return
	}
	if s.Phase == domain.PhaseWaiting || s.Phase == domain.PhaseStopped {
		t.reject(fmt.Errorf("%w: could not stay connected to the direct IRC server. Check the server, TLS and login details", ErrInvalid), deliver)
		return
	}
	t.accept(func() (bool, error) {
		if s.Phase == domain.PhaseJoining || s.Phase == domain.PhaseReady {
			t.mapping, t.signedIn = s.Support, true
			if t.lenient() && t.expiry == nil {
				t.expiry = time.AfterFunc(t.wait, t.expire)
			}
		}
		if s.Phase == domain.PhaseReady || t.lenient() && t.signedIn {
			if s.Support.Fold(s.Nick) != s.Support.Fold(t.nick) {
				return false, errNickHeld
			}
			t.ready = s
		}
		return false, nil
	}, deliver)
}

func (t *directTrial) Line(line ircconn.Line) {
	if live := t.forwarding.Load(); live != nil {
		live.Line(line)
		return
	}
	if t.savesNow(line) {
		t.save(line)
		return
	}
	deliver := func(live networkSink) { live.Line(line) }
	left := line.Left || line.Self && line.Kind == domain.KindPart
	if left && !t.lenient() || line.Self && line.Kind == domain.KindNick {
		t.reject(fmt.Errorf("%w: the nick or channel membership changed during the switch", ErrInvalid), deliver)
		return
	}
	t.accept(func() (bool, error) {
		key := domain.Fold(line.Target)
		name, ok := t.pending[key]
		if !ok || t.mapping.Fold(name) != t.mapping.Fold(line.Target) {
			return true, nil
		}
		if line.Kind == domain.KindError && t.lenient() {
			t.refused[key] = refusedRoom(line)
			return true, nil
		}
		if line.Kind == domain.KindError {
			if t.expiry == nil && (!t.invites || !line.InviteOnly) {
				t.expiry = time.AfterFunc(t.wait, t.expire)
			}
			return false, nil
		}
		if line.Self && line.Kind == domain.KindJoin {
			delete(t.pending, key)
		}
		return true, nil
	}, deliver)
}

// savesNow reports whether a line is a message from someone that came while
// the network can still go back. Nobody else keeps a copy of it.
func (t *directTrial) savesNow(line ircconn.Line) bool {
	if !t.lenient() || !line.Kind.Conversational() || line.Target == "" && line.User == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.live == nil && t.ready.Phase != ""
}

var errNickHeld = fmt.Errorf("%w: the nick is unavailable. Pause the upstream in soju or choose another nick", ErrInvalid)

func refusedRoom(line ircconn.Line) domain.MoveRoom {
	room := domain.MoveRoom{Reason: line.Text}
	switch {
	case line.InviteOnly:
		room.Needs = domain.NeedsInvite
	case line.BadKey:
		room.Needs = domain.NeedsKey
	}
	return room
}

func (t *directTrial) expire() {
	t.accept(func() (bool, error) {
		if len(t.pending) == 0 || t.lenient() {
			t.overdue = true
			return false, nil
		}
		return false, t.missingLocked()
	}, func(networkSink) {})
}

func (t *directTrial) timedOutLocked() error {
	if len(t.pending) > 0 && (t.signedIn || t.expiry != nil) {
		return t.missingLocked()
	}
	return fmt.Errorf("%w: the direct login or a channel join did not finish in time. Check the server, keys and invites", ErrInvalid)
}

func (t *directTrial) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.expiry != nil {
		t.expiry.Stop()
	}
}

func (t *directTrial) missingLocked() error {
	return fmt.Errorf("%w: could not join %s. Check the channel keys and invites", ErrInvalid, strings.Join(slices.Sorted(maps.Values(t.pending)), ", "))
}

func (t *directTrial) Members(channel string, change domain.NickChange) {
	t.accept(held, func(live networkSink) { live.Members(channel, change) })
}

func (t *directTrial) Person(change domain.PersonChange) {
	t.accept(held, func(live networkSink) { live.Person(change) })
}

func (t *directTrial) Topic(channel string, topic domain.Topic) {
	t.accept(held, func(live networkSink) { live.Topic(channel, topic) })
}

func (t *directTrial) support(s ircconn.Support) {
	t.accept(held, func(live networkSink) { live.enqueue(func(_ context.Context, r *network) { r.live.support(s) }) })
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
