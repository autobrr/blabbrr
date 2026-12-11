//go:build !deadlock

package guard

import "sync"

type Mutex = sync.Mutex

type RWMutex = sync.RWMutex
