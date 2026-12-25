package app

import (
	"context"
	"sync"
	"time"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/vpn"
)

// The layers of a map (design/map-layers.md): what its devices are asked beside
// their neighbours, for the layers switched on and for no other. What is asked for
// each, and how the answer is read, is pkg/layers'.

// LayerRound is what the devices of a map are asked for its layers.
type LayerRound struct {
	// Ask are the layers each device is read for.
	Ask map[string][]string
}

// LayerReading is what a device said: nil what it was not asked, or did not
// answer, Wrong saying why.
type LayerReading struct {
	// At is when it began to be read: what it counts is compared with the
	// reading before.
	At time.Time
	layers.Said
	Wrong string
}

const (
	// layerParallel is how many devices are read at once.
	layerParallel = 16
	// maxMapTunnels is how many rows of a table are read for a map, which draws
	// the first of them alone.
	maxMapTunnels = 5_000
)

// layerReaders read one layer of one device.
var layerReaders = map[string]func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error{
	layers.VPN: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		t := &vpn.Table{}
		if err := l.readTunnels(ctx, req, t, func(s vpn.Source) []string { return s.Brief }, maxMapTunnels, func(int) {}); err != nil {
			return err
		}
		t.Arrange()
		s.VPN = t.Summary()
		return nil
	},
	layers.Links: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		w, err := l.a.walkOf(ctx, req, layers.PortRoots)
		if err != nil {
			return err
		}
		if layers.SaysParts(w) {
			parts, err := l.a.walkOf(ctx, req, layers.PartRoots)
			if err != nil {
				return err
			}
			w = append(w, parts...)
		}
		s.Ports = layers.ReadPorts(w)
		return nil
	},
	layers.Vlans: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		w, err := l.a.walkOf(ctx, req, layers.VLANRoots)
		s.VLANs = said(err, w, layers.ReadVLANs)
		return err
	},
	layers.Tree: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		w, err := l.a.walkOf(ctx, req, layers.TreeRoots)
		s.Tree = said(err, w, func(w portmap.Walk) *layers.SpanningTree { return layers.ReadTree(w, time.Now()) })
		return err
	},
	layers.Routes: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		w, err := l.a.walkOf(ctx, req, layers.RoutingRoots)
		s.Routing = said(err, w, func(w portmap.Walk) *layers.Routing { return layers.ReadRouting(w, time.Now()) })
		return err
	},
	layers.Served: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		w, err := l.a.walkOf(ctx, req, layers.ServiceRoots)
		if err != nil {
			return err
		}
		sockets, err := l.a.walkSome(ctx, req, layers.SocketRoots, layers.MaxSockets)
		s.Services = said(err, append(w, sockets...), layers.ReadServices)
		return err
	},
	layers.Plugged: func(l *Lifecycle, ctx context.Context, req snmp.SnmpRequest, s *layers.Said) error {
		w, err := l.a.walkOf(ctx, req, layers.PluggedRoots)
		if err != nil {
			return err
		}
		held, err := l.a.walkSome(ctx, req, layers.ARPRoots, layers.MaxHeld)
		if err != nil {
			return err
		}
		s.Machines = layers.ReadMachines(append(w, held...), l.a.tablesByVLAN(ctx, req, w))
		return nil
	},
}

// said reads what was walked, nil when it could not be.
func said[T any](err error, w portmap.Walk, read func(portmap.Walk) *T) *T {
	if err != nil {
		return nil
	}
	return read(w)
}

// ReadLayers asks the devices of a map for what its layers show. progress is told
// how many were read. One that did not answer is no error of the others', and what
// it said before that is kept.
func (l *Lifecycle) ReadLayers(ctx context.Context, round LayerRound, progress func(done, of int)) (map[string]LayerReading, error) {
	if progress == nil {
		progress = func(int, int) {}
	}
	identity := identitiesOf(l.a.loadSettings())
	out := make(map[string]LayerReading, len(round.Ask))
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, layerParallel)
	for device, ask := range round.Ask {
		req, unasked := l.a.snmpRequest(identity(device), []string{device})
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if ctx.Err() != nil {
				return
			}
			r := LayerReading{At: time.Now()}
			if unasked != nil { // its credentials cannot be opened
				r.Wrong, ask = unasked.Error(), nil
			}
			for _, layer := range ask {
				read := layerReaders[layer]
				if read == nil {
					continue
				}
				if err := read(l, ctx, req, &r.Said); err != nil {
					// A device that stopped answering is not waited for again.
					r.Wrong = err.Error()
					break
				}
			}
			mu.Lock()
			defer mu.Unlock()
			out[device] = r
			progress(len(out), len(round.Ask))
		})
	}
	wg.Wait()
	return out, ctx.Err()
}
