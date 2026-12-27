//go:build !js

package network

import (
	"context"
	"net/netip"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// A path is followed for as long as its page is open, a night and more: what one probe or one
// round takes is given back before the next.
func TestAPathFollowedForHoursHoldsNoMoreThanAtFirst(t *testing.T) {
	most := 0
	before := runtime.NumGoroutine()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Minute)
		defer cancel()
		q := PathRequest{Target: "192.0.2.99", Over: PathICMP, Every: time.Second}
		newPathRun(&fakePath{steps: 12}, pathHost, q, func(PathNews) { most = max(most, runtime.NumGoroutine()) }).run(ctx)
	})
	if most > before+2*pathFlying {
		t.Errorf("%d goroutines are there after twenty minutes, and %d were before", most, before)
	}
}

// synctest fails when something is left waiting for ever.
func TestAPathStoppedWhileNamesAreAskedLeavesNothingBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		q := PathRequest{Target: "192.0.2.99", Over: PathICMP, Every: time.Second, Names: true}
		run := newPathRun(&fakePath{steps: 20}, pathHost, q, func(PathNews) {})
		run.name = func(ctx context.Context, _ string) string {
			<-ctx.Done()
			return ""
		}
		run.run(ctx)
	})
}

// late is a path that says which probes were asked for once nobody waited for them, or once
// it was closed, which on Windows is a handle that may be somebody else's by then.
type late struct {
	fakePath
	over          atomic.Bool
	ended, closed atomic.Int32
}

func (l *late) probe(ctx context.Context, p pathPacket) pathAnswer {
	if ctx.Err() != nil {
		l.ended.Add(1)
	}
	if l.over.Load() {
		l.closed.Add(1)
	}
	return l.fakePath.probe(ctx, p)
}

func TestTheLargestPacketIsLookedForWithNoProbeTooMany(t *testing.T) {
	var l *late
	synctest.Test(t, func(t *testing.T) {
		l = &late{fakePath: fakePath{steps: 5}}
		if got := findLargest(t.Context(), l, netip.MustParseAddr("192.0.2.99"), 1500, PathSteps, func(PathLargest) {}); got.Octets != 1500 {
			t.Errorf("found %+v", got)
		}
		l.over.Store(true)
	})
	if l.ended.Load() > 0 || l.closed.Load() > 0 {
		t.Errorf("%d probes left once the answer was there, %d of them once the path was closed", l.ended.Load(), l.closed.Load())
	}
}
