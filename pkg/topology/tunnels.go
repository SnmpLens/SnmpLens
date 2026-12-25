package topology

import (
	"cmp"
	"net/netip"
	"slices"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/vpn"
)

// The VPNs of a map: each device's tunnels, joined to the device at their other
// end. A device names that end by an address, which may be no device's that is
// asked, or that of a router the device is behind.

// The kinds of what is drawn at the other end of a tunnel when it is no device
// of the map: a gateway, the people connected to a device, and the gateways of
// one that has too many to draw.
const (
	KindGateway  = "gateway"
	KindClients  = "clients"
	KindGateways = "gateways"
)

// ProtocolVPN is a tunnel's link: what tells it from a cable's.
const ProtocolVPN = "vpn"

// manyGateways is how many other ends no device is are drawn one by one.
const manyGateways = 24

// Tunnel is what the two ends of a link that is no cable say of it.
type Tunnel struct {
	// AtA and AtB are what the device at each end says, nothing for one that was
	// not asked or does not name the other.
	AtA, AtB []vpn.Line
	Health   vpn.Health
	// Disagree says that it works for one end, and not for the other.
	Disagree bool
}

// Passable says that something goes through the link: what a silent device was
// the only one to report, and a tunnel or a session that is down, are no way.
func (l *Link) Passable() bool {
	return !l.Lost && !l.Over && (l.Tunnel == nil || l.Tunnel.Health != vpn.Stopped && l.Tunnel.Health != vpn.Unlisted) &&
		(l.Session == nil || l.Session.Is == layers.SessionUp)
}

// AddTunnels draws the tunnels of a map's devices over it. said is what each
// node says of its own, and addresses are those it answers on. heard draws
// what is at the other end of those that lead to no device of the map.
func AddTunnels(g *Graph, said map[string]*vpn.Summary, addresses map[string][]string, heard bool) {
	d := &tunnels{g: g, said: said, own: map[string]map[netip.Addr]bool{}, whose: map[netip.Addr][]string{}, named: map[string][]string{},
		at: map[string]int{}, silent: map[string]bool{}}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		d.silent[n.ID] = n.Silent
		for _, s := range append(slices.Clone(addresses[n.ID]), n.Address) {
			d.know(n.ID, place(s))
		}
		if name := normName(n.Name); name != "" {
			d.named[name] = append(d.named[name], n.ID)
		}
	}
	parts, cables := joined(g.Links), len(g.Links)
	for i := range len(g.Nodes) {
		id := g.Nodes[i].ID
		if s := said[id]; s != nil {
			d.from(id, s, heard)
		}
	}
	links := g.Links[cables:]
	for i := range links {
		l := &links[i]
		l.Over = parts.root(l.A) == parts.root(l.B)
		l.settle(d.silent)
	}
}

// tunnels is what the other ends are looked for among.
type tunnels struct {
	g     *Graph
	said  map[string]*vpn.Summary
	own   map[string]map[netip.Addr]bool
	whose map[netip.Addr][]string
	named map[string][]string
	// at is where the link between two nodes is, by both of their IDs.
	at     map[string]int
	silent map[string]bool
}

func (d *tunnels) know(id string, a netip.Addr) {
	if !a.IsValid() || d.own[id][a] {
		return
	}
	if d.own[id] == nil {
		d.own[id] = map[netip.Addr]bool{}
	}
	d.own[id][a] = true
	d.whose[a] = append(d.whose[a], id)
}

// from draws the tunnels one device tells of.
func (d *tunnels) from(id string, s *vpn.Summary, heard bool) {
	var people, away []vpn.Line
	for _, l := range s.Lines {
		switch far := d.far(id, &l); {
		case far != "":
			d.link(id, far, l)
		case l.OfClient():
			people = append(people, l)
		default:
			away = append(away, l)
		}
	}
	if !heard {
		return
	}
	if len(people) > 0 {
		d.many(KindClients, id, people)
	}
	if len(away) > manyGateways {
		d.many(KindGateways, id, away)
		return
	}
	for _, l := range away {
		// One gateway for all the devices that have tunnels with it, when it has
		// an address: a name is what one device calls it.
		n := Node{Kind: KindGateway, Name: cmp.Or(l.RemoteName, l.Name)}
		n.ID = heardPrefix + "vpn:" + id + ":" + cmp.Or(n.Name, "?")
		if a := place(l.Remote.String()); a.IsValid() {
			n.Address = a.String()
			n.ID, n.Name = heardPrefix+n.Address, cmp.Or(l.RemoteName, n.Address)
			d.know(n.ID, a)
		}
		d.node(n)
		d.link(id, n.ID, l)
	}
}

// many draws several other ends of one device as one.
func (d *tunnels) many(kind, id string, lines []vpn.Line) {
	n := Node{ID: heardPrefix + kind + ":" + id, Kind: kind, Many: len(lines)}
	d.node(n)
	for _, l := range lines {
		d.link(id, n.ID, l)
	}
}

func (d *tunnels) node(n Node) {
	if !slices.ContainsFunc(d.g.Nodes, func(o Node) bool { return o.ID == n.ID }) {
		d.g.Nodes = append(d.g.Nodes, n)
	}
}

// link adds what a device says to its link with another.
func (d *tunnels) link(id, far string, l vpn.Line) {
	a, b := min(id, far), max(id, far)
	i, ok := d.at[a+"|"+b]
	if !ok {
		i = len(d.g.Links)
		d.at[a+"|"+b] = i
		d.g.Links = append(d.g.Links, Link{A: a, B: b, Protocol: ProtocolVPN, Tunnel: &Tunnel{}})
	}
	if t := d.g.Links[i].Tunnel; id == a {
		t.AtA = append(t.AtA, l)
	} else {
		t.AtB = append(t.AtB, l)
	}
}

// far finds the device at the other end of a line, "" when it is none of the
// map's.
func (d *tunnels) far(id string, l *vpn.Line) string {
	var at []string
	if l.Remote.IsValid() {
		at = slices.DeleteFunc(slices.Clone(d.whose[l.Remote.Unmap().WithZone("")]), func(o string) bool { return o == id })
	}
	// Of those that have the address, the one that has a tunnel with this device:
	// two of a cluster have the same, and two sites may.
	if i := slices.IndexFunc(at, func(o string) bool { return d.names(o, id) }); i >= 0 {
		return at[i]
	}
	// The address may be that of the router the other end is behind. The networks
	// are then what says it, when each is the only one to have the other's.
	if there := d.mirrored(id, l); len(there) == 1 {
		if back := d.mirrored(there[0].id, there[0].line); len(back) == 1 && back[0].id == id {
			return there[0].id
		}
	}
	if len(at) > 0 {
		return at[0]
	}
	if named := d.named[normName(l.RemoteName)]; l.RemoteName != "" && len(named) == 1 && named[0] != id {
		return named[0]
	}
	return ""
}

// names says that a device has a tunnel with an address of another's.
func (d *tunnels) names(id, other string) bool {
	s := d.said[id]
	return s != nil && slices.ContainsFunc(s.Lines, func(l vpn.Line) bool { return d.own[other][l.Remote.Unmap().WithZone("")] })
}

type mirrored struct {
	id   string
	line *vpn.Line
}

// mirrored are the devices that have a line's networks the other way round,
// those whose own is known to be with somebody else left out.
func (d *tunnels) mirrored(id string, l *vpn.Line) []mirrored {
	var out []mirrored
	for i := range d.g.Nodes {
		o := d.g.Nodes[i].ID
		s := d.said[o]
		if o == id || s == nil {
			continue
		}
		for j := range s.Lines {
			m := &s.Lines[j]
			if l.Mirrors(m) && !slices.ContainsFunc(d.whose[m.Remote.Unmap().WithZone("")], func(p string) bool { return p != id && d.names(p, o) }) {
				out = append(out, mirrored{o, m})
				break
			}
		}
	}
	return out
}

// settle says how a tunnel is from what its ends say of it: those that still
// answer, when one does.
func (l *Link) settle(silent map[string]bool) {
	t := l.Tunnel
	l.Both = len(t.AtA) > 0 && len(t.AtB) > 0
	ends := [][]vpn.Line{t.AtA, t.AtB}
	if a, b := len(t.AtA) > 0 && !silent[l.A], len(t.AtB) > 0 && !silent[l.B]; a || b {
		if !a {
			ends[0] = nil
		}
		if !b {
			ends[1] = nil
		}
	} else {
		l.Lost = true
	}
	a, b := together(ends[0]), together(ends[1])
	switch fell := func(h vpn.Health) bool { return h == vpn.Stopped || h == vpn.Unlisted }; {
	case a == vpn.Untold:
		t.Health = b
	case b == vpn.Untold || a == b:
		t.Health = a
	case fell(a) && fell(b):
		t.Health = vpn.Stopped
	case fell(a) || fell(b):
		t.Health = vpn.Partly
		t.Disagree = a == vpn.Works || b == vpn.Works
	default:
		t.Health = vpn.Partly // for one of them
	}
}

// together is how the lines of one end are, taken as one.
func together(lines []vpn.Line) vpn.Health {
	count := map[vpn.Health]int{}
	for i := range lines {
		count[lines[i].Health()]++
	}
	n := len(lines) - count[vpn.Untold]
	switch {
	case n <= 0:
		return vpn.Untold
	case count[vpn.Works] == n:
		return vpn.Works
	case count[vpn.Unlisted] == n:
		return vpn.Unlisted
	case count[vpn.Stopped]+count[vpn.Unlisted] == n:
		return vpn.Stopped
	}
	return vpn.Partly
}

// TakenBy says which tunnel takes an address out of a device, and the device at its
// other end, from the links AddTunnels has drawn (routes.Tunnels). One that is down
// takes nothing. key is what a node goes by.
func TakenBy(links []Link, key func(id string) string) func(device, port string, to netip.Addr) (next, name string) {
	type end struct {
		far   string
		lines []vpn.Line
	}
	of := map[string][]end{}
	for _, l := range links {
		if t := l.Tunnel; t != nil && !l.Lost {
			a, b := key(l.A), key(l.B)
			of[a], of[b] = append(of[a], end{b, t.AtA}), append(of[b], end{a, t.AtB})
		}
	}
	return func(device, port string, to netip.Addr) (next, name string) {
		for _, e := range of[device] {
			for i := range e.lines {
				l := &e.lines[i]
				if h := l.Health(); h == vpn.Stopped || h == vpn.Unlisted {
					continue
				}
				_, named := l.Carries(to)
				if port == "" && named || port != "" && l.Name == port {
					return e.far, cmp.Or(l.Name, l.RemoteName, l.Remote.String())
				}
			}
		}
		return "", ""
	}
}
