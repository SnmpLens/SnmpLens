package topology

import (
	"cmp"
	"net/netip"
	"slices"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/vpn"
)

// What becomes of a network while several of its devices are stopped (design/outage.md).

// Remembered is a network as it is when all is well: what each device said the last time
// it answered, whatever a map shows of it and whoever answers now.
type Remembered struct {
	Graph Graph
	// Node is where a device is on it, by the address it is asked at. Two may be one.
	Node map[string]string
	// Asked are the addresses a node is asked at.
	Asked map[string][]string
	seen  []Sighting
	at    []string
}

// Remember draws it. said is what each device said of the layers it was asked for, in the
// order of seen: a tunnel and a routing session join two sites that no cable known does.
func Remember(seen []Sighting, said []layers.Said) *Remembered {
	r := &Remembered{Node: map[string]string{}, Asked: map[string][]string{}, seen: slices.Clone(seen)}
	for i := range r.seen {
		// Once the switch and all that hangs from it are silent, nobody reports their
		// links any more: they are where they were.
		r.seen[i].Silent = false
	}
	r.Graph, r.at = Draw(r.seen)
	on := map[string][]string{}
	tunnels, sessions := map[string]*vpn.Summary{}, map[string]*layers.Routing{}
	for i, id := range r.at {
		address := r.seen[i].Address
		r.Node[address], r.Asked[id] = id, append(r.Asked[id], address)
		on[id] = append(append(on[id], address), r.seen[i].Addresses...)
		if i >= len(said) {
			continue
		}
		if v := said[i].VPN; v != nil && (tunnels[id] == nil || len(v.Lines) > len(tunnels[id].Lines)) {
			tunnels[id] = v
		}
		if v := said[i].Routing; v != nil && (sessions[id] == nil || len(v.Sessions) > len(sessions[id].Sessions)) {
			sessions[id] = v
		}
	}
	AddTunnels(&r.Graph, tunnels, on, true)
	AddSessions(&r.Graph, sessions, on, true)
	return r
}

// Drawn is a network nobody has read: a plan, which is as it is drawn.
func Drawn(g *Graph) *Remembered { return &Remembered{Graph: *g} }

// Port is one of a device's.
type Port struct {
	Node, Name string
	Index      int // its ifIndex, 0 when it is not known
}

// Outage is what stops with some devices, and how much of it is known.
type Outage struct {
	// Stopped are the nodes of those that are on the network, each once, and Unknown the
	// addresses of the others: nothing was ever read of them.
	Stopped, Unknown []string
	// Alone are those of Stopped that nothing is known to be joined to: what hangs from
	// them is not known either, which is not that nothing does.
	Alone []string
	// Cut is what no longer reaches the rest, a part after the other, the largest first.
	Cut [][]string
	// Singly is what would be cut off, at one time or another, were they stopped one after
	// the other.
	Singly []string
	// Ports are those, on the other devices, whose cable leads to one that is stopped, and
	// what is made of these alone: they will be down.
	Ports []Port
	// Apart is how many devices no link known joins to those: whether they depend on them
	// is not known.
	Apart int
}

// Outage works out what stops with the devices asked at some addresses. from are those
// SnmpLens asks from: what is cut off is what it reaches no longer, and where that is not
// known, what the largest part left does not.
func (r *Remembered) Outage(addresses []string, from []netip.Addr) Outage {
	var nodes, unknown []string
	for _, a := range addresses {
		if r.known(a) {
			nodes = append(nodes, r.Node[a])
		} else if !slices.Contains(unknown, a) {
			unknown = append(unknown, a)
		}
	}
	o := r.Stops(nodes, from)
	o.Unknown = unknown
	return o
}

// Stops is the same of some nodes of the graph.
func (r *Remembered) Stops(nodes []string, from []netip.Addr) Outage {
	var o Outage
	c := r.cuts(from)
	gone, far := map[int]bool{}, map[string]bool{}
	for i := range r.Graph.Nodes {
		far[r.Graph.Nodes[i].ID] = FarEnd(r.Graph.Nodes[i].Kind)
	}
	for _, id := range nodes {
		at, ok := c.at[id]
		if !ok || gone[at] {
			continue
		}
		gone[at] = true
		if o.Stopped = append(o.Stopped, id); len(c.near[at]) == 0 {
			o.Alone = append(o.Alone, id)
		}
	}
	cut := map[string]bool{}
	whole := map[int]bool{} // all that is joined to one of them
	for _, at := range c.indexes(o.Stopped) {
		if whole[at] {
			continue
		}
		c.turn++
		piece := c.reached(at, nil)
		c.turn++
		var parts [][]int
		for _, one := range piece {
			if whole[one] = true; !gone[one] && c.seen[one] != c.turn {
				parts = append(parts, c.reached(one, gone))
			}
		}
		for _, part := range c.away(parts) {
			var ids []string
			for _, one := range part {
				if id := c.ids[one]; !far[id] {
					ids, cut[id] = append(ids, id), true
				}
			}
			if len(ids) > 0 {
				o.Cut = append(o.Cut, ids)
			}
		}
	}
	slices.SortStableFunc(o.Cut, func(a, b []string) int { return cmp.Compare(len(b), len(a)) })
	o.Singly = c.singly(o.Stopped, gone, far)
	for i, id := range c.ids {
		if !whole[i] && !far[id] && len(o.Stopped) > 0 {
			o.Apart++
		}
	}
	for i := range r.Graph.Links {
		l := &r.Graph.Links[i]
		a, b := gone[c.at[l.A]], gone[c.at[l.B]]
		if !l.Wired() || a == b {
			continue
		}
		p := Port{l.A, l.APort, l.AIndex}
		if a {
			p = Port{l.B, l.BPort, l.BIndex}
		}
		if !far[p.Node] {
			o.Ports = append(o.Ports, p)
		}
	}
	o.Ports = append(o.Ports, r.madeOf(o.Ports)...)
	return o
}

func (r *Remembered) cuts(from []netip.Addr) *Cuts {
	c := CutsOf(&r.Graph)
	c.here = r.around(from)
	return c
}

// WeakFrom are the devices of a map something depends on, seen from some addresses, and what
// gives what each cuts off. seen and at are what it was drawn of, and where each is.
func WeakFrom(g *Graph, seen []Sighting, at []string, from []netip.Addr) ([]WeakPoint, *Cuts) {
	c := (&Remembered{Graph: *g, seen: seen, at: at}).cuts(from)
	return c.weak(g, c.core), c
}

// Weak are the devices something depends on, as WeakPoints gives those of a graph, each with
// what Stops says of it alone.
func (r *Remembered) Weak(from []netip.Addr) []WeakPoint {
	c := r.cuts(from)
	return c.weak(&r.Graph, c.core)
}

// madeOf are the interfaces made of ports that are all down: an aggregate goes down with the
// last of its ports, and what is over it then.
func (r *Remembered) madeOf(ports []Port) (out []Port) {
	down := map[string]map[int]bool{}
	for _, p := range ports {
		if down[p.Node] == nil {
			down[p.Node] = map[int]bool{}
		}
		down[p.Node][p.Index] = true
	}
	for i, id := range r.at {
		its := down[id]
		for more := len(its) > 0; more; {
			more = false
			for above, under := range r.seen[i].Over {
				if !its[above] && !slices.ContainsFunc(under, func(u int) bool { return !its[u] }) {
					its[above], more = true, true
					out = append(out, Port{Node: id, Index: above})
				}
			}
		}
	}
	return out
}

// singly is what some devices would cut off, each stopped alone, less themselves.
func (c *Cuts) singly(stopped []string, gone map[int]bool, far map[string]bool) (out []string) {
	seen := map[string]bool{}
	for _, at := range c.indexes(stopped) {
		c.turn++
		piece := c.reached(at, nil)
		c.turn++
		alone := map[int]bool{at: true}
		var parts [][]int
		for _, one := range piece {
			if one != at && c.seen[one] != c.turn {
				parts = append(parts, c.reached(one, alone))
			}
		}
		for _, part := range c.away(parts) {
			for _, one := range part {
				if id := c.ids[one]; !gone[one] && !far[id] && !seen[id] {
					seen[id], out = true, append(out, id)
				}
			}
		}
	}
	return out
}

func (c *Cuts) indexes(ids []string) []int {
	out := make([]int, len(ids))
	for i, id := range ids {
		out[i] = c.at[id]
	}
	return out
}

// away are the parts something is cut off from: all but the one SnmpLens is in, or the
// largest when none is known to be. Of two as large it is the one with more of what the
// network goes through, and then the same one whatever the order the devices answered in.
func (c *Cuts) away(parts [][]int) [][]int {
	type weight struct {
		here, size, core int
		first            string
	}
	stays, most := -1, weight{}
	for i, part := range parts {
		w := weight{size: len(part), first: c.ids[part[0]]}
		for _, one := range part {
			id := c.ids[one]
			if w.first = min(w.first, id); c.here[id] {
				w.here++
			}
			if c.core[id] {
				w.core++
			}
		}
		if stays < 0 || cmp.Or(cmp.Compare(w.here, most.here), cmp.Compare(w.size, most.size), cmp.Compare(w.core, most.core), cmp.Compare(most.first, w.first)) > 0 {
			stays, most = i, w
		}
	}
	if stays < 0 {
		return nil
	}
	return slices.Delete(slices.Clone(parts), stays, stays+1)
}

// reached are those a way leads to from one, which this turn marks, past none of those
// gone.
func (c *Cuts) reached(from int, gone map[int]bool) []int {
	c.seen[from] = c.turn
	out := []int{from}
	for i := 0; i < len(out); i++ {
		for _, o := range c.near[out[i]] {
			if !gone[o] && c.seen[o] != c.turn {
				c.seen[o] = c.turn
				out = append(out, o)
			}
		}
	}
	return out
}

// known says that the device asked at an address said something once, or that a
// neighbour named it.
func (r *Remembered) known(address string) bool {
	id, asked := r.Node[address]
	if !asked {
		return false
	}
	for i, at := range r.at {
		if s := &r.seen[i]; at == id && (s.Name != "" || s.ObjectID != "" || s.Chassis != "" || len(s.Neighbours) > 0 || s.Behind != nil) {
			return true
		}
	}
	return slices.ContainsFunc(r.Graph.Links, func(l Link) bool { return l.A == id || l.B == id })
}

// around are the devices on the networks of some addresses: the nearest to whoever asks
// from there. A device with one of the addresses is it.
func (r *Remembered) around(from []netip.Addr) map[string]bool {
	out := map[string]bool{}
	for i, id := range r.at {
		for _, s := range append([]string{r.seen[i].Address, r.seen[i].IP}, r.seen[i].Addresses...) {
			if a := place(s); a.IsValid() && slices.Contains(from, a) {
				return map[string]bool{id: true}
			}
		}
	}
	nets, _ := Networks(r.Graph, r.seen, r.at)
	for _, a := range from {
		best := -1
		var nodes []string
		for _, n := range nets {
			if p, err := netip.ParsePrefix(n.Prefix); err == nil && p.Contains(a) && p.Bits() > best {
				best, nodes = p.Bits(), n.Nodes
			}
		}
		for _, id := range nodes {
			out[id] = true
		}
	}
	return out
}
