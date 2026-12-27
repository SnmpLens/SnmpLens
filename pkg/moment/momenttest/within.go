// Package momenttest says how long something takes on a machine that may be doing
// something else.
package momenttest

import (
	"testing"
	"time"
)

// Within has what done until one time took no longer than most, five times at most, and fails
// t when none did. A machine that stops for a moment, as those the tests run on do, makes a
// time longer and never shorter; what is slow by itself is slow every time.
//
// It is for what takes a moment and would take several. Where the wrong thing can be made to
// last as long as one likes, one time is enough: have it last far longer than any machine
// stops, and ask for less.
func Within(t testing.TB, most time.Duration, what func()) {
	t.Helper()
	var shortest time.Duration
	for try := range 5 {
		start := time.Now()
		what()
		took := time.Since(start)
		if took <= most {
			return
		}
		if try == 0 || took < shortest {
			shortest = took
		}
	}
	t.Errorf("it takes %v, the shortest of five times; no more than %v was expected", shortest, most)
}

// Patiently does what with a wait of from, then of twice as much, until it says that it came
// out as expected or has been given several seconds. It is for a question whose silences have
// to be waited for, which one would have short, beside answers that come late on a machine
// that stops for a moment. What it says is the caller's to look at: one that is wrong stays
// so however long it waits.
func Patiently(from time.Duration, what func(wait time.Duration) bool) {
	for wait := from; !what(wait) && wait < 8*time.Second; wait *= 2 {
	}
}
