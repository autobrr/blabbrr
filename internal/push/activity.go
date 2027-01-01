package push

import (
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	activityLease  = 150 * time.Second
	reconnectGrace = 15 * time.Second
)

var ErrConnection = errors.New("push: no such connection")

type connection struct {
	session     string
	activeUntil time.Time
	closed      bool
}

type activity struct {
	mu          guard.Mutex
	connections map[string]*connection
	renewed     map[string]string
	changed     chan struct{}
}

func newActivity() *activity {
	return &activity{connections: make(map[string]*connection), renewed: make(map[string]string), changed: make(chan struct{}, 1)}
}

func (a *activity) open(session string) (id string, closeConnection func()) {
	id = rand.Text()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.connections[id] = &connection{session: session}
	return id, func() { a.close(id) }
}

func (a *activity) close(id string) {
	a.mu.Lock()
	if open := a.connections[id]; open != nil {
		open.closed = true
		if last := time.Now().Add(reconnectGrace); open.activeUntil.After(last) {
			open.activeUntil = last
		}
	}
	a.mu.Unlock()
	a.wake()
}

func (a *activity) report(id, session string, active bool) error {
	a.mu.Lock()
	open := a.connections[id]
	if open == nil || open.closed || open.session != session {
		a.mu.Unlock()
		return ErrConnection
	}
	open.activeUntil = time.Time{}
	if active {
		open.activeUntil = time.Now().Add(activityLease)
	}
	a.mu.Unlock()
	a.wake()
	return nil
}

func (a *activity) renew(previous, current string) {
	a.mu.Lock()
	a.renewed[previous] = current
	for _, open := range a.connections {
		if open.session == previous {
			open.session = current
		}
	}
	a.mu.Unlock()
	a.wake()
}

func (a *activity) current(sessions []string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	latest := slices.Clone(sessions)
	for i := range latest {
		for next, renewed := a.renewed[latest[i]]; renewed; next, renewed = a.renewed[latest[i]] {
			latest[i] = next
		}
	}
	return latest
}

func (a *activity) wake() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

func (a *activity) sessions(now time.Time) (active []string, until time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, open := range a.connections {
		if !open.activeUntil.After(now) {
			if open.closed {
				delete(a.connections, id)
			}
			continue
		}
		if open.activeUntil.After(until) {
			until = open.activeUntil
		}
		if !slices.Contains(active, open.session) {
			active = append(active, open.session)
		}
	}
	return active, until
}

func (n *Notifier) Connect(session string) (id string, closeConnection func()) {
	return n.activity.open(session)
}

func (n *Notifier) ReportActivity(id, session string, active bool) error {
	return n.activity.report(id, session, active)
}
