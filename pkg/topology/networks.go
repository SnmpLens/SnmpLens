package topology

import (
	"cmp"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/netaddr"
)

// Which network each device of a map is in: the one its address is on, as wide
// as the devices' own masks say.

// Network is one, and the devices of the map that are in it.
type Network struct {
	// Prefix is "10.1.0.0/22".
	Prefix string
	// Assumed is one whose mask no device gave: a /24, or a /64 in IPv6.
	Assumed bool
	// Nodes are the devices in it, each in one network alone.
	Nodes []string
	// Routers are the devices that route between it and another: they have an
	// address in it, and may be drawn in the other.
	Routers []string
}

// addressMasks are a device's addresses in the order it gives them, with the
// length of each one's prefix, or -1.
type addressMasks []struct {
	addr netip.Addr
	bits int
}

func (m *addressMasks) add(address string, bits int) {
	if a, err := netip.ParseAddr(address); err == nil {
		m.of(a, bits)
	}
}

// addRow is a row of ipAddressTable: ipAddressPrefix points at the prefix's
// row, whose index ends with its length, and at zeroDotZero when there is none.
func (m *addressMasks) addRow(index, prefix string) {
	bits := -1
	if prefix = strings.TrimPrefix(prefix, "."); prefix != "" && prefix != "0.0" {
		if n, err := strconv.Atoi(prefix[strings.LastIndexByte(prefix, '.')+1:]); err == nil {
			bits = n
		}
	}
	m.of(netaddr.OfIndex(index), bits)
}

func (m *addressMasks) of(a netip.Addr, bits int) {
	// What every device has alike says nothing of where it is.
	if !a.IsValid() || a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() {
		return
	}
	if bits > a.BitLen() {
		bits = -1
	}
	for i := range *m {
		if (*m)[i].addr == a {
			(*m)[i].bits = max((*m)[i].bits, bits)
			return
		}
	}
	*m = append(*m, struct {
		addr netip.Addr
		bits int
	}{a, bits})
}

// place is where an address is, or nothing for a name, and for an address any
// computer has.
func place(address string) netip.Addr {
	host, _ := netaddr.SplitTarget(address, 0)
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	if a = a.Unmap().WithZone(""); a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() {
		return netip.Addr{}
	}
	return a
}

// shared says whether a prefix is a network's that devices share: not the
// address of one alone, nor of the two ends of a line.
func shared(p netip.Prefix) bool {
	if p.Addr().Is4() {
		return p.Bits() >= 8 && p.Bits() <= 29
	}
	return p.Bits() >= 16 && p.Bits() <= 125
}

// networks are those a device is on, by its own masks.
func (s Sighting) networks() []netip.Prefix {
	var out []netip.Prefix
	for _, text := range s.Networks {
		if p, err := netip.ParsePrefix(text); err == nil && shared(p) && !slices.Contains(out, p.Masked()) {
			out = append(out, p.Masked())
		}
	}
	return out
}

// OnNetworkOf says whether an address is on a network one of the devices is on.
func OnNetworkOf(seen []Sighting, address string) bool {
	a := place(address)
	return a.IsValid() && slices.ContainsFunc(seen, func(s Sighting) bool {
		return slices.ContainsFunc(s.networks(), func(p netip.Prefix) bool { return p.Contains(a) })
	})
}

// Networks sorts the devices of a map drawn from what was seen into their
// networks, and says which ones each device has an address in. at is what Draw
// gave: the node of each sighting.
//
// A device is in the network of the address it is asked at, or that its
// neighbours give. One asked at an address that says nothing — a name that did
// not resolve, this computer's own loopback — is in the one of its networks
// that most of the switches and routers linked to it are in, since a core has an
// address in every network and is managed in one, then most of the others. One
// nobody gives an address of is in none.
func Networks(g Graph, seen []Sighting, at []string) ([]Network, map[string][]string) {
	own := map[string][]netip.Prefix{}
	asked := map[string]netip.Addr{}
	routes := map[string]bool{}
	var known []netip.Prefix
	for i, s := range seen {
		id := at[i]
		for _, p := range s.networks() {
			if !slices.Contains(own[id], p) {
				own[id] = append(own[id], p)
			}
			known = append(known, p)
		}
		routes[id] = routes[id] || s.Routes
		if !asked[id].IsValid() {
			if asked[id] = place(s.Address); !asked[id].IsValid() {
				asked[id] = place(s.IP)
			}
		}
	}
	// The narrowest first: a device is in the smallest that holds it.
	slices.SortFunc(known, func(a, b netip.Prefix) int { return cmp.Or(b.Bits()-a.Bits(), a.Addr().Compare(b.Addr())) })
	known = slices.Compact(known)
	of := func(id string, a netip.Addr) (p netip.Prefix, assumed bool) {
		holds := func(p netip.Prefix) bool { return p.Contains(a) }
		for _, list := range [][]netip.Prefix{own[id], known} {
			if i := slices.IndexFunc(list, holds); i >= 0 {
				return list[i], false
			}
		}
		bits := 24
		if !a.Is4() {
			bits = 64
		}
		p, _ = a.Prefix(bits)
		return p, true
	}

	in := map[netip.Prefix]*Network{}
	home := map[string]netip.Prefix{}
	put := func(id string, p netip.Prefix, assumed bool) {
		if in[p] == nil {
			in[p] = &Network{Prefix: p.String(), Assumed: assumed}
		}
		home[id] = p
		in[p].Nodes = append(in[p].Nodes, id)
	}
	var later []string
	for _, n := range g.Nodes {
		a := asked[n.ID]
		if !n.Managed {
			a = place(n.Address)
		}
		if !a.IsValid() {
			later = append(later, n.ID)
			continue
		}
		p, assumed := of(n.ID, a)
		if assumed && (n.Kind == KindGateway || n.Kind == KindPeer || n.Kind == KindServer || n.Kind == KindSelf) {
			continue // on the Internet: nothing is known of what is beside it
		}
		put(n.ID, p, assumed)
	}
	// Those of one network first: they say where the others may be.
	slices.SortStableFunc(later, func(a, b string) int { return len(own[a]) - len(own[b]) })
	carries := map[string]bool{}
	for _, n := range g.Nodes {
		carries[n.ID] = n.Kind == "switch" || n.Kind == "router"
	}
	linked := map[string][]string{}
	for _, l := range g.Links {
		if carries[l.A] && carries[l.B] && l.A != l.B {
			linked[l.A], linked[l.B] = append(linked[l.A], l.B), append(linked[l.B], l.A)
		}
	}
	for _, id := range later {
		if len(own[id]) == 0 {
			continue
		}
		beside := map[netip.Prefix]int{}
		for _, o := range linked[id] {
			if p, ok := home[o]; ok {
				beside[p]++
			}
		}
		others := func(p netip.Prefix) int {
			if in[p] == nil {
				return 0
			}
			return len(in[p].Nodes)
		}
		best := own[id][0]
		for _, p := range own[id][1:] {
			if cmp.Or(beside[p]-beside[best], others(p)-others(best)) > 0 {
				best = p
			}
		}
		put(id, best, false)
	}

	on := map[string][]string{}
	for _, n := range g.Nodes {
		if p, ok := home[n.ID]; ok {
			on[n.ID] = append(on[n.ID], p.String())
		}
		for _, p := range own[n.ID] {
			if p != home[n.ID] {
				on[n.ID] = append(on[n.ID], p.String())
			}
			another := func(o netip.Prefix) bool { return o != p && o.Addr().Is4() == p.Addr().Is4() }
			if routes[n.ID] && in[p] != nil && slices.ContainsFunc(own[n.ID], another) {
				in[p].Routers = append(in[p].Routers, n.ID)
			}
		}
	}
	out := make([]Network, 0, len(in))
	for _, p := range slices.SortedFunc(maps.Keys(in), func(a, b netip.Prefix) int {
		return cmp.Or(a.Addr().Compare(b.Addr()), a.Bits()-b.Bits())
	}) {
		out = append(out, *in[p])
	}
	return out, on
}
