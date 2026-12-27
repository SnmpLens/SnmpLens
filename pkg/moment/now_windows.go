package moment

import (
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// tick is the longest there is between two times Windows gives a program that asks for no
// more: 15.6 ms unless some program wants better.
const tick = 20 * time.Millisecond

// apart is how far the clock of the ticks and the precise one may be from each other: some
// tens of microseconds, which show at a tick.
const apart = time.Millisecond

var last struct {
	sync.Mutex
	given time.Time
}

// Now is the time. Go reads the one Windows writes at each tick, so that an answer of this
// very network took nothing at all; what went by since that tick is added to it, to the
// hour and to the clock that never goes back alike.
func Now() time.Time {
	t := ticked()
	var precise windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&precise)
	if late := time.Unix(0, precise.Nanoseconds()).Sub(t); late > 0 && late < tick {
		t = t.Add(late)
	}
	last.Lock()
	defer last.Unlock()
	if back := last.given.Sub(t); back > 0 && back < apart {
		return last.given
	}
	last.given = t
	return t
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
