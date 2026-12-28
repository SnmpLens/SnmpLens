// Package again does something again and again, and sees that the computer slept meanwhile.
package again

import (
	"context"
	"sync"
	"time"
)

// Loop does something again and again until it is closed. What asks a device at a pace of
// its own is a session (pkg/monitor); this is for the rest.
type Loop struct {
	// do does it, and says in how long it is to be done again: not before it is woken
	// when that is 0. It ends with its context.
	do func(ctx context.Context) time.Duration
	// slept is told, when there is one, that the computer was asleep, or that its clock
	// was put right: what was found before says nothing of now.
	slept func()

	wake chan struct{}
	stop context.CancelFunc
	loop sync.WaitGroup
}

const (
	// lookAgain bounds a wait: no timer runs while the computer sleeps, and what was due
	// meanwhile would come as late as it slept.
	lookAgain = 30 * time.Second
	// settling is what is left to a computer that wakes to find its network again.
	settling = time.Minute
)

// New makes one, which does nothing before Start.
func New(do func(ctx context.Context) time.Duration, slept func()) *Loop {
	return &Loop{do: do, slept: slept, wake: make(chan struct{}, 1)}
}

// Start does it for the first time, and goes on until Close.
func (r *Loop) Start() {
	ctx, stop := context.WithCancel(context.Background())
	r.stop = stop
	r.loop.Go(func() { r.run(ctx) })
}

// Close stops it, and waits for what is under way to have ended. One that was never
// started is closed too.
func (r *Loop) Close() {
	if r.stop != nil {
		r.stop()
	}
	r.loop.Wait()
}

// Now has it done at once.
func (r *Loop) Now() {
	select {
	case r.wake <- struct{}{}:
	default: // it is about to be
	}
}

func (r *Loop) run(ctx context.Context) {
	for left := time.Duration(0); ; {
		if left <= 0 {
			left = r.do(ctx)
		}
		var timer <-chan time.Time
		wait := min(left, lookAgain)
		if left > 0 {
			timer = time.After(wait)
		}
		before := time.Now()
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
			left = 0
			continue
		case <-timer:
		}
		now := time.Now()
		if left -= now.Sub(before); overslept(now.Round(0).Sub(before.Round(0)), now.Sub(before), wait) {
			if r.slept != nil {
				r.slept()
			}
			left = settling
		}
	}
}

// overslept says that a wait was not one: by the clock on the wall it lasted something
// else than was counted, or it lasted far longer than was asked. Which of the two shows a
// sleep depends on the system, whose count stops meanwhile or does not.
func overslept(wall, counted, asked time.Duration) bool {
	const most = time.Minute
	return (wall-counted).Abs() > most || counted-asked > most
}
