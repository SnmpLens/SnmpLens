package database

import (
	"sync"
	"sync/atomic"
	"time"
)

// turn is whose it is to write in SQLite.
//
// It lets one transaction write, and has the others try again now and then for
// busy_timeout. Nobody is next: with three writing large rows, one write in five hundred
// failed after its five seconds where each takes 8 ms, and what fails may be a trap. A
// mutex is handed over in the order it was asked for, and who waits for it holds none of
// the connections that readers need.
type turn struct {
	mu     sync.Mutex
	waits  atomic.Int64
	waited atomic.Int64 // nanoseconds
}

func (t *turn) take() {
	if t.mu.TryLock() {
		return
	}
	at := time.Now()
	t.mu.Lock()
	t.waits.Add(1)
	t.waited.Add(int64(time.Since(at)))
}

func (t *turn) give() { t.mu.Unlock() }
