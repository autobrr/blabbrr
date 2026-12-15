package bouncer

import (
	"errors"
	"sync/atomic"
	"time"
)

type ingestion struct {
	failures      atomic.Int64
	interruptions atomic.Int64
	longestWait   atomic.Int64
	longestWrite  atomic.Int64
}

type Ingestion struct {
	Failures      int64 `json:"failures"`
	Interruptions int64 `json:"interruptions"`
	LongestWrite  int64 `json:"longestWriteMs"`
	LongestWait   int64 `json:"longestWaitMs"`
	Queued        int   `json:"queued"`
}

func (b *Bouncer) Ingestion() Ingestion {
	return Ingestion{
		Failures:      b.ingestStats.failures.Load(),
		Interruptions: b.ingestStats.interruptions.Load(),
		LongestWrite:  b.ingestStats.longestWrite.Load(),
		LongestWait:   b.ingestStats.longestWait.Load(),
		Queued:        len(b.ops),
	}
}

func (f *Feed) RecordInterruption() string {
	f.b.ingestStats.interruptions.Add(1)
	cause := f.Err()
	for _, reason := range []error{errFullFeed, errLateFeed, errLongFeed, errLostWrite, errMembershipLost} {
		if errors.Is(cause, reason) {
			return reason.Error()
		}
	}
	return "connection interrupted"
}

func longest(elapsed time.Duration, current *atomic.Int64) {
	value := elapsed.Milliseconds()
	if value > current.Load() {
		current.Store(value)
	}
}
