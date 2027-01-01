package push

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type audience struct {
	sessions []string
	others   bool
}

func everyone() audience { return audience{others: true} }

func (a audience) includes(session string) bool {
	return slices.Contains(a.sessions, session) != a.others
}

type parcel struct {
	lines
	audience
}

type held struct {
	lines
	due     time.Time
	alerted bool
	served  []string
}

type pending struct {
	waiting  map[domain.BufferID]held
	deferred map[domain.BufferID]held
}

func newPending() *pending {
	return &pending{waiting: make(map[domain.BufferID]held), deferred: make(map[domain.BufferID]held)}
}

func (p *pending) each(visit func(map[domain.BufferID]held)) {
	visit(p.waiting)
	visit(p.deferred)
}

func (p *pending) clear() {
	p.each(func(entries map[domain.BufferID]held) { clear(entries) })
}

func (p *pending) forget(buffer domain.BufferID) {
	p.each(func(entries map[domain.BufferID]held) { delete(entries, buffer) })
}

func (p *pending) reconsider(buffer domain.Buffer) {
	p.each(func(entries map[domain.BufferID]held) {
		entry, known := entries[buffer.ID]
		if !known {
			return
		}
		if entry.newest, known = entry.choose(buffer); known {
			entries[buffer.ID] = entry
		} else {
			delete(entries, buffer.ID)
		}
	})
}

func (p *pending) read(state domain.ReadState) {
	p.each(func(entries map[domain.BufferID]held) {
		if entry, known := entries[state.Buffer]; known &&
			(max(state.ReadUpTo, state.MentionsUpTo) >= entry.newest.ID || slices.Contains(state.ReadMentions, entry.newest.ID)) {
			delete(entries, state.Buffer)
		}
	})
}

func (p *pending) postpone(entry held, active []string, until time.Time) {
	buffer := entry.newest.Buffer
	if earlier, known := p.deferred[buffer]; known {
		until = earlier.due
		if entry.invitation.ID == 0 {
			entry.invitation = earlier.invitation
		}
	}
	entry.due, entry.served = until, active
	p.deferred[buffer] = entry
}

func (p *pending) replaced(entry held) bool {
	_, newer := p.waiting[entry.newest.Buffer]
	return newer
}

func (p *pending) release(now time.Time, all bool, accept func(parcel) bool) {
	handOver(p.deferred, now, func(entry held) bool {
		if all {
			return !p.replaced(entry)
		}
		return !entry.due.After(now)
	}, func(entry *held) bool {
		return accept(parcel{entry.lines, audience{sessions: entry.served, others: true}})
	})
}

func (p *pending) next(all bool) time.Time {
	var next time.Time
	sooner := func(entry held) {
		if next.IsZero() || entry.due.Before(next) {
			next = entry.due
		}
	}
	for _, entry := range p.waiting {
		sooner(entry)
	}
	for _, entry := range p.deferred {
		if !all || !p.replaced(entry) {
			sooner(entry)
		}
	}
	return next
}

func handOver(entries map[domain.BufferID]held, now time.Time, ready func(held) bool, accept func(*held) bool) {
	oldest := slices.SortedFunc(maps.Values(entries), func(a, b held) int { return cmp.Compare(a.newest.ID, b.newest.ID) })
	for _, entry := range oldest {
		if !ready(entry) {
			continue
		}
		if accept(&entry) {
			delete(entries, entry.newest.Buffer)
		} else {
			entry.due = now.Add(retryQueue)
			entries[entry.newest.Buffer] = entry
		}
	}
}
