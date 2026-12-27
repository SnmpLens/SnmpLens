package moment

import (
	"time"

	"golang.org/x/sys/windows"
)

var clock fine

// Now is the time. Go reads the one Windows writes at each tick, so that an answer of this
// very network took nothing at all.
func Now() time.Time { return clock.now(ticked, precise) }

// precise is the hour as finely as Windows knows it.
func precise() time.Time {
	var at windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&at)
	return time.Unix(0, at.Nanoseconds())
}

// ticked is the time at a tick. The hour and the clock that never goes back are read one
// after the other: with a tick between the two, one would be of the tick before.
func ticked() time.Time {
	t := time.Now()
	for range 3 {
		again := time.Now()
		if again == t { // both clocks, where Equal looks at one
			break
		}
		t = again
	}
	return t
}
