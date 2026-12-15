package snmp

import (
	"sync"
	"time"
)

// refusalQuiet is how long a refusal said about one source and user is not
// said again.
const refusalQuiet = 10 * time.Minute

// quietLogKeys bounds how many sources and users a quietLog remembers: the keys
// come from datagrams, and a sender can make up as many as it likes.
const quietLogKeys = 1024

// quietLog lets a line be logged once per key every refusalQuiet, and counts
// what it held back meanwhile. The zero value is ready.
type quietLog struct {
	mu   sync.Mutex
	last map[string]time.Time
	held map[string]int
}

// allow reports whether key may be said now, and how many times it was held
// back since it last was.
func (q *quietLog) allow(key string, now time.Time) (int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.last == nil || (len(q.last) >= quietLogKeys && q.last[key].IsZero()) {
		// Full of other keys: forgetting them all costs one line each, which
		// is what remembering them was saving.
		q.last, q.held = map[string]time.Time{}, map[string]int{}
	}
	if at, ok := q.last[key]; ok && now.Sub(at) < refusalQuiet {
		q.held[key]++
		return 0, false
	}
	held := q.held[key]
	q.last[key] = now
	delete(q.held, key)
	return held, true
}
