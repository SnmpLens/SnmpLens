package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"SnmpLens/internal/team"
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

// Hears has what was just said for the layers take the place of what was said before, and
// keep of it what a device forgets: a tunnel or a neighbour that is down is in no table.
func (s *MapSeen) Hears(r LayerReading) {
	if r.VPN != nil {
		r.VPN.Since(s.VPN, r.At)
	}
	if r.Routing != nil {
		r.Routing.Remember(s.Routing, r.At)
	}
	if r.Services != nil {
		r.Services.Against(s.Services)
	}
	s.Take(r.Said)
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
	out := make(map[string]LayerReading, len(round.Ask))
	var mu sync.Mutex
	err := l.a.place().readLayers(ctx, round, func(device string, r LayerReading) {
		mu.Lock()
		defer mu.Unlock()
		if out[device] = r; progress != nil {
			progress(len(out), len(round.Ask))
		}
	})
	return out, err
}

// readLayers asks them from here. said is told of each as it is read, on several goroutines.
func (a *App) readLayers(ctx context.Context, round LayerRound, said func(device string, r LayerReading)) error {
	identity := identitiesOf(a.loadSettings())
	l := &Lifecycle{a: a}
	var wg sync.WaitGroup
	turn := make(chan struct{}, layerParallel)
	for device, ask := range round.Ask {
		req, unasked := a.snmpRequest(identity(device), []string{device})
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
			said(device, r)
		})
	}
	wg.Wait()
	return ctx.Err()
}

// --- In a team ---

// joining are the layers that join what no cable does: a server reads those itself, and
// remembers what each device last said (outage.go). A window reads the others through it.
var joining = []string{layers.VPN, layers.Routes}

// TeamLayers reads the joining layers of some devices, each told as it is read.
func (x *Answerer) TeamLayers(ctx context.Context, round LayerRound, part func(map[string]LayerReading)) error {
	t, m := x.t, &x.t.rounds
	d, err := t.a.readSettings()
	if err != nil {
		return err
	}
	follow, listed, ask := x.mayFollow(), x.seesOf(d), map[string][]string{}
	for device, of := range round.Ask {
		if !listed[device] && !(follow && t.followed(device)) {
			part(map[string]LayerReading{device: {At: time.Now(), Wrong: team.NotListed.Error()}})
			continue
		}
		ask[device] = only(of, func(layer string) bool { return slices.Contains(joining, layer) })
	}
	return t.a.readLayers(ctx, LayerRound{Ask: ask}, func(device string, r LayerReading) {
		m.mu.Lock()
		if was, ok := m.last[device]; ok && (r.VPN != nil || r.Routing != nil) {
			was.Hears(r)
			m.last[device], m.unwritten[device] = was, true
		}
		m.mu.Unlock()
		part(map[string]LayerReading{device: r})
	})
}

// readLayers has the server read those that join, and the others read here through it.
func (t *teamWindow) readLayers(ctx context.Context, round LayerRound, said func(string, LayerReading)) error {
	if !t.keeps(sharesOutage) {
		return t.a.readLayers(ctx, round, said)
	}
	theirs, ours := LayerRound{Ask: map[string][]string{}}, LayerRound{Ask: map[string][]string{}}
	for device, ask := range round.Ask {
		for _, layer := range ask {
			of := ours
			if slices.Contains(joining, layer) {
				of = theirs
			}
			of.Ask[device] = append(of.Ask[device], layer)
		}
	}
	// One that is asked both ways is told once, when it has answered to both.
	var mu sync.Mutex
	first := map[string]LayerReading{}
	both := func(device string, r LayerReading) {
		if len(theirs.Ask[device]) > 0 && len(ours.Ask[device]) > 0 {
			mu.Lock()
			other, there := first[device]
			if first[device] = r; !there {
				mu.Unlock()
				return
			}
			mu.Unlock()
			if r.Take(other.Said); other.VPN != nil {
				r.At = other.At // what its tunnels counted is compared with the time before
			}
			r.Wrong = cmp.Or(r.Wrong, other.Wrong)
		}
		said(device, r)
	}
	var failed error
	var wg sync.WaitGroup
	if len(theirs.Ask) > 0 {
		wg.Go(func() {
			failed = t.Call(ctx, parted(func(some map[string]LayerReading) {
				for device, r := range some {
					both(device, r)
				}
			}), "TeamLayers", []any{theirs})
		})
	}
	err := t.a.readLayers(ctx, ours, both)
	wg.Wait()
	return errors.Join(err, failed)
}
