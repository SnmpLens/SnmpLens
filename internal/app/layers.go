package app

import (
	"context"
	"sync"
	"time"

	"SnmpLens/pkg/vpn"
)

// The layers of a map (design/map-layers.md): what its devices are asked beside
// their neighbours, for the layers switched on and for no other.

// LayerRound is what the devices of a map are asked for its layers.
type LayerRound struct {
	Devices []string
	// VPN has the tunnels of each read.
	VPN bool
}

// LayerReading is what a device said: nil what it was not asked, or did not
// answer, Wrong saying why.
type LayerReading struct {
	// At is when it began to be read: what it counts is compared with the
	// reading before.
	At    time.Time
	VPN   *vpn.Summary
	Wrong string
}

const (
	// layerParallel is how many devices are read at once.
	layerParallel = 16
	// maxMapTunnels is how many rows of a table are read for a map, which draws
	// the first of them alone.
	maxMapTunnels = 5_000
)

// ReadLayers asks the devices of a map for what its layers show. said is told
// how many were read. One that did not answer is no error of the others'.
func (l *Lifecycle) ReadLayers(ctx context.Context, round LayerRound, said func(done, of int)) (map[string]LayerReading, error) {
	if said == nil {
		said = func(int, int) {}
	}
	d := l.a.loadSettings()
	out := make(map[string]LayerReading, len(round.Devices))
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, layerParallel)
	for _, device := range round.Devices {
		req, unasked := l.a.snmpRequest(targetIdentity(d, device), []string{device})
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if ctx.Err() != nil {
				return
			}
			r := LayerReading{At: time.Now()}
			switch {
			case unasked != nil: // its credentials cannot be opened
				r.Wrong = unasked.Error()
			case round.VPN:
				t := &vpn.Table{}
				if err := l.readTunnels(ctx, req, t, func(s vpn.Source) []string { return s.Brief }, maxMapTunnels, func(int) {}); err != nil {
					r.Wrong = err.Error()
				} else {
					t.Arrange()
					r.VPN = t.Summary()
				}
			}
			mu.Lock()
			defer mu.Unlock()
			out[device] = r
			said(len(out), len(round.Devices))
		})
	}
	wg.Wait()
	return out, ctx.Err()
}
