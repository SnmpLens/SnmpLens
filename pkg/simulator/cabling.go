package simulator

import (
	"bytes"
	"cmp"
	"net"
	"slices"
)

// What the cables of the bench come to, once both ends of each are known: the
// speed the two agree on and what the cable is made of, the cables that work as
// one, and the spanning tree the switches build over those that go in circles.

// What may be wrong with a cable.
const (
	// CableHalf is a switch that fell to half duplex, the other end being set by
	// hand: it works, and loses frames.
	CableHalf = "half"
	// CableSlow is a pair of wires that is broken: 100 Mbit/s between two gigabit
	// ports.
	CableSlow = "slow"
	// CableCut is a VLAN of one switch the other does not let through.
	CableCut = "vlan"
	// CableMTU is two routers that do not agree on how long a packet may be: they
	// see each other, and exchange no route.
	CableMTU = "mtu"
)

// Tree is a switch's place in the spanning tree of those it is cabled to.
type Tree struct {
	// Root is the switch the tree hangs from, and Priority what made it so.
	Root     net.HardwareAddr
	Priority int
	// Cost is what the way there costs, and Port the port it begins at: 0 and ""
	// for the root itself.
	Cost int
	Port string
	// Blocked are the ports that would close a circle.
	Blocked []string
}

// cable is a cable of the bench, once both of its ends are known.
type cable struct {
	ends  [2]LinkEnd
	mbps  uint64
	fibre bool
	// half is the end that fell to half duplex, and cut the VLAN that does not go
	// through. mtu is one whose routers do not agree.
	half LinkEnd
	cut  int
	mtu  bool
	// with are the cables it works as one with, itself among them, and group what
	// that aggregate is numbered at each end, 0 for none.
	with  []*cable
	group [2]int
	// blocked is the end the spanning tree keeps closed.
	blocked LinkEnd
	// dead is one with a port down at one of its ends.
	dead bool
}

func (c *cable) end(e LinkEnd) int {
	if c.ends[1] == e {
		return 1
	}
	return 0
}

// negotiate works out what each cable is, and which work as one.
func (p *planner) negotiate(links []Link) {
	p.cables = map[LinkEnd]*cable{}
	bundles := map[[2]string][]*cable{}
	var order [][2]string
	for _, l := range links {
		if p.adj[l.A.Device][l.A.Port] != l.B || p.adj[l.B.Device][l.B.Port] != l.A || p.cables[l.A] != nil {
			continue // it is not on the bench
		}
		a, b := p.desc[l.A.Device], p.desc[l.B.Device]
		pa, pb := a.byName[l.A.Port], b.byName[l.B.Port]
		c := &cable{ends: [2]LinkEnd{l.A, l.B}, mbps: min(pa.speedMbps, pb.speedMbps), fibre: pa.cage && pb.cage}
		c.with = []*cable{c}
		c.dead = a.down[l.A.Port] || b.down[l.B.Port]
		p.cables[l.A], p.cables[l.B] = c, c
		switch l.Fault {
		case CableSlow:
			c.mbps, c.fibre = min(c.mbps, 100), false
		case CableHalf:
			c.mbps, c.fibre = min(c.mbps, 100), false
			if c.half = l.A; b.bridge {
				c.half = l.B
			}
		case CableMTU:
			c.mtu = true
		case CableCut:
			// The last VLAN of the one that has fewer ways out: the access switch.
			if a.bridge && b.bridge {
				leaf := a
				if b.priority > a.priority {
					leaf = b
				}
				for _, port := range leaf.ports {
					c.cut = max(c.cut, port.pvid)
				}
			}
		}
		if l.Bundle && a.bridge && b.bridge {
			k := [2]string{min(l.A.Device, l.B.Device), max(l.A.Device, l.B.Device)}
			if bundles[k] == nil {
				order = append(order, k)
			}
			bundles[k] = append(bundles[k], c)
		}
	}
	count := map[string]int{}
	for _, k := range order {
		if len(bundles[k]) < 2 {
			continue
		}
		count[k[0]]++
		count[k[1]]++
		// An aggregate goes on with what is left of it.
		alive := slices.DeleteFunc(slices.Clone(bundles[k]), func(c *cable) bool { return c.dead })
		for _, c := range alive {
			c.with = alive
			c.group = [2]int{count[c.ends[0].Device], count[c.ends[1].Device]}
		}
	}
}

// bridgeID is what the switches of a spanning tree are told apart by.
func (b *benchDevice) bridgeID() []byte {
	return append([]byte{byte(b.priority >> 8), byte(b.priority)}, b.chassis...)
}

// spans builds the spanning tree of each group of switches cabled together, and
// closes the ends that would make a circle.
func (p *planner) spans() {
	p.tree = map[string]*Tree{}
	// The ways from each switch to the next: a cable, or the first of those that
	// work as one.
	type way struct {
		c    *cable
		here int // which end of it this switch is at
		cost int
	}
	ways := map[string][]way{}
	for _, id := range p.members {
		if !p.desc[id].bridge {
			continue
		}
		for _, port := range sortedKeys(p.adj[id]) {
			c := p.cables[LinkEnd{id, port}]
			here := c.end(LinkEnd{id, port})
			if c.dead || c.with[0] != c || !p.desc[c.ends[1-here].Device].bridge {
				continue
			}
			mbps := uint64(0)
			for _, o := range c.with {
				mbps += o.mbps
			}
			ways[id] = append(ways[id], way{c: c, here: here, cost: pathCost(mbps * 1_000_000)})
		}
	}
	far := func(w way) string { return w.c.ends[1-w.here].Device }
	lower := func(costA int, a string, costB int, b string) int {
		return cmp.Or(costA-costB, bytes.Compare(p.desc[a].bridgeID(), p.desc[b].bridgeID()))
	}
	for _, id := range p.members {
		if !p.desc[id].bridge || p.tree[id] != nil || len(ways[id]) == 0 && !p.desc[id].only {
			continue
		}
		together := []string{id}
		met := map[string]bool{id: true}
		for i := 0; i < len(together); i++ {
			for _, w := range ways[together[i]] {
				if f := far(w); !met[f] {
					met[f], together = true, append(together, f)
				}
			}
		}
		root := together[0]
		for _, o := range together {
			if lower(0, o, 0, root) < 0 {
				root = o
			}
		}
		cost := map[string]int{root: 0}
		for changed := true; changed; {
			changed = false
			for _, o := range together {
				at, known := cost[o]
				if !known {
					continue
				}
				for _, w := range ways[o] {
					if was, known := cost[far(w)]; !known || at+w.cost < was {
						cost[far(w)], changed = at+w.cost, true
					}
				}
			}
		}
		up := map[string]*cable{}
		for _, o := range together {
			t := &Tree{Root: p.desc[root].chassis, Priority: p.desc[root].priority, Cost: cost[o]}
			p.tree[o] = t
			if o == root {
				continue
			}
			var best *way
			for i := range ways[o] {
				w := &ways[o][i]
				if best == nil || lower(cost[far(*w)]+w.cost, far(*w), cost[far(*best)]+best.cost, far(*best)) < 0 {
					best = w
				}
			}
			up[o], t.Port = best.c, best.c.ends[best.here].Port
		}
		for _, o := range together {
			for _, w := range ways[o] {
				other := far(w)
				if up[o] == w.c || up[other] == w.c || lower(cost[o], o, cost[other], other) < 0 {
					continue
				}
				for _, c := range w.c.with {
					e := c.ends[0]
					if e.Device != o {
						e = c.ends[1]
					}
					c.blocked = e
					p.tree[o].Blocked = append(p.tree[o].Blocked, e.Port)
				}
			}
		}
	}
}
