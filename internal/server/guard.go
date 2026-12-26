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
	// odd are the addresses that showed a token nobody has.
	odd map[string]*tries
}

type tries struct {
	// failed is how many times in a row, last the last of them, and until when
	// nothing more is heard.
	failed      int
	last, until time.Time
	// whose is how many of them were each name's, for an address: whoever comes in is
	// forgiven their own, or an account would be all it takes to try somebody else's.
	whose map[string]int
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
	// oddTold is how many tokens nobody has are written down of an address in that
	// time: a window that was signed out shows its own once.
	oddTold = 3
)

func newGuard() *guard {
	return &guard{now: time.Now, addresses: map[string]*tries{}, names: map[string]*tries{}, odd: map[string]*tries{}}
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
	add := func(t *tries, free int) {
		if t.failed++; t.failed >= free {
			t.until, t.said = now.Add(min(time.Second<<min(t.failed-free, 6), longestWait)), false
		}
	}
	a := g.of(g.addresses, address, now)
	if a.whose == nil {
		a.whose = map[string]int{}
	}
	a.whose[name]++
	add(a, addressTries)
	add(g.of(g.names, name, now), nameTries)
}

// oddToken is a token nobody has, and whether that is news: nobody guesses one, so
// whoever shows it is not held up, and does not fill what is written down either.
func (g *guard) oddToken(address string) (news bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.of(g.odd, address, g.now())
	t.failed++
	return t.failed <= oddTold
}

// of is what is held against a key, which is nothing when it has been long.
func (g *guard) of(of map[string]*tries, key string, now time.Time) *tries {
	t := of[key]
	if t == nil {
		g.forget(of, now)
		t = &tries{}
		of[key] = t
	}
	if now.Sub(t.last) > triesKept {
		t.failed, t.whose, t.until = 0, nil, time.Time{}
	}
	t.last = now
	return t
}

// passed is somebody who gave their password: what they got wrong before was theirs.
func (g *guard) passed(address, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := g.addresses[address]; t != nil {
		if t.failed -= t.whose[name]; t.failed < addressTries {
			t.until = time.Time{}
		}
		if delete(t.whose, name); t.failed <= 0 {
			delete(g.addresses, address)
		}
	}
	g.knows(address, name)
}

// known is somebody who came back with their token.
func (g *guard) known(address, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.knows(address, name)
}

// knows writes down that a name comes in from an address.
func (g *guard) knows(address, name string) {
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
