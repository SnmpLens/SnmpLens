//go:build !js

package network

import (
	"context"
	"net/netip"
	"sync"
	"time"
)

// The largest packet that goes through to a host. One too large is sent not to be cut in
// pieces: the router before the narrower network says that it is too big and, most often,
// what would do. Where nobody says it, large packets only disappear, which is what a
// tunnel often does behind a firewall that drops the message: the size is then found by
// halves, and the last step they get to by having them run out of time to live on the way.

const (
	largestTries = 3
	// largestAgain is how long after one of them the next leaves, and largestWait how long
	// each waits.
	largestAgain = 300 * time.Millisecond
	largestWait  = 1200 * time.Millisecond
	// largestHops is a time to live that gets anywhere.
	largestHops = 64
	// largestTold is how many times a router's word is taken for the next size.
	largestTold = 6
)

// findLargest tries sizes from what the link takes down. last is the step the host is at,
// or how far it may be.
func findLargest(ctx context.Context, link pathLink, to netip.Addr, linkMTU, last int, tell func(PathLargest)) PathLargest {
	found := PathLargest{Link: linkMTU}
	try := func(size, hops int) pathAnswer {
		ctx, enough := context.WithCancel(ctx)
		// Those that are not needed any more do not leave, and none is left on its way: the
		// link may be closed next.
		var sent sync.WaitGroup
		defer sent.Wait()
		defer enough()
		answers := make(chan pathAnswer, largestTries)
		for i := range largestTries {
			sent.Go(func() {
				if pause(ctx, time.Duration(i)*largestAgain); ctx.Err() != nil {
					answers <- pathAnswer{}
					return
				}
				answers <- link.probe(ctx, pathPacket{hops: hops, size: size, whole: true, wait: largestWait})
			})
		}
		var last pathAnswer
		for range largestTries {
			if last = <-answers; last.what != PathLost && last.what != PathUnsent {
				break
			}
		}
		return last
	}
	// Whatever carries IP takes that much, so what is less is not looked at closely.
	least := 576
	if to.Is6() {
		least = 1280
	}
	switch a := try(pathSize, largestHops); {
	case a.what == PathUnsent && a.err != nil:
		found.Err = sendError(a.err)
		return found
	case !pathReached(a.what):
		found.Unknown = true
		return found
	}
	good, bad, told, silent := pathSize, 0, 0, false
	exact := 0 // what a router says would do
	size := linkMTU
	if size <= 0 {
		size = 1500
	}
	size = min(size, largestIP)
	for ctx.Err() == nil {
		found.Trying = size
		tell(found)
		a := try(size, largestHops)
		if pathReached(a.what) {
			good = size
			if bad == 0 || size == exact {
				break
			}
		} else {
			bad, silent, exact = size, a.what != PathTooBig, a.mtu
			if a.from.IsValid() && !silent {
				found.By = a.from.String()
			}
			if told++; a.mtu > good && a.mtu < size && told <= largestTold {
				size = a.mtu
				continue
			}
		}
		switch {
		case bad-good <= 1:
			size = 0
		case good < least && least < bad:
			size = least
		default:
			size = (good + bad) / 2
		}
		if size == 0 {
			break
		}
	}
	found.Trying, found.Octets, found.Black = 0, good, bad > 0 && silent
	if found.Black {
		found.By = ""
		for first := 1; first < last && first <= found.Step+1; first += pathAhead {
			steps := make(chan int, pathAhead)
			for hop := first; hop < first+pathAhead; hop++ {
				go func() {
					if hop < last && try(bad, hop).what == PathStep {
						steps <- hop
					} else {
						steps <- 0
					}
				}()
			}
			for range pathAhead {
				found.Step = max(found.Step, <-steps)
			}
		}
	}
	return found
}
