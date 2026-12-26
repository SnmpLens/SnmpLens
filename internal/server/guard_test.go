package server

import (
	"fmt"
	"testing"
	"time"
)

func newTestGuard() (*guard, *time.Time) {
	g, now := newGuard(), time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	return g, &now
}

// lets says whether something may be tried, and gives it up.
func (g *guard) lets(address string) bool {
	ok, _ := g.allows(address)
	if ok {
		g.looked(address, "", false)
	}
	return ok
}

// failed is a password that was wrong.
func (g *guard) failed(address, name string) { g.looked(address, name, true) }

// Whoever gets passwords wrong waits longer and longer, and nobody else does.
func TestWhoeverGuessesWaits(t *testing.T) {
	g, now := newTestGuard()
	for i := range addressTries {
		if !g.lets("a") {
			t.Fatalf("the %d. try is not heard", i+1)
		}
		g.failed("a", fmt.Sprint("name ", i))
	}
	if g.lets("a") {
		t.Error("they go on at once")
	}
	if !g.lets("b") {
		t.Error("so does somebody else")
	}
	wait := time.Second
	for range 10 {
		if *now = now.Add(wait - time.Millisecond); g.lets("a") {
			t.Errorf("heard again before %v", wait)
		}
		if *now = now.Add(time.Millisecond); !g.lets("a") {
			t.Errorf("not heard after %v", wait)
		}
		g.failed("a", "alice")
		wait = min(2*wait, longestWait)
	}
	if *now = now.Add(triesKept + time.Second); !g.lets("a") {
		t.Error("it is held against them for ever")
	}
	if g.failed("a", "alice"); !g.lets("a") {
		t.Error("one mistake, much later, and they wait")
	}
}

// Whoever comes in is forgiven what they got wrong, and nothing of what was tried under
// other names: an account would be all it takes to guess at somebody else's.
func TestComingInForgivesOnesOwn(t *testing.T) {
	g, now := newTestGuard()
	for range addressTries - 1 {
		g.failed("a", "bob")
	}
	if g.passed("a", "bob"); g.addresses["a"] != nil {
		t.Error("bob's own mistakes are held against him")
	}
	heard := 0
	for range 60 {
		if g.lets("a") {
			heard++
			g.failed("a", "alice")
		}
		g.passed("a", "bob")
	}
	if heard != addressTries {
		t.Errorf("%d guesses at alice's were heard from where bob comes in", heard)
	}
	// Those who come in themselves meanwhile are as many as there are.
	if *now = now.Add(longestWait); !g.lets("a") {
		t.Error("alice waits for ever")
	}
	if g.passed("a", "alice"); g.addresses["a"] != nil {
		t.Error("they were hers after all, and the address still waits")
	}
}

// A token nobody has is written down a few times and no more, whoever makes them up.
func TestOddTokensAreNewsAFewTimes(t *testing.T) {
	g, now := newTestGuard()
	news := func(from string) (n int) {
		for range 100 {
			if g.oddToken(from) {
				n++
			}
		}
		return n
	}
	if n := news("a"); n != oddTold {
		t.Errorf("said %d times", n)
	}
	if n := news("b"); n != oddTold {
		t.Errorf("said %d times of another", n)
	}
	if !g.lets("a") {
		t.Error("whoever was signed out may not give their password")
	}
	if *now = now.Add(triesKept + time.Second); news("a") != oddTold {
		t.Error("never said again")
	}
}

// Being turned away is said once, whatever the number of tries.
func TestBeingTurnedAwayIsNewsOnce(t *testing.T) {
	g, now := newTestGuard()
	for range addressTries {
		g.failed("a", "alice")
	}
	news := func() (n int) {
		for range 100 {
			if _, is := g.allows("a"); is {
				n++
			}
		}
		return n
	}
	if n := news(); n != 1 {
		t.Errorf("said %d times", n)
	}
	*now = now.Add(time.Second)
	if g.failed("a", "alice"); news() != 1 {
		t.Error("not said of the next wait")
	}
}

// Whoever has every address there is does not have the server keep them all.
func TestWhatIsRememberedIsBounded(t *testing.T) {
	g, now := newTestGuard()
	for i := range maxTries + 50 {
		*now = now.Add(time.Millisecond)
		g.failed(fmt.Sprint(i), fmt.Sprint("name ", i))
		g.known(fmt.Sprint(i))
	}
	for i := range maxTries + 50 {
		g.oddToken(fmt.Sprint(i))
	}
	if len(g.addresses) > maxTries || len(g.places) > maxTries || len(g.odd) > maxTries {
		t.Errorf("%d addresses, %d places and %d odd ones", len(g.addresses), len(g.places), len(g.odd))
	}
	last := fmt.Sprint(maxTries + 49)
	if g.addresses["0"] != nil || g.addresses[last] == nil || g.place("0") || !g.place(last) {
		t.Error("it is not the oldest that goes")
	}
}

// What is being looked at counts before it is known to be wrong.
func TestGuessesAtOnceCount(t *testing.T) {
	g, _ := newTestGuard()
	for range addressTries {
		g.failed("a", "alice")
	}
	g.addresses["a"].until = time.Time{}
	at := 0
	for range 10 {
		if ok, _ := g.allows("a"); ok {
			at++
		}
	}
	if at != 1 {
		t.Errorf("%d at once", at)
	}
	if g.looked("a", "alice", false); !g.lets("a") {
		t.Error("one that was no guess keeps the others out")
	}
}
