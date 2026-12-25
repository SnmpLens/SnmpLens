package server

import (
	"slices"
	"sync"
	"time"
)

// guard slows down whoever guesses passwords, without holding up the others: by the
// address they come from, which is theirs, and by the name they try, whatever address
// they use, but for the addresses that name has come in from already. Anybody else
// would otherwise keep somebody out by getting their password wrong.
type guard struct {
	now func() time.Time

	mu        sync.Mutex
	addresses map[string]*tries
	names     map[string]*tries
}

type tries struct {
	// failed is how many times in a row, last the last of them, and until when
	// nothing more is heard.
	failed      int
	last, until time.Time
	// said says that somebody was turned away since, which is worth writing down
	// once and not at each of the thousands that follow.
	said bool
	// from are the addresses a name came in from.
	from []string
}

const (
	addressTries = 5
	nameTries    = 10
	longestWait  = time.Minute
	// triesKept is how long a failure is held against anybody, and maxTries how
	// many addresses, or names, are remembered at once.
	triesKept = 15 * time.Minute
	maxTries  = 10_000
	maxFrom   = 16
)

func newGuard() *guard {
	return &guard{now: time.Now, addresses: map[string]*tries{}, names: map[string]*tries{}}
}

// allows says whether a password may be tried now, and when it may not whether that is
// news.
func (g *guard) allows(address, name string) (ok, news bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	waits := func(t *tries) bool { return t != nil && now.Before(t.until) }
	t := g.addresses[address]
	if !waits(t) {
		if t = g.names[name]; !waits(t) || slices.Contains(t.from, address) {
			return true, false
		}
	}
	news, t.said = !t.said, true
	return false, news
}

// failed is a password that was wrong.
func (g *guard) failed(address, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	add := func(of map[string]*tries, key string, free int) {
		t := of[key]
		if t == nil {
			g.forget(of, now)
			t = &tries{}
			of[key] = t
		}
		if now.Sub(t.last) > triesKept {
			t.failed = 0
		}
		t.failed, t.last = t.failed+1, now
		if over := t.failed - free; over >= 0 {
			t.until, t.said = now.Add(min(time.Second<<min(over, 6), longestWait)), false
		}
	}
	add(g.addresses, address, addressTries)
	add(g.names, name, nameTries)
}

// passed is somebody who came in: neither they nor where they are is guessing.
func (g *guard) passed(address, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.addresses, address)
	t := g.names[name]
	if t == nil {
		g.forget(g.names, g.now())
		t = &tries{}
		g.names[name] = t
	}
	t.last = g.now()
	if slices.Contains(t.from, address) {
		return // what others get wrong meanwhile is still counted
	}
	if t.from = append(t.from, address); len(t.from) > maxFrom {
		t.from = t.from[1:]
	}
}

// forget makes room for one more, the oldest first when all of them are recent.
func (g *guard) forget(of map[string]*tries, now time.Time) {
	if len(of) < maxTries {
		return
	}
	oldest := ""
	for k, t := range of {
		if now.Sub(t.last) > triesKept {
			delete(of, k)
		} else if oldest == "" || t.last.Before(of[oldest].last) {
			oldest = k
		}
	}
	if len(of) >= maxTries {
		delete(of, oldest)
	}
}
