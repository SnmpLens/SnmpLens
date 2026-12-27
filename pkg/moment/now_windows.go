package moment

import (
	"time"

	"golang.org/x/sys/windows"
)

// tick is the longest there is between two times Windows gives a program that asks for no
// more: 15.6 ms unless some program wants better.
const tick = 20 * time.Millisecond

// Now is the time. Go reads the one Windows writes at each tick, so that an answer of this
// very network took nothing at all; what went by since that tick is added to it, to the
// hour and to the clock that never goes back alike.
func Now() time.Time {
	t := time.Now()
	var precise windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&precise)
	if late := time.Unix(0, precise.Nanoseconds()).Sub(t); late > 0 && late < tick {
		return t.Add(late)
	}
	return t
}
