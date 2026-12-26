package server

import (
	"sync"
	"time"
)

// guard slows down whoever tries names and passwords, by the address they come from: what is
// got wrong under one name locks that account (accounts.Try), and this is for the one who
// tries one password under a thousand names. A computer that was let in as somebody already
// is not held up for that name: everybody behind one router would otherwise wait for whoever
// among them guesses.
type guard struct {
	now func() time.Time

	mu        sync.Mutex
	addresses map[string]*tries
	// odd are the addresses that showed a token nobody has.
	odd map[string]*tries
	// places are the addresses somebody came in from, and when they did last.
	places map[string]time.Time
}

type tries struct {
	// failed is how many times in a row, last the last of them, and until when
	// nothing more is heard.
	failed      int
	last, until time.Time
	// looking is how many are being looked at now. Past those that are free, one at a time:
	// a hundred sent at once would otherwise count for one.
	looking int
	// whose is how many of them were each name's: whoever comes in is forgiven their own, or
	// an account would be all it takes to try somebody else's.
	whose map[string]int
	// said says that somebody was turned away since, which is worth writing down
	// once and not at each of the thousands that follow.
	said bool
}

const (
	addressTries = 5
	longestWait  = time.Minute
	// triesKept is how long a failure is held against anybody, and maxTries how
	// many addresses are remembered at once.
	triesKept = 15 * time.Minute
	maxTries  = 10_000
	// oddTold is how many tokens nobody has are written down of an address in that
	// time: a window that was signed out shows its own once.
	oddTold = 3
)

func newGuard() *guard {
	return &guard{now: time.Now, addresses: map[string]*tries{}, odd: map[string]*tries{}, places: map[string]time.Time{}}
}

// place says that somebody came in from an address.
func (g *guard) place(address string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.places[address]
	return ok
}

// allows says whether something may be tried now from an address, which looked ends, and when
// it may not whether that is news.
func (g *guard) allows(address string) (ok, news bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if t := g.addresses[address]; t != nil && (now.Before(t.until) || t.failed >= addressTries && t.looking > 0 && now.Sub(t.last) <= triesKept) {
		news, t.said = !t.said, true
		return false, news
	}
	g.of(g.addresses, address, now).looking++
	return true, false
}

// looked is what was tried under a name, once it has been looked at: it was wrong or was not.
func (g *guard) looked(address, name string, wrong bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	t := g.of(g.addresses, address, now)
	t.looking = max(0, t.looking-1)
	if !wrong {
		return
	}
	if t.failed++; t.failed >= addressTries {
		t.until, t.said = now.Add(min(time.Second<<min(t.failed-addressTries, 6), longestWait)), false
	}
	if t.whose == nil {
		t.whose = map[string]int{}
	}
	t.whose[name]++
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

// of is what is held against an address, which is nothing when it has been long.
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

// passed is somebody who came in: what they got wrong before was theirs.
func (g *guard) passed(address, name string) {
	g.known(address)
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.addresses[address]
	if t == nil {
		return
	}
	if t.failed -= t.whose[name]; t.failed < addressTries {
		t.until = time.Time{}
	}
	if delete(t.whose, name); t.failed <= 0 && t.looking == 0 {
		delete(g.addresses, address)
	}
}

// known is an address somebody came in from.
func (g *guard) known(address string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, there := g.places[address]; !there && len(g.places) >= maxTries {
		oldest := address
		for k, at := range g.places {
			if oldest == address || at.Before(g.places[oldest]) {
				oldest = k
			}
		}
		delete(g.places, oldest)
	}
	g.places[address] = g.now()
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
