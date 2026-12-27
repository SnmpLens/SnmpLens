//go:build !js

package network

import (
	"context"
	"net/netip"
	"time"
)

// pathRefuses says that somebody answered that the way goes no further. It is at a step of
// the way itself, so what it refuses begins at the next one, whichever probe it says it of:
// a router looks for a host that is not there for seconds, then has a word for the last alone.
func pathRefuses(what string) bool {
	return what != PathLost && what != PathUnsent && what != PathStep && !pathReached(what)
}

// far is the last step a router was lately heard at.
func (w *pathWay) far(round int) int {
	for hop := PathSteps; hop > 0; hop-- {
		if w.router[hop] > 0 && w.router[hop] > round-pathLately {
			return hop
		}
	}
	return 0
}

// pathPacket is a probe: how far it goes, and how large it is with its headers. whole has it
// refused rather than cut in pieces.
type pathPacket struct {
	hops, size int
	whole      bool
	wait       time.Duration
}

// pathAnswer is what became of it. mtu is what a router that found it too big would take.
type pathAnswer struct {
	what string
	from netip.Addr
	took time.Duration
	mtu  int
	err  error
}

// pathLink is what the probes leave by. probe returns once what became of one is known, its
// wait is over or the context ends; it is called from several goroutines at once.
type pathLink interface {
	probe(ctx context.Context, p pathPacket) pathAnswer
	close()
}
