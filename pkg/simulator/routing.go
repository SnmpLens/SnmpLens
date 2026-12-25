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

// routes are what each member that routes learns: the shortest way to each subnet
// it is not on, through the first router there in the order the devices are
// listed. Two sites that nothing joins but a tunnel are joined by it.
func (p *planner) routes(pairs []joined) map[string][]BenchRoute {
	type on struct {
		id string
		at netip.Addr
	}
	// The routers of each subnet, and the subnets of each router.
	routers, subnets := map[netip.Prefix][]on{}, map[string][]netip.Prefix{}
	join := func(id string, a netip.Addr) {
		subnet := netip.PrefixFrom(a, 24).Masked()
		if !slices.Contains(subnets[id], subnet) {
			routers[subnet] = append(routers[subnet], on{id, a})
			subnets[id] = append(subnets[id], subnet)
		}
	}
	for _, id := range p.members {
		b := p.desc[id]
		if !b.router {
			continue
		}
		for _, a := range b.addrs {
			if b.bridge && isBench(b.site, netip.PrefixFrom(a, 24).Masked()) {
				join(id, a)
			}
		}
		for _, port := range sortedKeys(p.adj[id]) {
			if a := p.lan[LinkEnd{id, port}]; a.IsValid() {
				join(id, a)
			}
		}
	}
	// The devices reached from one without any tunnel.
	among := func(id string) map[string]bool {
		met := map[string]bool{id: true}
		for next := []string{id}; len(next) > 0; next = next[1:] {
			for _, s := range subnets[next[0]] {
				for _, r := range routers[s] {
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
	out := map[string][]BenchRoute{}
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
				for _, r := range routers[s] {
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
	return out
}
