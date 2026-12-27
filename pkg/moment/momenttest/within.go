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
