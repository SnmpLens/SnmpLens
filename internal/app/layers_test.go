package app

import (
	"context"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/oui"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/topology"
)

// campus is a simulated network that runs, and its map: the devices of the
// models asked for, each with its node.
type campus struct {
	life    *Lifecycle
	graph   topology.Graph
	devices []string
	// node is where a device is on the map, and name what a node is called.
	node, name map[string]string
	// seen is what each device said of itself, and at its node.
	seen []topology.Sighting
	at   []string
}

func newCampus(t *testing.T, spec SimulatedNetworkSpec, models ...string) campus {
	t.Helper()
	simtest.OwnAddress(t, 40)
	l := newLiveApp(t)
	c := campus{life: &Lifecycle{a: l.App}, node: map[string]string{}, name: map[string]string{}}
	spec.Name, spec.Targets = "Campus", true
	if made, err := c.life.CreateSimulatedNetwork(context.Background(), spec, nil); err != nil || made.Started != made.Devices {
		t.Fatalf("%+v, %v", made, err)
	}
	alwaysThere(t, l.App)
	for _, d := range l.ListSimulatedDevices() {
		if slices.Contains(models, d.Model) {
			c.devices = append(c.devices, SimulatedTargetOf(d))
		}
	}
	r, err := c.life.ReadMap(context.Background(), MapRound{Devices: c.devices, Links: true}, nil)
	if err != nil || len(r.Seen) != len(c.devices) {
		maps.DeleteFunc(r.Answers, func(_, why string) bool { return why == "" })
		t.Fatalf("%d of %d devices: %v, %v, %v", len(r.Seen), len(c.devices), r.Answers, r.Warnings, err)
	}
	g, at := topology.Draw(r.Seen)
	c.graph, c.seen, c.at = g, r.Seen, at
	for i, s := range r.Seen {
		c.node[s.Address] = at[i]
	}
	for _, n := range g.Nodes {
		c.name[n.ID] = n.Name
	}
	return c
}

// alwaysThere ends the outages of the simulated devices: a test asks them once,
// whatever the time it runs at.
func alwaysThere(t *testing.T, a *App) {
	t.Helper()
	for _, d := range a.ListSimulatedDevices() {
		if f := d.Faults; f.OutageSec > 0 {
			f.OutageSec, f.OutageEverySec = 0, 0
			if err := a.SimulatorSetFaults(d.ID, f); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// read asks the devices for a layer, and gives what each node said.
func (c campus) read(t *testing.T, layer string) map[string]layers.Said {
	t.Helper()
	got, err := c.life.ReadLayers(context.Background(), askLayers(layer, c.devices...), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]layers.Said{}
	for device, r := range got {
		if r.Wrong != "" || !r.Has(layer) {
			t.Errorf("%s: %+v", device, r)
		}
		out[c.node[device]] = r.Said
	}
	return out
}

var switches = []string{"cisco-catalyst-9300", "cisco-catalyst-24", "aruba-2930f-24"}

// The cables of a network by what the ports at their ends say of them, over the
// wire: fibre between the switches that have modules, copper to the others, two
// that work as one, and what is wrong with three of them.
func TestTheCablesOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 60, Sites: 1, Outages: true}, append([]string{"linux-server", "windows-server"}, switches...)...)
	said := map[string]*layers.Ports{}
	for id, s := range c.read(t, layers.Links) {
		said[id] = s.Ports
	}
	topology.AddCables(&c.graph, said)
	bundled, wrong := 0, map[topology.Faults]int{}
	media := map[layers.Medium]int{}
	for _, l := range c.graph.Links {
		b := l.Cable
		if b == nil {
			t.Errorf("nothing is said of %s %s to %s %s", c.name[l.A], l.APort, c.name[l.B], l.BPort)
			continue
		}
		media[b.Medium]++
		wrong[b.Faults]++
		if b.Bundle != nil {
			bundled++
			if n := *b.Bundle; n.Ports != 2 || n.Up != 2 || n.Mbps != 20_000 || n.OneSided || min(n.AtA, n.AtB) != "Po1" || max(n.AtA, n.AtB) != "Trk1" {
				t.Errorf("the aggregate %+v", n)
			}
			if b.Medium != layers.Fibre || b.Mbps != 10_000 || b.AtA.Module == "" || b.AtB.Module == "" {
				t.Errorf("a cable of the aggregate: %+v, %+v, %+v", b, b.AtA, b.AtB)
			}
		}
		if b.Faults&topology.Slow != 0 && b.Mbps != 100 {
			t.Errorf("slow at %d Mbit/s", b.Mbps)
		}
	}
	if bundled != 2 || media[layers.Fibre] < 3 || media[layers.Copper] == 0 || media[""] != 0 {
		t.Errorf("%d cables of an aggregate, media %v", bundled, media)
	}
	if wrong[topology.DuplexDiffers] != 1 || wrong[topology.Slow] != 1 || wrong[0] != len(c.graph.Links)-2 {
		t.Errorf("what is wrong: %v of %d", wrong, len(c.graph.Links))
	}
}

// The VLANs of a network over the wire, a Cisco's told by its own tables and an
// Aruba's by Q-BRIDGE-MIB: every trunk carries them all but the one a switch does
// not let through, and each access port the one it is in.
func TestTheVLANsOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 60, Sites: 1, Outages: true}, append([]string{"linux-server", "windows-server"}, switches...)...)
	said := map[string]*layers.VLANs{}
	for id, s := range c.read(t, layers.Vlans) {
		said[id] = s.VLANs
	}
	topology.AddVLANs(&c.graph, said)
	between := map[string]bool{}
	for id, s := range said {
		between[id] = len(s.List) > 1
	}
	trunks, cut := 0, 0
	for _, l := range c.graph.Links {
		v := l.VLANs
		switch {
		case v == nil:
			t.Errorf("nothing is said of %s %s to %s %s", c.name[l.A], l.APort, c.name[l.B], l.BPort)
		case between[l.A] && between[l.B]:
			if trunks++; !v.Trunk || v.AtA == nil || v.AtB == nil || v.NativeDiffers || len(v.IDs) < 3-len(v.Cut) {
				t.Errorf("%s %s to %s %s: %+v, %+v, %+v", c.name[l.A], l.APort, c.name[l.B], l.BPort, v, v.AtA, v.AtB)
			}
			if len(v.Cut) > 0 {
				cut++
			}
		case v.Trunk != (len(v.IDs) > 1) || len(v.IDs) == 0:
			t.Errorf("%s %s to %s %s: %+v", c.name[l.A], l.APort, c.name[l.B], l.BPort, v)
		}
	}
	if trunks < 5 || cut != 1 {
		t.Errorf("%d trunks, %d of them stopping a VLAN", trunks, cut)
	}
	use := topology.VLANsOf(&c.graph, said)
	if len(use) < 5 || !slices.ContainsFunc(use, func(u topology.VLANUse) bool { return u.Cut == 1 }) {
		t.Errorf("%+v", use)
	}
}

// The spanning tree of a network over the wire: its root is the core, which was
// given a priority for it, and the ring has one of its links closed.
func TestTheSpanningTreeOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 60, Sites: 1}, append([]string{"linux-server"}, switches...)...)
	said := map[string]*layers.SpanningTree{}
	for id, s := range c.read(t, layers.Tree) {
		said[id] = s.Tree
	}
	topology.AddTree(&c.graph, said)
	trees := topology.TreesOf(&c.graph, said)
	if len(trees) != 1 || !strings.HasSuffix(c.name[trees[0].At], "core") || !trees[0].Chosen || len(trees[0].Nodes) < 4 || len(trees[0].Closed) != 1 {
		t.Fatalf("%+v", trees)
	}
	shut := c.graph.Links[trees[0].Closed[0]]
	if !shut.Branch.Closed() || shut.A == trees[0].At && shut.Branch.ClosedAtA || shut.B == trees[0].At && shut.Branch.ClosedAtB {
		t.Errorf("closed: %+v, %+v", shut, shut.Branch)
	}
	up := map[string]bool{}
	for _, l := range c.graph.Links {
		if b := l.Branch; b != nil && b.ToRoot != "" {
			up[b.ToRoot] = true
		}
	}
	if len(up) != len(trees[0].Nodes)-1 {
		t.Errorf("%d switches of %d reach the root", len(up), len(trees[0].Nodes)-1)
	}
}

// The routers of a network by who they speak to, over the wire: each site's with
// its core, the sites with each other, the providers they have, one that is stuck,
// and the address two of them share.
func TestTheRoutingOfASimulatedNetwork(t *testing.T) {
	// Enough devices for a site to have two routers, however they are shared out.
	c := newCampus(t, SimulatedNetworkSpec{Devices: 220, Sites: 4, Outages: true}, "cisco-catalyst-9300", "cisco-isr-4331", "fortigate-60f", "aruba-2930f-24")
	said, own := map[string]*layers.Routing{}, map[string][]string{}
	for id, s := range c.read(t, layers.Routes) {
		said[id] = s.Routing
		if router := !strings.Contains(c.name[id], "-sw-"); router == s.Nothing(layers.Routes) {
			t.Errorf("%s: %+v", c.name[id], s.Routing)
		}
	}
	for i := range c.seen {
		own[c.at[i]] = c.seen[i].Addresses
	}
	topology.AddSessions(&c.graph, said, own, true)
	is, areas := map[string]map[layers.Standing]int{}, map[string]int{}
	for _, l := range c.graph.Links {
		e := l.Session
		if e == nil {
			continue
		}
		if is[e.Protocol] == nil {
			is[e.Protocol] = map[layers.Standing]int{}
		}
		is[e.Protocol][e.Is]++
		if e.Protocol == layers.OSPF && (!l.Both || !l.Over || e.Disagree) {
			t.Errorf("%s to %s: %+v, %+v", c.name[l.A], c.name[l.B], l, e)
		}
		for _, s := range e.AtA {
			areas[s.Area]++
		}
	}
	peers := 0
	for _, n := range c.graph.Nodes {
		if n.Kind == topology.KindPeer {
			if peers++; n.Name != "AS 64500" {
				t.Errorf("a provider: %+v", n)
			}
		}
	}
	if up := is[layers.OSPF][layers.SessionUp]; up < 6 || is[layers.OSPF][layers.SessionForming] == 0 || peers < 4 || peers != is[layers.BGP][layers.SessionUp] || areas["0.0.0.0"] < up {
		t.Errorf("%v, %d providers, areas %v", is, peers, areas)
	}
	shared := topology.GatewaysOf(&c.graph, said)
	if len(shared) == 0 {
		t.Fatal("no address is shared")
	}
	for _, w := range shared {
		if len(w.Members) != 2 || w.Active() != 1 || w.Alone() || c.name[w.Members[1].Node] != c.name[w.Members[0].Node]+"-2" {
			t.Errorf("%+v", w)
		}
	}
}

// Every switch of the network asks its two servers, which say who is connected to
// them: but for the one nobody told that the time server was replaced.
func TestTheServicesOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 160, Sites: 4, Outages: true}, "cisco-catalyst-9300", "cisco-catalyst-24", "cisco-isr-4331", "aruba-2930f-24",
		"linux-server", "windows-server", "synology-nas")
	said, own := map[string]*layers.Services{}, map[string][]string{}
	var adrift []string
	for id, s := range c.read(t, layers.Served) {
		if said[id] = s.Services; s.Services == nil || s.Nothing(layers.Served) {
			t.Fatalf("%s: %+v", c.name[id], s.Services)
		}
		if s.Services.Clock == layers.ClockAdrift {
			adrift = append(adrift, id)
		}
	}
	for i := range c.seen {
		own[c.at[i]] = c.seen[i].Addresses
	}
	// The one that listens for the traps, and the one that has the directory.
	gives := map[string]string{}
	for id, s := range said {
		for _, g := range s.Gives {
			switch g.Kind {
			case layers.Traps:
				gives[id] = "linux"
			case layers.Directory:
				gives[id] = "windows"
			}
		}
	}
	devices := len(c.graph.Nodes)
	is := map[string]topology.Service{}
	wrong := map[string][]string{}
	for _, v := range topology.AddServices(&c.graph, said, own, nil, true) {
		if _, ok := is[v.Kind]; !ok {
			is[v.Kind] = v
		}
		for i := range v.Clients {
			if v.Clients[i].Wrong() {
				wrong[v.Kind] = append(wrong[v.Kind], v.Clients[i].Node)
			}
		}
	}
	if len(adrift) != 1 || len(c.graph.Nodes) != devices+1 || c.graph.Nodes[devices].Kind != topology.KindServer {
		t.Fatalf("%d with a clock of its own, drawn: %+v", len(adrift), c.graph.Nodes[devices:])
	}
	for kind, server := range map[string]string{layers.Time: "linux", layers.Traps: "linux", layers.Zabbix: "linux", layers.Logs: "linux",
		layers.Names: "windows", layers.Radius: "windows", layers.Directory: "windows"} {
		v := is[kind]
		if on := gives[v.Node]; on != server || !v.Listens && kind != layers.Time || len(v.Clients) < 6 {
			t.Errorf("%s: %s (%s) for %d", kind, c.name[v.Node], on, len(v.Clients))
		}
		if want := kind == layers.Time || kind == layers.Logs; want != (len(wrong[kind]) == 1 && wrong[kind][0] == adrift[0]) || !want && len(wrong[kind]) > 0 {
			t.Errorf("%s: wrong for %v", kind, wrong[kind])
		}
	}
}

// What is plugged into the switches of a network, over the wire: each machine on
// one switch, none of them a device of the map, known by the address its router
// has for it, and the small switch somebody plugged into a port.
func TestTheMachinesOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 60, Sites: 2, Outages: true}, append([]string{"linux-server", "cisco-isr-4331"}, switches...)...)
	said := map[string]*layers.Machines{}
	owned := map[string]bool{}
	for id, s := range c.read(t, layers.Plugged) {
		said[id] = s.Machines
		for _, mac := range s.Machines.Own {
			owned[mac] = true
		}
	}
	is := map[string]string{}
	for _, n := range c.graph.Nodes {
		is[n.ID] = n.Kind
	}
	m := topology.MachinesOf(&c.graph, said)
	once, known, makers := map[string]bool{}, 0, 0
	for _, x := range m.All {
		if once[x.MAC] || owned[x.MAC] || is[x.Switch] != "switch" || x.VLAN == 0 || x.Port == "" {
			t.Errorf("%+v", x)
		}
		once[x.MAC] = true
		if len(x.Addresses) > 0 {
			known++
		}
		if oui.Maker(x.MAC) != "" {
			makers++
		}
		// The one on a telephone's other port is the telephone's.
		if k := is[x.Node]; x.Node != x.Switch && k != "phone" && k != "ap" && k != "" {
			t.Errorf("%s has %+v", c.name[x.Node], x)
		}
	}
	if len(m.All) < 20 || known < len(m.All)*3/4 || makers < len(m.All)/2 {
		t.Errorf("%d machines, %d with an address and %d with a maker", len(m.All), known, makers)
	}
	if len(m.Crowds) != 1 || m.Crowds[0].Count != 9 || !m.Crowds[0].Listed {
		t.Errorf("the ports with several: %+v", m.Crowds)
	}
	if len(m.Onwards) < 3 {
		t.Errorf("the ports between the switches: %v", m.Onwards)
	}
}

// A name is looked for, and one there is none of is said to be none.
func TestTheNamesOfMachines(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l := &Lifecycle{a: &App{}}
	if got := l.NameMachines(ctx, []netip.Addr{netip.MustParseAddr("192.0.2.1")}); len(got) != 0 {
		t.Errorf("given up: %v", got)
	}
	local := netip.MustParseAddr("127.0.0.1")
	if got := l.NameMachines(context.Background(), []netip.Addr{local}); len(got) != 1 {
		t.Errorf("%v", got)
	}
}
