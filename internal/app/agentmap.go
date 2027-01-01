package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/vpn"
)

// The network map as an agent is given it: what the window's draws, of the granted
// devices alone. The layers are those of the window (design/map-layers.md), read when
// they are asked for, but for what is plugged into the switches, which the port map
// says of one at a time.

// AgentLayers are what a map can be asked for beside its devices and their links.
var AgentLayers = []string{layers.Links, layers.Vlans, layers.Tree, layers.Routes, layers.VPN, layers.Served, agent.MapTraffic}

// agentTrafficOver is the time between the two readings a rate is worked out from.
// Many switches bring their counters up to date every few seconds only.
const agentTrafficOver = 10 * time.Second

// AgentMap is the map, and all that is known of it.
type AgentMap struct {
	*topology.Graph
	Read time.Time
	// Asked has the granted device a node is, for those that are one, and Addresses
	// every address a node is known at.
	Asked     map[string]AgentDevice
	Addresses map[string][]string
	// Unread is why a device did not answer, or not all it was asked.
	Unread map[string]string
	// Core are the switches and the routers.
	Core map[string]bool

	Networks []topology.Network
	Sites    []topology.Group
	Places   map[string]topology.Place

	VLANs    []topology.VLANUse
	Trees    []topology.Spanning
	Gateways []topology.Gateway
	Services []topology.Service
	// Rates is what goes through a link, by its place among the links, as the device
	// at its A end counts it, or at its B end when Reversed says so.
	Rates    map[int]traffic.Rate
	Reversed map[int]bool
	// Cables is what the person wrote of the cable a link is, by the same place, and labels
	// all they wrote of the granted devices' ports.
	Cables map[int]CableNote
	labels CableNotes

	// Weak is what something depends on, and Cuts what each cuts off.
	Weak []topology.WeakPoint
	Cuts *topology.Cuts
}

// agentMapRead is what the devices said, kept for the next question about them.
type agentMapRead struct {
	MapReading
	said  map[string]LayerReading
	rates map[string]map[int]traffic.Rate
	// of and asked are the devices read, and the layers asked of them; off the versions
	// that were switched off then.
	of, asked []string
	off       snmp.Versions
}

// maxAgentMap is how many devices one map reads.
const maxAgentMap = 2000

// Map is the map of the granted devices named, or of all of them, with the layers
// asked for.
func (r *AgentReader) Map(ctx context.Context, devices, ask []string, fresh bool) (*AgentMap, error) {
	all, err := r.Devices()
	if err != nil {
		return nil, err
	}
	if len(devices) > 0 {
		all = nil
		for _, name := range devices {
			d, err := r.Device(name)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(all, d) {
				all = append(all, d)
			}
		}
	}
	for _, layer := range ask {
		if !slices.Contains(AgentLayers, layer) {
			return nil, fmt.Errorf("there is no layer %q: they are %s", layer, strings.Join(AgentLayers, ", "))
		}
	}
	if len(all) == 0 {
		return nil, errors.New("the person has granted no target yet: it is done in SnmpLens, Settings > Agent")
	}
	if len(all) > maxAgentMap {
		return nil, fmt.Errorf("%d devices are more than one map reads: name at most %d", len(all), maxAgentMap)
	}
	ask = slices.Compact(slices.Sorted(slices.Values(ask)))
	read, at, err := r.mapRead(ctx, all, ask, fresh)
	if err != nil {
		return nil, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return nil, err
	}
	m := agentMap(read, all, read.of, ask, readTargetBook(d).places, (&Lifecycle{a: r.a}).OwnAddresses())
	m.Read = at
	notes, err := r.a.cableNotes()
	if err != nil {
		return nil, err
	}
	m.sayCables(notes)
	for id, d := range m.Asked {
		if m.Unread[id] != "" {
			if why := r.stoppedDevice(d.Address); why != nil {
				m.Unread[id] = why.Error()
			}
		}
	}
	return m, nil
}

// mapRead is what some devices say for a map, and when they said it.
func (r *AgentReader) mapRead(ctx context.Context, devices []AgentDevice, ask []string, fresh bool) (agentMapRead, time.Time, error) {
	if err := r.openSecrets(); err != nil {
		return agentMapRead{}, time.Time{}, err
	}
	addresses := make([]string, len(devices))
	for i, d := range devices {
		addresses[i] = d.Address
	}
	slices.Sort(addresses)
	off := r.a.versionsOff()
	reads := r.scans.reading(addresses, ask, off, fresh)
	key := fmt.Sprintf("map %q %q %q", reads, addresses, off.Names())
	return scanned(ctx, &r.scans, key, fresh, func(ctx context.Context) (agentMapRead, error) {
		read, err := r.readMap(ctx, addresses, reads)
		read.off = off
		return read, err
	})
}

// reading is what to read of some devices to answer for some layers: those, or those
// of a map just made of the same devices that has them all, which is drawn without the
// others.
func (all *agentScans) reading(devices, ask []string, off snmp.Versions, fresh bool) []string {
	all.mu.Lock()
	defer all.mu.Unlock()
	best := ask
	var newest time.Time
	for _, s := range all.byKey {
		if !s.over() || s.err != nil || s.spent() || fresh && time.Since(s.at) > scanFresh || s.at.Before(newest) {
			continue
		}
		if m, ok := s.made.(agentMapRead); ok && m.off == off && slices.Equal(m.of, devices) && !slices.ContainsFunc(ask, func(l string) bool { return !slices.Contains(m.asked, l) }) {
			best, newest = m.asked, s.at
		}
	}
	return best
}

// readMap asks the devices. No neighbour is followed: it was not granted.
func (r *AgentReader) readMap(ctx context.Context, addresses, ask []string) (agentMapRead, error) {
	l := &Lifecycle{a: r.a}
	out := agentMapRead{of: addresses, asked: ask}
	var err error
	if out.MapReading, err = l.ReadMap(ctx, MapRound{Devices: addresses, Links: true, Tables: true}, nil); err != nil {
		return out, err
	}
	var there, asked []string
	for _, s := range out.Seen {
		there = append(there, s.Address)
	}
	for _, layer := range ask {
		if layer != agent.MapTraffic {
			asked = append(asked, layer)
		}
	}
	if len(asked) > 0 && len(there) > 0 {
		round := LayerRound{Ask: map[string][]string{}}
		for _, a := range there {
			round.Ask[a] = asked
		}
		if out.said, err = l.ReadLayers(ctx, round, nil); err != nil {
			return out, err
		}
	}
	if slices.Contains(ask, agent.MapTraffic) {
		out.rates, err = l.ratesOf(ctx, out.Seen, agentTrafficOver)
	}
	return out, err
}

// ratesOf counts what goes through the ports the links of some devices are on.
func (l *Lifecycle) ratesOf(ctx context.Context, seen []topology.Sighting, over time.Duration) (map[string]map[int]traffic.Rate, error) {
	g, at := topology.Draw(seen)
	address := map[string]string{}
	for i, id := range at {
		address[id] = seen[i].Address
	}
	ports := map[string][]int{}
	for i := range g.Links {
		k := &g.Links[i]
		for _, end := range []struct {
			id    string
			index int
		}{{k.A, k.AIndex}, {k.B, k.BIndex}} {
			if a := address[end.id]; a != "" && end.index != 0 && !slices.Contains(ports[a], end.index) {
				ports[a] = append(ports[a], end.index)
			}
		}
	}
	if len(ports) == 0 {
		return nil, nil
	}
	before, err := l.ReadPorts(ctx, ports, nil)
	if err != nil {
		return nil, err
	}
	select {
	case <-time.After(over):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	now, err := l.ReadPorts(ctx, ports, before)
	out := map[string]map[int]traffic.Rate{}
	for a, reading := range now {
		out[a] = map[int]traffic.Rate{}
		for _, rate := range traffic.Between(before[a], reading) {
			if rate.In.Bits != nil || rate.Out.Bits != nil {
				out[a][rate.Index] = rate
			}
		}
	}
	return out, err
}

// Barred says that a device of the map was not asked, the version of SNMP it is queried in
// being switched off: that is no fault of its.
func (m *AgentMap) Barred(id string) bool { return snmp.DisabledVersion(m.Unread[id]) != "" }

// barredNamed is how many devices barredAmong names.
const barredNamed = 10

// barredAmong says which of some devices are not asked for that reason, "" when none is.
func barredAmong(devices []AgentDevice) string {
	var names []string
	count, versions := 0, []string{}
	for _, d := range devices {
		if !d.Barred {
			continue
		}
		if count++; count <= barredNamed {
			names = append(names, cmp.Or(d.Label, d.Address))
		}
		versions = append(versions, d.Version)
	}
	if count == 0 {
		return ""
	}
	if count > barredNamed {
		names = append(names, fmt.Sprintf("and %d more", count-barredNamed))
	}
	slices.Sort(versions)
	return fmt.Sprintf("SNMP version disabled by policy (%s): nothing was asked of %s", strings.Join(slices.Compact(versions), ", "), strings.Join(names, ", "))
}

// agentMap draws what was read, as the window's map is drawn.
func agentMap(read agentMapRead, devices []AgentDevice, addresses, ask []string, places map[string]TargetPlace, own []netip.Addr) *AgentMap {
	m := &AgentMap{Asked: map[string]AgentDevice{}, Addresses: map[string][]string{}, Unread: map[string]string{}}
	seen := slices.Clone(read.Seen)
	for _, a := range addresses {
		if !slices.ContainsFunc(seen, func(s topology.Sighting) bool { return s.Address == a }) {
			seen = append(seen, topology.Sighting{Address: a, Silent: read.Answers[a] != "" && snmp.DisabledVersion(read.Answers[a]) == ""})
		}
	}
	g, at := topology.Draw(seen)
	m.Graph = &g
	g.Warnings = append(g.Warnings, read.Warnings...)
	of := map[string]AgentDevice{}
	for _, d := range devices {
		of[d.Address] = d
	}
	if held := barredAmong(devices); held != "" {
		g.Warnings = append(g.Warnings, held)
	}
	written, sites := map[string]topology.Place{}, map[string]string{}
	for i, id := range at {
		s := &seen[i]
		if _, twice := m.Asked[id]; !twice {
			m.Asked[id] = of[s.Address]
		}
		m.Addresses[id] = append(append(m.Addresses[id], s.Address), s.Addresses...)
		if why := read.Answers[s.Address]; why != "" {
			m.Unread[id] = why
		} else if why := read.said[s.Address].Wrong; why != "" {
			m.Unread[id] = why
		}
		if p, ok := places[s.Address]; ok {
			written[id], sites[id] = p.OnMap(), cmp.Or(p.Site, p.Building)
		}
	}

	on := func(layer string) bool { return slices.Contains(ask, layer) }
	if on(layers.Links) {
		topology.AddCables(&g, saidBy(read, seen, at, func(s *layers.Said) *layers.Ports { return s.Ports }))
	}
	if on(layers.Vlans) {
		said := saidBy(read, seen, at, func(s *layers.Said) *layers.VLANs { return s.VLANs })
		topology.AddVLANs(&g, said)
		m.VLANs = topology.VLANsOf(&g, said)
	}
	if on(layers.Tree) {
		said := saidBy(read, seen, at, func(s *layers.Said) *layers.SpanningTree { return s.Tree })
		topology.AddTree(&g, said)
		m.Trees = topology.TreesOf(&g, said)
	}
	if on(layers.VPN) {
		topology.AddTunnels(&g, saidBy(read, seen, at, func(s *layers.Said) *vpn.Summary { return s.VPN }), m.Addresses, true)
	}
	if on(layers.Routes) {
		said := saidBy(read, seen, at, func(s *layers.Said) *layers.Routing { return s.Routing })
		topology.AddSessions(&g, said, m.Addresses, true)
		m.Gateways = topology.GatewaysOf(&g, said)
	}
	if on(layers.Served) {
		m.Services = topology.AddServices(&g, saidBy(read, seen, at, func(s *layers.Said) *layers.Services { return s.Services }), m.Addresses, own, true)
	}
	m.Rates, m.Reversed = map[int]traffic.Rate{}, map[int]bool{}
	for i := range g.Links {
		l := &g.Links[i]
		if !l.Wired() {
			continue
		}
		if r, ok := read.rates[m.Asked[l.A].Address][l.AIndex]; ok && l.AIndex != 0 {
			m.Rates[i] = r
		} else if r, ok := read.rates[m.Asked[l.B].Address][l.BIndex]; ok && l.BIndex != 0 {
			m.Rates[i], m.Reversed[i] = r, true
		}
	}

	m.Networks, _ = topology.Networks(g, seen, at)
	m.Sites, _ = topology.Sites(&g, sites)
	_, _, m.Places = topology.Places(&g, written, topology.ByRack)
	m.Core = topology.Core(&g)
	m.Weak, m.Cuts = topology.WeakFrom(&g, seen, at, own)
	return m
}

// saidBy is what each device said of one layer, by its node.
func saidBy[T any](read agentMapRead, seen []topology.Sighting, at []string, of func(*layers.Said) *T) map[string]*T {
	out := map[string]*T{}
	for i, id := range at {
		said, ok := read.said[seen[i].Address]
		if t := of(&said.Said); ok && t != nil && out[id] == nil {
			out[id] = t
		}
	}
	return out
}

// Path is the way an address takes from a granted device, as the routing tables of
// the granted devices say, and the map it goes over, whose nodes its devices are. to
// is an address, or a device of the map. tunnels has the devices' VPNs followed too.
func (r *AgentReader) Path(ctx context.Context, from, to string, tunnels bool) (routes.Path, *AgentMap, error) {
	dev, err := r.Device(from)
	if err != nil {
		return routes.Path{}, nil, err
	}
	var ask []string
	if tunnels {
		ask = []string{layers.VPN}
	}
	m, err := r.Map(ctx, nil, ask, false)
	if err != nil {
		return routes.Path{}, nil, err
	}
	start := ""
	owners, links := routes.Owners{}, map[string][]string{}
	for i := range m.Nodes {
		id := m.Nodes[i].ID
		if m.Asked[id].Address == dev.Address || slices.Contains(m.Addresses[id], dev.Address) && start == "" {
			start = id
		}
		for _, a := range m.routed(id) {
			owners.Know(id, a)
		}
	}
	for _, l := range m.Links {
		if !l.Over {
			links[l.A], links[l.B] = append(links[l.A], l.B), append(links[l.B], l.A)
		}
	}
	goal, err := netip.ParseAddr(strings.TrimSpace(to))
	if err != nil {
		id, err := m.Node(to)
		if err != nil {
			return routes.Path{}, nil, err
		}
		known := m.routed(id)
		if len(known) == 0 {
			return routes.Path{}, nil, fmt.Errorf("no address of %q that is routed is known: give the address", to)
		}
		goal = known[0]
	}
	var takes routes.Tunnels
	if tunnels {
		takes = topology.TakenBy(m.Links, func(id string) string { return id })
	}
	l := &Lifecycle{a: r.a}
	path := routes.Follow(ctx, start, goal, func(ctx context.Context, id string, to netip.Addr) ([]routes.Route, bool, error) {
		at, granted := m.Asked[id]
		if !granted {
			return nil, false, routes.ErrUnasked
		}
		return l.RouteTo(ctx, at.Address, to)
	}, func(from string, a netip.Addr) []string { return routes.Nearest(links, from, owners.Of(a)) }, takes, func(routes.Path) {})
	return path, m, nil
}

// routed are the addresses of a node something is sent to over a network.
func (m *AgentMap) routed(id string) []netip.Addr {
	var out []netip.Addr
	for _, s := range m.Addresses[id] {
		host, _ := netaddr.SplitTarget(s, 0)
		if a, err := netip.ParseAddr(host); err == nil && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !slices.Contains(out, a.Unmap()) {
			out = append(out, a.Unmap())
		}
	}
	return out
}

// Node is the node a device is, by its address, its label or its name.
func (m *AgentMap) Node(name string) (string, error) {
	name = strings.TrimSpace(name)
	var found []string
	for i := range m.Nodes {
		n := &m.Nodes[i]
		at := m.Asked[n.ID]
		if name != "" && (n.Address == name || slices.Contains(m.Addresses[n.ID], name)) {
			return n.ID, nil
		}
		if name != "" && (strings.EqualFold(n.Name, name) || strings.EqualFold(at.Label, name)) {
			found = append(found, n.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no device of the map is called %q", name)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d devices of the map are called %q: name one by its address", len(found), name)
}
