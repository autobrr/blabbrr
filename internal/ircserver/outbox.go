package ircserver

import "github.com/s0up4200/blabbrr/internal/guard"

// writeSize is the most bytes one write to a client carries, so each write
// deadline covers a piece that a slow connection can still take.
const writeSize = 64 << 10

// outbox holds the bytes that wait for a client. It counts bytes and not
// lines, since the member lists of many large channels are thousands of
// short lines that all queue up at once.
type outbox struct {
	// ready gets a signal when there is something to write or the end came.
	ready chan struct{}

	mu      guard.Mutex
	limit   int
	waiting []byte
	ended   bool
	full    bool
}

func newOutbox(limit int) *outbox {
	return &outbox{ready: make(chan struct{}, 1), limit: limit}
}

// allow changes how many bytes may wait.
func (o *outbox) allow(limit int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.limit = limit
}

// add queues a line. It reports false once, for the first line that does not
// fit. That line and every later one are dropped.
func (o *outbox) add(line []byte) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended || o.full {
		return true
	}
	if len(o.waiting)+len(line) > o.limit {
		o.full = true
		return false
	}
	o.waiting = append(o.waiting, line...)
	o.signal()
	return true
}

// end drops lines added later. What already waits still goes out.
func (o *outbox) end() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ended = true
	o.signal()
}

func (o *outbox) signal() {
	select {
	case o.ready <- struct{}{}:
	default:
	}
}

// take returns everything that waits, and whether the end came after it. It
// keeps written, the bytes it returned before, for the next lines.
func (o *outbox) take(written []byte) (batch []byte, ended bool) {
	if cap(written) > writeSize {
		written = nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	batch, o.waiting = o.waiting, written[:0]
	return batch, o.ended
}
