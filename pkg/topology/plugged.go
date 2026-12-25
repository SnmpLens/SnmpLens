package topology

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
)

// What is plugged into the switches of a map and is no device of it: a computer,
// a printer, a camera, whether it answers SNMP or not. Every switch of a network
// has learnt every machine of it, on the port that leads there; the one it is
// plugged into is the one where it has the fewest beside it, on a port that leads
// to no other switch.

// Machine is one of them.
type Machine struct {
	MAC string
	// Node is what it is plugged into: Switch, the one that has learnt it on
	// Port, or what that port leads to when it says nothing of what is behind it,
	// an access point, a telephone, a server and its virtual machines.
	Node, Switch, Port string
	Index, VLAN        int
	// Addresses are those the routers know it by, and Others how many more are on
	// the port.
	Addresses []netip.Addr
	Others    int
}

// Crowd is a port with more behind it than a machine or two, and nothing that
// says what is at its end: a switch nobody manages, a server with many in it.
type Crowd struct {
	Switch, Port string
	Index, Count int
	// Listed says that Machines has them, and Lead is what the port leads to when
	// it is a device of the map that was not read, else Switch.
	Listed bool
	Lead   string
}

// Machines are those of a map.
type Machines struct {
	All    []Machine
	Crowds []Crowd
	// On is how many are on each node.
	On map[string]int
	// Onwards are the ports of each switch that lead to another one that was
	// read, by ifIndex: what is learnt there is that one's to say.
	Onwards map[string][]int
}

// maxAddresses is how many addresses are kept of a machine: a router that is no
// device of the map has one a network, and answers for others.
const maxAddresses = 8

// MachinesOf finds what is plugged in. said is what each node knows of what is
// around it.
func MachinesOf(g *Graph, said map[string]*layers.Machines) *Machines {
	out := &Machines{On: map[string]int{}, Onwards: map[string][]int{}}
	kinds, known := map[string]string{}, map[string]bool{}
	there := map[netip.Addr]bool{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		kinds[n.ID] = n.Kind
		if a := place(n.Address); a.IsValid() {
			there[a] = true
		}
	}
	addresses := map[string][]netip.Addr{}
	for i := range g.Nodes {
		s := said[g.Nodes[i].ID]
		if s == nil {
			continue
		}
		for _, mac := range s.Own {
			known[mac] = true
		}
		for a, mac := range s.Held {
			if known[mac] = known[mac] || there[a]; !slices.Contains(addresses[mac], a) {
				addresses[mac] = append(addresses[mac], a)
			}
		}
	}

	best := map[string]int{} // where each is, in out.All
	for i := range g.Nodes {
		sw := g.Nodes[i].ID
		s := said[sw]
		if s == nil {
			continue
		}
		for j := range s.Ports {
			p := &s.Ports[j]
			lead := leadOf(g.Links, sw, p)
			node := sw
			if lead != nil {
				if far := said[lead.node]; far != nil && len(far.Ports) > 0 {
					out.Onwards[sw] = append(out.Onwards[sw], p.Index)
					continue
				}
				// A device supposed to be on the port is one of those there.
				if k := kinds[lead.node]; !lead.supposed || k == "switch" || k == "router" || k == "ap" || k == "phone" {
					node = lead.node
				}
			}
			if p.Count > 0 {
				out.Crowds = append(out.Crowds, Crowd{Switch: sw, Port: p.Name, Index: p.Index, Count: p.Count, Lead: node})
			}
			// What was not read, and is alone on its port, is what is learnt there.
			itself := lead != nil && !lead.supposed && len(p.Learnt) == 1 && kinds[lead.node] != "switch" && said[lead.node] == nil
			for _, t := range p.Learnt {
				if itself || known[t.MAC] || common(t.MAC) || lead != nil && lead.is(t.MAC) {
					continue
				}
				m := Machine{MAC: t.MAC, Node: node, Switch: sw, Port: p.Name, Index: p.Index, VLAN: t.VLAN, Others: len(p.Learnt) - 1}
				if at, seen := best[t.MAC]; !seen {
					best[t.MAC] = len(out.All)
					out.All = append(out.All, m)
				} else if m.Others < out.All[at].Others {
					out.All[at] = m
				}
			}
		}
	}
	crowds := map[[2]string]*Crowd{}
	for i := range out.All {
		m := &out.All[i]
		m.Addresses = addresses[m.MAC]
		slices.SortFunc(m.Addresses, func(a, b netip.Addr) int { return a.Compare(b) })
		m.Addresses = m.Addresses[:min(len(m.Addresses), maxAddresses)]
		out.On[m.Node]++
		if m.Node != m.Switch {
			continue
		}
		key := [2]string{m.Switch, m.Port}
		if crowds[key] == nil {
			crowds[key] = &Crowd{Switch: m.Switch, Port: m.Port, Index: m.Index, Listed: true, Lead: m.Switch}
		}
		crowds[key].Count++
	}
	for _, c := range crowds {
		if c.Count >= portmap.ManyStations {
			out.Crowds = append(out.Crowds, *c)
		}
	}
	slices.SortFunc(out.Crowds, func(a, b Crowd) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Switch, b.Switch), cmp.Compare(a.Index, b.Index))
	})
	slices.SortFunc(out.All, func(a, b Machine) int {
		return cmp.Or(cmp.Compare(a.Node, b.Node), cmp.Compare(a.Switch, b.Switch), cmp.Compare(a.Index, b.Index), cmp.Compare(a.MAC, b.MAC))
	})
	return out
}

// lead is what is at the other end of a port.
type lead struct {
	node, port string
	supposed   bool
}

// leadOf finds it by the links of the map, of the port or of one of those that work
// as one in it.
func leadOf(links []Link, sw string, p *layers.MachinePort) *lead {
	is := func(index int, name string) bool {
		if index != 0 && p.Index != 0 {
			return index == p.Index || slices.Contains(p.Members, index)
		}
		return samePort(name, p.Name) || slices.ContainsFunc(p.As, func(m string) bool { return samePort(name, m) })
	}
	var out *lead
	for i := range links {
		l := &links[i]
		if !l.Wired() {
			continue
		}
		var here lead
		switch {
		case l.A == sw && is(l.AIndex, l.APort):
			here = lead{l.B, l.BPort, l.Supposed}
		case l.B == sw && is(l.BIndex, l.BPort):
			here = lead{l.A, l.APort, l.Supposed}
		default:
			continue
		}
		if out == nil || out.supposed && !here.supposed {
			out = &here
		}
	}
	return out
}

// is says that an address is the neighbour's own: the one it gives of itself or
// of its port, or one beside it, a device's being given in a row.
func (l *lead) is(mac string) bool {
	near := func(own string) bool {
		own = strings.ToLower(own)
		return len(own) == len(mac) && own[:len(own)-2] == mac[:len(mac)-2]
	}
	return near(strings.TrimPrefix(l.node, heardPrefix)) || near(l.port)
}

// common says that an address is of no card: the one several routers have in
// common for a gateway (VRRP, HSRP, GLBP).
func common(mac string) bool {
	return slices.ContainsFunc([]string{"00:00:5e:00:01:", "00:00:5e:00:02:", "00:00:0c:07:ac:", "00:00:0c:9f:f", "00:07:b4:00:"},
		func(p string) bool { return strings.HasPrefix(mac, p) })
}
