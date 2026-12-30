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

func (p *pending) release(now time.Time, all bool) []parcel {
	var released []parcel
	for _, entry := range take(p.deferred, func(entry held) bool { return all || !entry.due.After(now) }) {
		if _, newer := p.waiting[entry.newest.Buffer]; newer && all {
			continue
		}
		released = append(released, parcel{entry.lines, audience{sessions: entry.served, others: true}})
	}
	return released
}

func (p *pending) next() time.Time {
	var next time.Time
	p.each(func(entries map[domain.BufferID]held) {
		for _, entry := range entries {
			if next.IsZero() || entry.due.Before(next) {
				next = entry.due
			}
		}
	})
	return next
}

func take(entries map[domain.BufferID]held, ready func(held) bool) []held {
	var taken []held
	for buffer, entry := range maps.Clone(entries) {
		if ready(entry) {
			taken = append(taken, entry)
			delete(entries, buffer)
		}
	}
	slices.SortFunc(taken, func(a, b held) int { return cmp.Compare(a.newest.ID, b.newest.ID) })
	return taken
}
