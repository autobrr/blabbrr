package bouncer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// awayState is the away state of one network. The person's own away message
// always wins. Auto away applies only while no client is attached, the
// person has not set away themselves and the grace period has run out.
type awayState struct {
	clients int
	manual  string
	auto    bool
	// timer is the token of the grace period under way, or zero.
	timer uint64
	// since and wait are when that grace period started and how long it was
	// set to last.
	since time.Time
	wait  time.Duration
}

type awayEventKind int

const (
	// awayClients reports the number of attached clients.
	awayClients awayEventKind = iota
	// awayManual reports an away message the person set, or cleared with "".
	awayManual
	// awayElapsed reports the end of the grace period with the given token.
	awayElapsed
	// awayPolicy reports a changed auto away setting.
	awayPolicy
)

type awayEvent struct {
	kind    awayEventKind
	clients int
	message string
	token   uint64
	at      time.Time
}

// next returns the state after event and how long to wait before the grace
// period with token ends, or zero when no new grace period starts.
func (s awayState) next(event awayEvent, policy domain.AutoAway, token uint64) (awayState, time.Duration) {
	switch event.kind {
	case awayClients:
		s.clients = max(event.clients, 0)
	case awayManual:
		s.manual = event.message
	case awayElapsed:
		if event.token != s.timer || s.timer == 0 {
			return s, 0
		}
		s.timer = 0
		s.auto = s.idle(policy)
		return s, 0
	case awayPolicy:
		// A new delay counts from the start of the grace period under way.
		// The old timer's token goes stale.
		if s.timer != 0 && s.idle(policy) && policy.Wait() != s.wait {
			left := policy.Wait() - event.at.Sub(s.since)
			if left <= 0 {
				s.timer, s.auto = 0, true
				return s, 0
			}
			s.timer, s.wait = token, policy.Wait()
			return s, left
		}
	}
	if !s.idle(policy) {
		s.auto, s.timer = false, 0
		return s, 0
	}
	if s.auto || s.timer != 0 {
		return s, 0
	}
	s.timer, s.since, s.wait = token, event.at, policy.Wait()
	return s, s.wait
}

func (s awayState) idle(policy domain.AutoAway) bool {
	return s.clients == 0 && s.manual == "" && policy.Enabled
}

// upstream is the away message the network should have, or "" for present.
func (s awayState) upstream(policy domain.AutoAway) string {
	switch {
	case s.manual != "":
		return s.manual
	case s.auto:
		return policy.Text()
	}
	return ""
}

// presence counts attached clients. A client attached to every network,
// such as the web or desktop app, counts toward networks added later too.
type presence struct {
	everywhere int
	networks   map[domain.NetworkID]int
}

func (p presence) on(id domain.NetworkID) int {
	return p.everywhere + p.networks[id]
}

// Attach counts a client as present on the named networks, or on every
// network when it names none, until detach runs. While a network has a
// client, auto away stays off there.
func (b *Bouncer) Attach(networks ...domain.NetworkID) (detach func()) {
	b.attach(networks, 1)
	var once sync.Once
	return func() { once.Do(func() { b.attach(networks, -1) }) }
}

func (b *Bouncer) attach(networks []domain.NetworkID, change int) {
	b.mu.Lock()
	if b.presence.networks == nil {
		b.presence.networks = make(map[domain.NetworkID]int)
	}
	affected := networks
	if len(networks) == 0 {
		b.presence.everywhere += change
		affected = make([]domain.NetworkID, 0, len(b.networks))
		for id := range b.networks {
			affected = append(affected, id)
		}
	}
	for _, id := range networks {
		if b.presence.networks[id] += change; b.presence.networks[id] <= 0 {
			delete(b.presence.networks, id)
		}
	}
	var changed []*network
	for _, id := range affected {
		running := b.networks[id]
		if running != nil && b.awayEventLocked(running, awayEvent{kind: awayClients, clients: b.presence.on(id)}) {
			changed = append(changed, running)
		}
	}
	b.mu.Unlock()
	for _, running := range changed {
		b.syncAway(running)
	}
}

func (b *Bouncer) autoAwayLocked(running *network) domain.AutoAway {
	if running.config.AutoAway != nil {
		return *running.config.AutoAway
	}
	return b.autoAway
}

// awayEventLocked moves the network's away state on and reports whether the
// server now has a different away message than it should.
func (b *Bouncer) awayEventLocked(running *network, event awayEvent) bool {
	policy := b.autoAwayLocked(running)
	b.awayTokens++
	event.at = time.Now()
	next, wait := running.awayState.next(event, policy, b.awayTokens)
	running.awayState = next
	if wait > 0 {
		id, token := running.id, next.timer
		time.AfterFunc(wait, func() { b.awayElapsed(id, token) })
	}
	return next.upstream(policy) != running.applied
}

func (b *Bouncer) awayElapsed(id domain.NetworkID, token uint64) {
	b.mu.Lock()
	running := b.networks[id]
	stale := running == nil || !b.awayEventLocked(running, awayEvent{kind: awayElapsed, token: token})
	b.mu.Unlock()
	if !stale {
		b.syncAway(running)
	}
}

// upstreamAwayLocked is the away message a new connection should start with.
func (b *Bouncer) upstreamAwayLocked(running *network) string {
	return running.awayState.upstream(b.autoAwayLocked(running))
}

// syncAway brings the server's away message in line with the away state. It
// waits for an away change of the person's own to finish first.
func (b *Bouncer) syncAway(running *network) {
	b.mu.RLock()
	life := b.life
	b.mu.RUnlock()
	if life == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(life, sendTimeout)
		defer cancel()
		select {
		case running.awaySlot <- struct{}{}:
			defer func() { <-running.awaySlot }()
		case <-ctx.Done():
			return
		case <-b.draining:
			return
		}
		// The state can move on while the server answers, so check again.
		for range 4 {
			b.mu.RLock()
			want, applied, session := b.upstreamAwayLocked(running), running.applied, running.session
			b.mu.RUnlock()
			if want == applied || session == nil {
				return
			}
			err := session.Away(ctx, want)
			if err != nil && !errors.Is(err, ircconn.ErrUnanswered) {
				b.log.Debug().Err(err).Int64("network", int64(running.id)).Msg("could not change the automatic away status")
				return
			}
			b.mu.Lock()
			if running.session == session {
				running.applied = want
			}
			b.mu.Unlock()
		}
	}()
}

// AutoAway returns the account's default auto away setting.
func (b *Bouncer) AutoAway() domain.AutoAway {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.autoAway
}

// SetAutoAway changes the account's default auto away setting. Networks with
// their own setting keep it.
func (b *Bouncer) SetAutoAway(ctx context.Context, policy domain.AutoAway) error {
	if !policy.Valid() {
		return fmt.Errorf("%w: an auto away message is one line of at most %d characters, and the delay at most a day", ErrInvalid, domain.MaxAwayLength)
	}
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		if err := b.store.SaveAutoAway(ctx, policy); err != nil {
			return struct{}{}, err
		}
		b.mu.Lock()
		b.autoAway = policy
		var changed []*network
		for _, running := range b.networks {
			if b.awayEventLocked(running, awayEvent{kind: awayPolicy}) {
				changed = append(changed, running)
			}
		}
		b.mu.Unlock()
		for _, running := range changed {
			b.syncAway(running)
		}
		return struct{}{}, nil
	})
	return err
}

// SetNetworkAutoAway gives a network its own auto away setting, or makes it
// follow the account default again with nil.
func (b *Bouncer) SetNetworkAutoAway(ctx context.Context, id domain.NetworkID, policy *domain.AutoAway) error {
	if policy != nil && !policy.Valid() {
		return fmt.Errorf("%w: an auto away message is one line of at most %d characters, and the delay at most a day", ErrInvalid, domain.MaxAwayLength)
	}
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(id)
		if err != nil {
			return struct{}{}, err
		}
		config := b.configOf(running)
		config.AutoAway = nil
		if policy != nil {
			config.AutoAway = new(*policy)
		}
		if err := b.save(ctx, running, config); err != nil {
			return struct{}{}, err
		}
		b.mu.Lock()
		changed := b.awayEventLocked(running, awayEvent{kind: awayPolicy})
		b.mu.Unlock()
		if changed {
			b.syncAway(running)
		}
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) loadAutoAway(ctx context.Context) error {
	policy, err := b.store.AutoAway(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.autoAway = policy
	b.mu.Unlock()
	return nil
}
