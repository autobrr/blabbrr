//go:build deadlock

package guard

import "github.com/sasha-s/go-deadlock"

type Mutex = deadlock.Mutex

type RWMutex = deadlock.RWMutex
