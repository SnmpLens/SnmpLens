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

func (g *guard) lets(address, name string) bool { ok, _ := g.allows(address, name); return ok }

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
	if len(g.addresses) > maxTries || len(g.names) > maxTries {
		t.Errorf("%d addresses and %d names", len(g.addresses), len(g.names))
	}
	if g.addresses["0"] != nil || g.addresses[fmt.Sprint(maxTries+49)] == nil {
		t.Error("it is not the oldest that goes")
	}
}
