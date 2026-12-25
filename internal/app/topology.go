package app

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/topology"

	"github.com/gosnmp/gosnmp"
)

// The network map: the devices chosen, what each says of its neighbours, and —
// when asked — the neighbours' neighbours, reached at the management address
// LLDP or CDP gives. pkg/topology draws; this walks.
//
// Following neighbours reaches devices nobody listed, with identifiers nobody
// chose for them: a device listed as a target is asked with its own, any other
// with the defaults. Bounded in depth and in count, a few at a time, and
// cancellable, because a campus answers with more than anyone meant to walk.

// TopologyRequest names the devices to start from and how far to go.
type TopologyRequest struct {
	Seeds []snmp.SnmpRequest `json:"seeds"`
	// Template is the default identifiers, for a device found by following a
	// neighbour that is not among the targets. Its own targets are ignored.
	Template snmp.SnmpRequest `json:"template"`
	// Known are the targets' own requests, by address, for a neighbour that is one.
	Known []snmp.SnmpRequest `json:"known"`
	// Depth is how many hops past the seeds to follow: 0 walks the seeds alone.
	Depth int `json:"depth"`
}

// TopologyProgress is the "topology:progress" event.
type TopologyProgress struct {
	Walked  int `json:"walked"`
	Pending int `json:"pending"`
	// Tables is the reading of the switches' tables, once every device is
	// walked.
	Tables bool `json:"tables,omitempty"`
}

const (
	maxTopologyDepth   = 3
	maxTopologyDevices = 64
	topologyParallel   = 4
)

// reach is how far a map goes from the devices it starts with, and how many
// it asks at once.
type reach struct {
	hops, devices, parallel int
	// near keeps to the addresses of one's own networks: private, or on a
	// network a device already walked is on. A neighbour may be a provider's,
	// and the default identifiers are not to be sent there.
	near bool
	// known keeps to the devices there is a request for.
	known bool
	// except are neighbours not to be asked.
	except []string
}

type topologyState struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// TopologyScan draws the map.
func (a *App) TopologyScan(req TopologyRequest) (topology.Graph, error) {
	if a.snmpClient == nil {
		return topology.Graph{}, errors.New("SNMP is not ready")
	}
	if len(req.Seeds) == 0 {
		return topology.Graph{}, errors.New("choose at least one device")
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	a.topologies.mu.Lock()
	if a.topologies.cancel != nil {
		a.topologies.mu.Unlock()
		cancel()
		return topology.Graph{}, errors.New("a map is already being drawn")
	}
	a.topologies.cancel = cancel
	a.topologies.mu.Unlock()
	defer func() {
		cancel()
		a.topologies.mu.Lock()
		a.topologies.cancel = nil
		a.topologies.mu.Unlock()
	}()
	return a.topologyOf(ctx, req)
}

func (a *App) topologyOf(ctx context.Context, req TopologyRequest) (topology.Graph, error) {
	progress := func(p TopologyProgress) {
		a.emit("topology:progress", p)
	}
	return crawlTopology(ctx, req, a.walkNeighbours(ctx), progress)
}

// walkNeighbours walks who a device is and whom it hears.
func (a *App) walkNeighbours(ctx context.Context) func(snmp.SnmpRequest) (portmap.Walk, error) {
	return func(r snmp.SnmpRequest) (portmap.Walk, error) { return a.walkOf(ctx, r, topology.Roots) }
}

func (a *App) walkOf(ctx context.Context, r snmp.SnmpRequest, roots []string) (portmap.Walk, error) {
	var w portmap.Walk
	err := a.snmpClient.Record(ctx, r, roots, func(p gosnmp.SnmpPDU) error {
		w = append(w, p)
		return nil
	})
	return w, err
}

// walkSome is walkOf with no more than most rows under each root: the connections
// of a busy server are thousands, and are read for who is at their end.
func (a *App) walkSome(ctx context.Context, r snmp.SnmpRequest, roots []string, most int) (portmap.Walk, error) {
	var w portmap.Walk
	root, read := "", 0
	err := a.snmpClient.Record(ctx, r, roots, func(p gosnmp.SnmpPDU) error {
		if !strings.HasPrefix(strings.TrimPrefix(p.Name, "."), root+".") || root == "" {
			i := slices.IndexFunc(roots, func(o string) bool { return strings.HasPrefix(strings.TrimPrefix(p.Name, "."), o+".") })
			if i < 0 {
				return nil
			}
			root, read = roots[i], 0
		}
		w = append(w, p)
		if read++; read >= most {
			return snmp.ErrNextRoot
		}
		return nil
	})
	return w, err
}

// TopologyCancel stops the map being drawn, if there is one.
func (a *App) TopologyCancel() {
	a.topologies.mu.Lock()
	defer a.topologies.mu.Unlock()
	if a.topologies.cancel != nil {
		a.topologies.cancel()
	}
}

// crawlTopology draws what crawl finds, within what one map of the classic
// window or of an agent reads.
func crawlTopology(ctx context.Context, req TopologyRequest, walk func(snmp.SnmpRequest) (portmap.Walk, error),
	progress func(TopologyProgress)) (topology.Graph, error) {
	seen, _, warnings, err := crawl(ctx, req, reach{hops: min(max(req.Depth, 0), maxTopologyDepth), devices: maxTopologyDevices, parallel: topologyParallel}, looking(walk), progress)
	if err != nil {
		return topology.Graph{}, err
	}
	g, _ := topology.Draw(seen)
	g.Warnings = append(g.Warnings, warnings...)
	return g, nil
}

// looked is what a device that was walked says: what it is, and where its
// neighbours are.
type looked struct {
	topology.Sighting
	next []string
}

func looking(walk func(snmp.SnmpRequest) (portmap.Walk, error)) func(snmp.SnmpRequest) (looked, error) {
	return func(r snmp.SnmpRequest) (looked, error) {
		w, err := walk(r)
		if err != nil {
			return looked{}, err
		}
		return looked{topology.See(topology.Device{Address: r.Targets[0], Walk: w}), topology.NextHops(w)}, nil
	}
}

// crawl looks at the seeds, then at the neighbours they name, hop by hop, and says
// what each device that answered said, and why the others did not.
func crawl(ctx context.Context, req TopologyRequest, to reach, look func(snmp.SnmpRequest) (looked, error),
	progress func(TopologyProgress)) (seen []topology.Sighting, unanswered map[string]string, warnings []string, err error) {
	unanswered = map[string]string{}
	known := map[string]snmp.SnmpRequest{}
	// A neighbour is given by its address alone, and a target may be written
	// with a port or as [::1]: where one target is at an address, it is that one.
	at := map[string][]string{}
	for _, r := range slices.Concat(req.Known, req.Seeds) {
		if len(r.Targets) == 1 {
			target := r.Targets[0]
			if _, ok := known[target]; !ok {
				known[target] = r
			}
			if host, _ := netaddr.SplitTarget(target, 0); !slices.Contains(at[host], target) {
				at[host] = append(at[host], target)
			}
		}
	}
	targetAt := func(address string) string {
		if _, ok := known[address]; !ok && len(at[address]) == 1 {
			return at[address][0]
		}
		return address
	}

	visited := map[string]bool{}
	left := to.devices
	var level []snmp.SnmpRequest
	for _, s := range req.Seeds {
		if len(s.Targets) == 1 && !visited[s.Targets[0]] {
			visited[s.Targets[0]] = true
			level = append(level, s)
			left--
		}
	}
	for _, address := range to.except {
		visited[address] = true
	}

	walked := 0
	for hop := 0; hop <= to.hops && len(level) > 0; hop++ {
		results := make([]looked, len(level))
		errs := make([]error, len(level))
		sem := make(chan struct{}, to.parallel)
		var wg sync.WaitGroup
		for i, r := range level {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				results[i], errs[i] = look(r)
			}()
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}

		var next []snmp.SnmpRequest
		for i, r := range level {
			walked++
			address := r.Targets[0]
			if errs[i] != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", address, errs[i]))
				unanswered[address] = errs[i].Error()
				continue
			}
			seen = append(seen, results[i].Sighting)
			if hop == to.hops {
				continue
			}
			for _, hopAddress := range results[i].next {
				hopAddress = targetAt(hopAddress)
				if visited[hopAddress] {
					continue
				}
				nr, ok := known[hopAddress]
				if !ok && (to.known || to.near && !isPrivate(hopAddress) && !topology.OnNetworkOf(seen, hopAddress)) {
					continue
				}
				if left <= 0 {
					warnings = append(warnings, fmt.Sprintf("the map stops at %d devices", to.devices))
					break
				}
				visited[hopAddress] = true
				left--
				if !ok {
					nr = req.Template
					nr.Targets = []string{hopAddress}
				}
				next = append(next, nr)
			}
		}
		progress(TopologyProgress{Walked: walked, Pending: len(next)})
		level = next
	}

	return seen, unanswered, dedupe(warnings), nil
}

// isPrivate says whether an address is nobody's on the Internet, this
// computer's own included, where simulated devices are.
func isPrivate(address string) bool {
	host, _ := netaddr.SplitTarget(address, 0)
	a, err := netip.ParseAddr(host)
	return err == nil && (a.IsPrivate() || a.IsLoopback())
}

func dedupe(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
