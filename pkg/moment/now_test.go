package moment

import (
	"testing"
	"time"
)

// A clock that moves by steps of a millisecond would give the same time many times over.
func TestTheTimeIsFine(t *testing.T) {
	seen := map[int64]bool{}
	start := Now()
	for Since(start) < 20*time.Millisecond {
		seen[Now().UnixNano()] = true
	}
	if len(seen) < 100 {
		t.Errorf("%d different times in 20 ms", len(seen))
	}
	// The nearest of several: this may be left aside between the two.
	off := time.Hour
	for range 5 {
		off = min(off, (time.Since(start) - Since(start)).Abs())
	}
	if off > 30*time.Millisecond {
		t.Errorf("%s from Go's own", off)
	}
}

// What is measured is never negative, by the one clock or the other.
func TestTheTimeNeverGoesBack(t *testing.T) {
	last := Now()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		at := Now()
		if at.Sub(last) < 0 {
			t.Fatalf("%s back", last.Sub(at))
		}
		last = at
	}
}
