package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/topology"
)

// Where things are plugged in, for the agent: the port map of a granted switch
// and the map of the granted devices, made by the scans the Network tab runs.
//
// Two differences with the window. No neighbour is followed: what a granted
// device names is on the map, and is not asked anything, since it was not
// granted. And a scan outlives the question that started it: a Cisco switch is
// read VLAN by VLAN, which on a large one is longer than an agent's program
// waits for an answer, so the scan goes on and the same question asked again
// finds it done.

const (
	// scanLongest ends a scan nobody will see the end of.
	scanLongest = 5 * time.Minute
	// scanKept is how long a map answers for: the next page, and the next
	// question about the same switch.
	scanKept = 2 * time.Minute
	// scanFresh is how old a map may be for a question that wants a new one:
	// asked again because the scan was not over, it is that scan's it gets.
	scanFresh = 20 * time.Second
	// scanGateways bounds the ARP caches read when none is named.
	scanGateways = 8
)

// ErrStillScanning is a map that is not finished yet.
var ErrStillScanning = errors.New("SnmpLens is still reading these devices, which can take a few minutes: ask the same question again in a moment")

// agentScans are the maps being made and those just made.
type agentScans struct {
	mu    sync.Mutex
	byKey map[string]*agentScan
	// one holds the scan under way: a map asks a device for its largest
	// tables, and two at once is a load nobody asked for.
	one sync.Mutex
}

type agentScan struct {
	done chan struct{}
	at   time.Time
	made any
	err  error
}

func (s *agentScan) over() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// scanned is the map key names: the one just made, the one being made, or a
// new one. It waits as long as ctx does.
func scanned[T any](ctx context.Context, all *agentScans, key string, fresh bool, scan func(context.Context) (T, error)) (T, time.Time, error) {
	var none T
	all.mu.Lock()
	if all.byKey == nil {
		all.byKey = map[string]*agentScan{}
	}
	for k, s := range all.byKey {
		if s.over() && time.Since(s.at) > scanKept {
			delete(all.byKey, k)
		}
	}
	s := all.byKey[key]
	if s != nil && s.over() && (s.err != nil || fresh && time.Since(s.at) > scanFresh) {
		s = nil
	}
	if s == nil {
		s = &agentScan{done: make(chan struct{})}
		all.byKey[key] = s
		go func() {
			defer close(s.done)
			defer func() {
				if p := recover(); p != nil {
					log.Printf("agent: a map: panic: %v\n%s", p, debug.Stack())
					s.err = errors.New("SnmpLens failed on this map")
				}
				s.at = time.Now()
			}()
			all.one.Lock()
			defer all.one.Unlock()
			long, cancel := context.WithTimeout(context.Background(), scanLongest)
			defer cancel()
			made, err := scan(long)
			if errors.Is(err, context.DeadlineExceeded) {
				err = fmt.Errorf("the devices had not answered in full after %s", scanLongest)
			}
			s.made, s.err = made, err
		}()
	}
	all.mu.Unlock()
	select {
	case <-s.done:
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return none, time.Time{}, ErrStillScanning
		}
		return none, time.Time{}, ctx.Err()
	}
	if s.err != nil {
		return none, time.Time{}, s.err
	}
	return s.made.(T), s.at, nil
}

// identified is what a granted device is asked with, its credentials opened.
// The scans read a device without holding it, or every other question about it
// would wait minutes.
func (r *AgentReader) identified(name string) (snmp.SnmpRequest, error) {
	dev, err := r.Device(name)
	if err != nil {
		return snmp.SnmpRequest{}, err
	}
	if err := r.openSecrets(); err != nil {
		return snmp.SnmpRequest{}, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return snmp.SnmpRequest{}, err
	}
	return r.a.snmpRequest(targetIdentity(d, dev.Address), []string{dev.Address})
}

// PortMap is what is plugged into each port of a granted switch, and when it
// was read. The IP addresses come from the ARP caches of routers, granted
// devices too: those named, or the first of the others.
func (r *AgentReader) PortMap(ctx context.Context, sw string, routers []string, names, fresh bool) (portmap.Map, time.Time, error) {
	var none portmap.Map
	at, err := r.Device(sw)
	if err != nil {
		return none, time.Time{}, err
	}
	var asked []string
	if len(routers) == 0 {
		all, err := r.Devices()
		if err != nil {
			return none, time.Time{}, err
		}
		for _, d := range all {
			if d.Address != at.Address && len(asked) < scanGateways {
				asked = append(asked, d.Address)
			}
		}
	}
	for _, name := range routers {
		d, err := r.Device(name)
		if err != nil {
			return none, time.Time{}, err
		}
		if d.Address != at.Address && !slices.Contains(asked, d.Address) {
			asked = append(asked, d.Address)
		}
	}
	req := PortMapRequest{ResolveNames: names}
	if req.Switch, err = r.identified(at.Address); err != nil {
		return none, time.Time{}, err
	}
	for _, a := range asked {
		g, err := r.identified(a)
		if err != nil {
			return none, time.Time{}, err
		}
		req.Gateways = append(req.Gateways, g)
	}
	key := fmt.Sprintf("ports %q %q %v", at.Address, asked, names)
	m, when, err := scanned(ctx, &r.scans, key, fresh, func(ctx context.Context) (portmap.Map, error) {
		m, err := r.a.scanPorts(ctx, req)
		if err != nil {
			if why := r.stoppedDevice(at.Address); why != nil {
				err = why
			}
		}
		return m, err
	})
	return m, when, err
}

// Topology is the map of the granted devices named, or of all of them.
func (r *AgentReader) Topology(ctx context.Context, devices []string, fresh bool) (topology.Graph, time.Time, error) {
	var none topology.Graph
	all, err := r.Devices()
	if err != nil {
		return none, time.Time{}, err
	}
	if len(devices) > 0 {
		all = nil
		for _, name := range devices {
			d, err := r.Device(name)
			if err != nil {
				return none, time.Time{}, err
			}
			if !slices.Contains(all, d) {
				all = append(all, d)
			}
		}
	}
	if len(all) == 0 {
		return none, time.Time{}, errors.New("the person has granted no target yet: it is done in SnmpLens, Settings > Agent")
	}
	if len(all) > maxTopologyDevices {
		return none, time.Time{}, fmt.Errorf("%d devices are more than one map reads: name at most %d", len(all), maxTopologyDevices)
	}
	req := TopologyRequest{}
	var addresses []string
	for _, d := range all {
		s, err := r.identified(d.Address)
		if err != nil {
			return none, time.Time{}, err
		}
		req.Seeds = append(req.Seeds, s)
		addresses = append(addresses, d.Address)
	}
	slices.Sort(addresses)
	return scanned(ctx, &r.scans, "map "+strings.Join(addresses, " "), fresh, func(ctx context.Context) (topology.Graph, error) {
		return r.a.topologyOf(ctx, req)
	})
}
