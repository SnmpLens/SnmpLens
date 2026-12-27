package moment

import (
	"sync"
	"time"
)

// tick is the longest there is between two times Windows gives a program that asks for no
// more: 15.6 ms unless some program wants better.
const tick = 20 * time.Millisecond

// fine makes a time that is fine of two that a system gives: the one it writes at each tick,
// which has the clock that never goes back, and the precise hour, which has not.
type fine struct {
	sync.Mutex
	given time.Time
}

// now is the last tick with what went by since added to it, to the hour and to the clock
// that never goes back alike.
//
// A program left aside for more than a tick between the two reads them again: what went by
// is not known, and the tick alone would be before what was given last. Whatever else has it
// be before, a clock put right meanwhile or another goroutine, what was given last is given
// again. It is never ahead by more than a tick, so that lasts no longer.
func (f *fine) now(ticked, precise func() time.Time) time.Time {
	var t time.Time
	for range 5 {
		t = ticked()
		late := precise().Sub(t)
		if late < tick {
			t = t.Add(max(late, 0))
			break
		}
	}
	f.Lock()
	defer f.Unlock()
	if f.given.After(t) {
		return f.given
	}
	f.given = t
	return t
}
