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

// lets says whether a password may be tried, and gives it up.
func (g *guard) lets(address, name string) bool {
	ok, _ := g.allows(address, name)
	if ok {
		g.looked(address, name, false)
	}
	return ok
}

// failed is a password that was wrong.
func (g *guard) failed(address, name string) { g.looked(address, name, true) }

// Whoever gets passwords wrong waits longer and longer, and nobody else does.
func TestWhoeverGuessesWaits(t *testing.T) {
	g, now := newTestGuard()
	for i := range addressTries {
		if !g.lets("a", "alice") {
			t.Fatalf("the %d. try is not heard", i+1)
		}
		g.failed("a", "alice")
	}
	if g.lets("a", "alice") || g.lets("a", "bob") {
		t.Error("they go on at once")
	}
	if !g.lets("b", "alice") {
		t.Error("alice is kept out by somebody else")
	}
	wait := time.Second
	for range 10 {
		if *now = now.Add(wait - time.Millisecond); g.lets("a", "alice") {
			t.Errorf("heard again before %v", wait)
		}
		if *now = now.Add(time.Millisecond); !g.lets("a", "alice") {
			t.Errorf("not heard after %v", wait)
		}
		g.failed("a", "alice")
		wait = min(2*wait, longestWait)
	}
	if *now = now.Add(triesKept + time.Second); !g.lets("a", "alice") {
		t.Error("it is held against them for ever")
	}
	if g.failed("a", "alice"); !g.lets("a", "alice") {
		t.Error("one mistake, much later, and they wait")
	}
}

// A name that is tried from everywhere is slowed, and whoever has come in from an
// address still comes in from there.
func TestANameTriedFromEverywhere(t *testing.T) {
	g, now := newTestGuard()
	g.passed("home", "alice")
	for i := range nameTries {
		g.failed(fmt.Sprint("elsewhere ", i), "alice")
	}
	if g.lets("another place", "alice") {
		t.Error("the name goes on being tried")
	}
	if !g.lets("home", "alice") || !g.lets("another place", "bob") {
		t.Error("alice is kept out of her own, or bob with her")
	}
	*now = now.Add(time.Second)
	if g.passed("home", "alice"); !g.lets("another place", "alice") {
		t.Error("it never ends")
	}
	if g.failed("another place", "alice"); g.lets("a third place", "alice") {
		t.Error("alice coming in has the others begin again")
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
		if g.lets("a", "alice") {
			heard++
			g.failed("a", "alice")
		}
		if g.lets("a", "bob") {
			g.passed("a", "bob")
		}
	}
	if heard != addressTries {
		t.Errorf("%d guesses at alice's were heard from where bob comes in", heard)
	}
	// Those who come in themselves meanwhile are as many as there are.
	if *now = now.Add(longestWait); !g.lets("a", "alice") {
		t.Error("alice waits for ever")
	}
	if g.passed("a", "alice"); g.addresses["a"] != nil || !g.lets("a", "bob") {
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
	if !g.lets("a", "alice") {
		t.Error("whoever was signed out may not give their password")
	}
	if *now = now.Add(triesKept + time.Second); news("a") != oddTold {
		t.Error("never said again")
	}
	// Whoever comes back by one that is good comes in from there.
	g.known("home", "alice")
	for i := range nameTries {
		g.failed(fmt.Sprint("elsewhere ", i), "alice")
	}
	if !g.lets("home", "alice") || g.lets("another place", "alice") {
		t.Error("where she came back from is not hers")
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
			if _, is := g.allows("a", "alice"); is {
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
	}
	for i := range maxTries + 50 {
		g.oddToken(fmt.Sprint(i))
	}
	if len(g.addresses) > maxTries || len(g.names) > maxTries || len(g.odd) > maxTries {
		t.Errorf("%d addresses, %d names and %d odd ones", len(g.addresses), len(g.names), len(g.odd))
	}
	if g.addresses["0"] != nil || g.addresses[fmt.Sprint(maxTries+49)] == nil {
		t.Error("it is not the oldest that goes")
	}
}

// Somebody who has come in from an address is not kept out of it by what others get wrong
// there, and their own password is no freer to be guessed for that.
func TestColleaguesShareAnAddress(t *testing.T) {
	g, now := newTestGuard()
	g.known("office", "alice")
	for range 50 {
		g.failed("office", "bob")
	}
	if g.lets("office", "carol") || !g.lets("office", "alice") {
		t.Error("alice is kept out by whoever sits beside her")
	}
	guesses := 0
	for range 3600 {
		if ok, _ := g.allows("office", "alice"); ok {
			g.failed("office", "alice")
			guesses++
		}
		*now = now.Add(time.Second)
	}
	if guesses > 75 {
		t.Errorf("%d guesses of hers in an hour", guesses)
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
		if ok, _ := g.allows("a", "alice"); ok {
			at++
		}
	}
	if at != 1 {
		t.Errorf("%d at once", at)
	}
	if g.looked("a", "alice", false); !g.lets("a", "alice") {
		t.Error("one that was no guess keeps the others out")
	}
}
