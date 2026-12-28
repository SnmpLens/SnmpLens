package simulator

import (
	"net/netip"
	"slices"
)

// The routers of the bench tell each other the subnets they are on, as a routing
// protocol does: each one's table then leads to every subnet through routers that
// have the rest of the way in theirs.

// routed says that a device that routes is on a subnet of the bench: its site's,
// or the one a cable to another site puts it on.
func (w *Wiring) routed(site int, subnet netip.Prefix) bool {
	if isBench(site, subnet) {
		return true
	}
	for _, p := range w.LAN {
		if p.Masked() == subnet {
			return true
		}
	}
	return false
}

// benchOn is a router on a subnet, with its address there. One that is stuck does
// not agree with the others on how long a packet may be, and learns nothing.
type benchOn struct {
	id    string
	at    netip.Addr
	stuck bool
}

// routes are what each member that routes learns: the shortest way to each subnet
// it is not on, through the first router there in the order the devices are
// listed. Two sites that nothing joins but a tunnel are joined by it. met are the
// routers each one meets, a subnet at a time.
func (p *planner) routes(pairs []joined) (out map[string][]BenchRoute, met map[string][]BenchArea) {
	// The routers of each subnet, and the subnets of each router.
	routers, subnets := map[netip.Prefix][]benchOn{}, map[string][]netip.Prefix{}
	join := func(id string, a netip.Addr, stuck bool) {
		subnet := netip.PrefixFrom(a, 24).Masked()
		if !slices.Contains(subnets[id], subnet) {
			routers[subnet] = append(routers[subnet], benchOn{id, a, stuck})
			subnets[id] = append(subnets[id], subnet)
		}
	}
	// Those a router learns from on a subnet.
	agree := func(id string, subnet netip.Prefix) []benchOn {
		there := routers[subnet]
		if slices.ContainsFunc(there, func(r benchOn) bool { return r.id == id && r.stuck }) {
			return nil
		}
		return slices.DeleteFunc(slices.Clone(there), func(r benchOn) bool { return r.stuck })
	}
	for _, id := range p.members {
		b := p.desc[id]
		if !b.router {
			continue
		}
		for _, a := range b.addrs {
			if b.bridge && isBench(b.site, netip.PrefixFrom(a, 24).Masked()) {
				join(id, a, false)
			}
		}
		for _, port := range sortedKeys(p.adj[id]) {
			end := LinkEnd{id, port}
			if a := p.lan[end]; a.IsValid() && (p.cables[end] == nil || !p.cables[end].dead) {
				join(id, a, p.cables[end] != nil && p.cables[end].mtu)
			}
		}
	}
	// The devices reached from one without any tunnel.
	among := func(id string) map[string]bool {
		met := map[string]bool{id: true}
		for next := []string{id}; len(next) > 0; next = next[1:] {
			for _, s := range subnets[next[0]] {
				for _, r := range agree(next[0], s) {
					if !met[r.id] {
						met[r.id], next = true, append(next, r.id)
					}
				}
			}
		}
		return met
	}
	type through struct{ id, name string }
	tunnels := map[string][]through{}
	for _, j := range pairs {
		if j.up && len(subnets[j.hub]) > 0 && len(subnets[j.site]) > 0 && !among(j.hub)[j.site] {
			tunnels[j.hub] = append(tunnels[j.hub], through{j.site, j.there})
			tunnels[j.site] = append(tunnels[j.site], through{j.hub, j.back})
		}
	}
	out = map[string][]BenchRoute{}
	for id := range subnets {
		// Breadth first: via is the first router on the way to each one reached.
		type step struct {
			id     string
			via    netip.Addr
			hops   int
			tunnel string
		}
		known, met := map[netip.Prefix]bool{}, map[string]bool{id: true}
		for _, s := range subnets[id] {
			known[s] = true
		}
		for next := []step{{id: id}}; len(next) > 0; next = next[1:] {
			from := next[0]
			for _, s := range subnets[from.id] {
				if !known[s] {
					known[s] = true
					out[id] = append(out[id], BenchRoute{Dest: s, Via: from.via, Hops: from.hops, Tunnel: from.tunnel})
				}
				for _, r := range agree(from.id, s) {
					if met[r.id] {
						continue
					}
					met[r.id] = true
					via := from.via
					if from.id == id {
						via = r.at
					}
					next = append(next, step{r.id, via, from.hops + 1, from.tunnel})
				}
			}
			for _, t := range tunnels[from.id] {
				if met[t.id] {
					continue
				}
				met[t.id] = true
				name := from.tunnel
				if from.id == id {
					name = t.name
				}
				next = append(next, step{t.id, from.via, from.hops + 1, name})
			}
		}
	}
	met = map[string][]BenchArea{}
	for id, on := range subnets {
		for _, s := range on {
			met[id] = append(met[id], ospfOf(id, routers[s], func(o string) netip.Addr {
				return hostOf(o, routers[subnets[o][0]])
			}))
		}
	}
	return out, met
}

// hostOf is the address of a router among those of a subnet.
func hostOf(id string, there []benchOn) netip.Addr {
	for _, r := range there {
		if r.id == id {
			return r.at
		}
	}
	return netip.Addr{}
}

// share gives the two routers of a site that are plugged into the same subnet one
// address between them, the first one's own: the way out of what is behind them.
func (p *planner) share() map[string]*BenchShare {
	type plugged struct {
		id, port string
		at       netip.Addr
	}
	of := map[netip.Prefix][]plugged{}
	for _, id := range p.members {
		if b := p.desc[id]; b.vrrp {
			for _, port := range sortedKeys(p.adj[id]) {
				a := p.lan[LinkEnd{id, port}]
				if subnet := netip.PrefixFrom(a, 24).Masked(); a.IsValid() && isBench(b.site, subnet) {
					of[subnet] = append(of[subnet], plugged{id, port, a})
				}
			}
		}
	}
	out := map[string]*BenchShare{}
	for _, there := range of {
		if len(there) < 2 || there[0].id == there[1].id {
			continue
		}
		for i, r := range there[:2] {
			out[r.id] = &BenchShare{Port: r.port, Address: there[0].at, Router: r.at, First: i == 0}
		}
	}
	return out
}
