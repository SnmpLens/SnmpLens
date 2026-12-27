package engine

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestSomethingIsDoneAgainAndAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		var at []time.Duration
		waits := []time.Duration{5 * time.Minute, time.Second, 0, 40 * time.Second, 0}
		r := newRecurring(func(context.Context) time.Duration {
			at = append(at, time.Since(began))
			return waits[len(at)-1]
		}, func() { t.Error("said to have slept, which it did not") })
		r.start()
		time.Sleep(time.Hour) // it said not before it is woken
		r.now()
		time.Sleep(time.Hour)
		r.close()
		want := []time.Duration{0, 5 * time.Minute, 5*time.Minute + time.Second, time.Hour, time.Hour + 40*time.Second}
		if !slices.Equal(at, want) {
			t.Errorf("done at %v, not at %v", at, want)
		}
	})
}

// Asked for several times while it is being done, it is done once more: what it found may
// be of before.
func TestWhatIsAskedForMeanwhileIsDoneOnceMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := 0
		r := newRecurring(func(ctx context.Context) time.Duration {
			n++
			time.Sleep(time.Second)
			return time.Hour
		}, nil)
		r.start()
		for range 5 {
			time.Sleep(100 * time.Millisecond)
			r.now()
		}
		time.Sleep(time.Minute)
		if r.close(); n != 2 {
			t.Errorf("done %d times", n)
		}
	})
}

func TestWhatIsUnderWayIsEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ended := false
		r := newRecurring(func(ctx context.Context) time.Duration {
			<-ctx.Done()
			ended = true
			return time.Second
		}, nil)
		r.start()
		time.Sleep(time.Second)
		if r.close(); !ended {
			t.Error("closed while it was being done")
		}
	})
	newRecurring(nil, nil).close() // never started
}

func TestASleepIsSeen(t *testing.T) {
	const s, h = time.Second, time.Hour
	for _, c := range []struct {
		wall, counted, asked time.Duration
		slept                bool
		what                 string
	}{
		{30 * s, 30 * s, 30 * s, false, "a wait"},
		{45 * s, 45 * s, 30 * s, false, "a wait on a computer that is busy"},
		{8 * h, 30 * s, 30 * s, true, "a sleep, where the count stops"},
		{8 * h, 8 * h, 30 * s, true, "a sleep, where it does not"},
		{-2 * h, 30 * s, 30 * s, true, "a clock put back"},
		{31 * s, 30 * s, 30 * s, false, "a clock put right by a second"},
	} {
		if got := overslept(c.wall, c.counted, c.asked); got != c.slept {
			t.Errorf("%s: slept %v", c.what, got)
		}
	}
}
