package auth

import (
	"time"

	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/guard"
)

// throttle slows down failed sign-ins per key, such as one username, so that
// guesses against one account never lock out another. It tracks at most
// maxThrottled keys and forgets the least throttled first.
type throttle struct {
	mu    guard.Mutex
	every rate.Limit
	burst int
	max   int
	keys  map[string]*rate.Limiter
}

func newThrottle() *throttle {
	return &throttle{
		every: rate.Every(time.Minute / failuresPerMinute),
		burst: failuresPerMinute,
		max:   maxThrottled,
		keys:  make(map[string]*rate.Limiter),
	}
}

func passwordKey(username string) string { return "password\x00" + username }

func ircKey(username string) string { return "irc\x00" + username }

// attempt holds the failure that an attempt in progress may become.
type attempt struct {
	reservation *rate.Reservation
	at          time.Time
}

// begin reserves one failure for key, or reports ErrThrottled when key has
// failed too often. Reserving before the check keeps concurrent attempts for
// one key within its budget.
func (t *throttle) begin(key string, now time.Time) (attempt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	limiter := t.limiter(key, now)
	if limiter.TokensAt(now) < 1 {
		return attempt{}, ErrThrottled
	}
	return attempt{reservation: limiter.ReserveN(now, 1), at: now}, nil
}

func (t *throttle) check(key string, now time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if limiter, ok := t.keys[key]; ok && limiter.TokensAt(now) < 1 {
		return ErrThrottled
	}
	return nil
}

// end keeps the reserved failure when the attempt failed and returns it
// otherwise.
func (a attempt) end(failed bool) {
	if a.reservation != nil && !failed {
		a.reservation.CancelAt(a.at)
	}
}

// limiter returns the limiter of key. The caller holds t.mu.
func (t *throttle) limiter(key string, now time.Time) *rate.Limiter {
	if limiter, ok := t.keys[key]; ok {
		return limiter
	}
	if len(t.keys) >= t.max {
		t.forget(now)
	}
	limiter := rate.NewLimiter(t.every, t.burst)
	t.keys[key] = limiter
	return limiter
}

// forget drops the keys that have recovered completely. If every key is
// still throttled, it drops the one closest to recovering.
func (t *throttle) forget(now time.Time) {
	full := float64(t.burst)
	var loosest string
	most := -1.0
	for key, limiter := range t.keys {
		tokens := limiter.TokensAt(now)
		if tokens >= full {
			delete(t.keys, key)
			continue
		}
		if tokens > most {
			loosest, most = key, tokens
		}
	}
	if len(t.keys) >= t.max {
		delete(t.keys, loosest)
	}
}
