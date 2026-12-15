package capacity

import (
	"math"
	"time"
)

type Growth struct {
	Hours          int   `json:"hours"`
	Bytes          int64 `json:"bytes"`
	RemainingHours int   `json:"remainingHours,omitempty"`
}

type usageSample struct {
	at             time.Time
	total, uploads int64
}

func (b *Budget) Sample(now time.Time) (Report, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.usage()
	if err != nil {
		return Report{}, err
	}
	if n := len(b.history); n > 0 && (now.Before(b.history[n-1].at) || now.Sub(b.history[n-1].at) > 2*time.Hour) {
		b.history = nil
	}
	if n := len(b.history); n == 0 || now.Sub(b.history[n-1].at) >= time.Hour {
		b.history = append(b.history, usageSample{at: now, total: r.Database + r.Files, uploads: r.Files})
		if len(b.history) > 25 {
			b.history = b.history[1:]
		}
	}
	r.Growth = b.history[0].growth(now, r)
	return r, nil
}

func (first usageSample) growth(now time.Time, current Report) *Growth {
	elapsed := now.Sub(first.at)
	added := current.Files + current.Database - first.total
	if elapsed < 6*time.Hour || elapsed > 26*time.Hour || added <= 0 {
		return nil
	}
	g := Growth{Hours: int(elapsed.Hours()), Bytes: added}
	if current.State() == "full" {
		return &g
	}
	estimate := func(remaining, grown int64) {
		if grown < 1<<20 || remaining <= 0 {
			return
		}
		hours := math.Ceil(float64(remaining) * elapsed.Hours() / float64(grown))
		if hours > 365*24 || g.RemainingHours > 0 && hours >= float64(g.RemainingHours) {
			return
		}
		g.RemainingHours = int(hours)
	}
	if limit := current.Limits.Storage; limit > 0 {
		estimate(limit-current.Database-current.Files-current.Pending, added)
	}
	if limit := current.Limits.Uploads; limit > 0 {
		estimate(limit-current.Files-current.Pending, current.Files-first.uploads)
	}
	if current.Free != nil {
		estimate(*current.Free-current.Limits.Reserve-current.Pending, added)
	}
	return &g
}
