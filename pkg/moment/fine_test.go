package moment

import (
	"testing"
	"time"
)

// system is a computer whose time is written every 15.6 ms. asides are for how long the
// program is left aside after each time it reads that one.
type system struct {
	from   time.Time
	at     time.Duration // since from
	set    time.Duration // how far its hour was put forward
	asides []time.Duration
}

func (s *system) ticked() time.Time {
	t := s.from.Add(s.at.Truncate(15600 * time.Microsecond))
	if len(s.asides) > 0 {
		s.at += s.asides[0]
		s.asides = s.asides[1:]
	}
	return t
}

func (s *system) precise() time.Time { return s.from.Add(s.at + s.set).Round(0) }

// The time is what the system knows to the finest, wherever in a tick it is asked.
func TestATimeWithinATick(t *testing.T) {
	s, f := &system{from: time.Now()}, &fine{}
	for s.at < 100*time.Millisecond {
		if got := f.now(s.ticked, s.precise).Sub(s.from); got != s.at {
			t.Fatalf("%s, not %s", got, s.at)
		}
		s.at += 700 * time.Microsecond
	}
}

// Left aside for longer than a tick between the two times it reads, once or each time, a
// program is not told that it is earlier than it was.
func TestAProgramLeftAsideDoesNotGoBack(t *testing.T) {
	const long = 25 * time.Millisecond
	for _, asides := range [][]time.Duration{{long}, {long, long, long}, {long, long, long, long, long, long}} {
		s, f := &system{from: time.Now(), at: 14 * time.Millisecond}, &fine{}
		before := f.now(s.ticked, s.precise)
		s.asides = asides
		got := f.now(s.ticked, s.precise)
		if got.Before(before) {
			t.Errorf("aside %d times: %s back", len(asides), before.Sub(got))
		}
		if len(asides) < 5 && got.Sub(s.from) != s.at {
			t.Errorf("aside %d times: %s, not %s", len(asides), got.Sub(s.from), s.at)
		}
	}
}

// An hour put right between the two has nothing go back either, nor stop for longer than a
// tick.
func TestAnHourPutRightDoesNotGoBack(t *testing.T) {
	for _, set := range []time.Duration{10 * time.Millisecond, time.Hour, -10 * time.Millisecond, -time.Hour} {
		s, f := &system{from: time.Now()}, &fine{}
		last := f.now(s.ticked, s.precise)
		s.set = set
		last = later(t, set, last, f.now(s.ticked, s.precise))
		s.set = 0 // the next tick has it
		for range 200 {
			s.at += 200 * time.Microsecond
			last = later(t, set, last, f.now(s.ticked, s.precise))
		}
		if off := s.at - last.Sub(s.from); off.Abs() > tick {
			t.Errorf("put right by %s: %s off after 40 ms", set, off)
		}
	}
}

func later(t *testing.T, set time.Duration, last, at time.Time) time.Time {
	t.Helper()
	if at.Before(last) {
		t.Errorf("put right by %s: %s back", set, last.Sub(at))
	}
	return at
}
