package routes

import (
	"context"
	"errors"
	"net/netip"
	"slices"
)

// Where a device sends an address is where the next one is asked: followed from
// one to the next, the routing tables say the way the address is reached, or on
// which device it is lost.

// End is what becomes of an address on one way out of a device.
type End int

const (
	Goes      End = iota // to the next device, whose routes are followed in turn
	Arrives              // at the device it is an address of
	Delivered            // on a network of the device's, to a host no device known is
	Leaves               // to a next hop no device known has
	Loops                // back to a device it came through
	Refused              // by a route that rejects it
	Dropped              // by a route that says nothing of it
	NoRoute              // the device has none for it
	Untold               // the device gives no routing table
	Unread               // the device could not be asked, Why saying it
	Unasked              // the device is known, and is not one to ask
	Cut                  // the way is longer than what is followed
)

// Lost is an end the address does not get past.
func (e End) Lost() bool { return e >= Loops && e <= NoRoute }

// Way is one way out of a device: several routes to one place may be used at
// once.
type Way struct {
	// Route is the one that takes the address, nil when none does.
	Route *Route
	// Gateway is the address it is handed to: the route's next hop, or the one
	// that hop is itself reached through.
	Gateway netip.Addr
	// Next is the device that is, "" when none is known.
	Next string
	End  End
	Why  string
	// Tunnel is the VPN tunnel that takes it there, "" when none does.
	Tunnel string
}

// Hop is a device on the way.
type Hop struct {
	Device string
	Ways   []Way
}

// Path is the way from a device to an address: its devices, each after one that
// leads to it.
type Path struct {
	From string
	To   netip.Addr
	Hops []Hop
}

// ErrUnasked is a device whose routes are not to be asked for.
var ErrUnasked = errors.New("not a device to ask")

// Ask gives a device's routes to an address, the best first, and whether the
// device gives its routes at all.
type Ask func(ctx context.Context, device string, to netip.Addr) (found []Route, given bool, err error)

// Tunnels gives the device at the other end of the tunnel that takes an address
// out of a device, and what the tunnel is called, "" when none does. port is the
// interface of the route, for a tunnel that is one: "" asks for a tunnel that
// takes the address by a network of its own, whatever its route is.
type Tunnels func(device, port string, to netip.Addr) (next, name string)

const (
	// maxHops is how many devices a path is followed through.
	maxHops = 64
	// maxThrough bounds the routes a next hop is itself reached through.
	maxThrough = 4
)

// Follow follows an address from a device. owner gives the devices an address is
// of, seen from one of them, tunnels may be nil, and said is told of the path as
// it is found.
func Follow(ctx context.Context, from string, to netip.Addr, ask Ask, owner func(from string, a netip.Addr) []string, tunnels Tunnels, said func(Path)) Path {
	to = to.Unmap().WithZone("")
	p := Path{From: from, To: to, Hops: []Hop{{Device: from}}}
	for i := 0; i < len(p.Hops); i++ {
		device := p.Hops[i].Device
		if slices.Contains(owner(device, to), device) {
			p.Hops[i].Ways = []Way{{Next: device, End: Arrives}}
			break
		}
		ways := waysOut(ctx, device, to, ask, owner)
		if tunnels != nil {
			ways = throughTunnels(ways, device, to, owner, tunnels)
		}
		for w := range ways {
			next := ways[w].Next
			if ways[w].End != Goes || slices.ContainsFunc(p.Hops, func(h Hop) bool { return h.Device == next }) {
				continue
			}
			if len(p.Hops) == maxHops {
				ways[w].End = Cut
				continue
			}
			p.Hops = append(p.Hops, Hop{Device: next})
		}
		p.Hops[i].Ways = ways
		p.loops(0, map[string]bool{}, map[string]bool{})
		said(p.clone())
		if ctx.Err() != nil {
			break
		}
	}
	return p.clone()
}

// waysOut are the ways an address takes out of a device: at least one, which may
// be the end of it.
func waysOut(ctx context.Context, device string, to netip.Addr, ask Ask, owner func(string, netip.Addr) []string) []Way {
	found, given, err := ask(ctx, device, to)
	switch {
	case errors.Is(err, ErrUnasked):
		return []Way{{End: Unasked}}
	case err != nil:
		return []Way{{End: Unread, Why: err.Error()}}
	case !given:
		return []Way{{End: Untold}}
	case len(found) == 0:
		return []Way{{End: NoRoute}}
	}
	var out []Way
	add := func(w Way) {
		if !slices.ContainsFunc(out, func(o Way) bool { return o.Next == w.Next && o.Gateway == w.Gateway && o.End == w.End }) {
			out = append(out, w)
		}
	}
	for i := range found {
		r := &found[i]
		if r.cost() != found[0].cost() {
			break // kept for when the first are gone
		}
		way := Way{Route: r, Gateway: r.NextHop, End: Leaves}
		handed := to
		switch r.Kind {
		case Reject:
			add(Way{Route: r, End: Refused})
			continue
		case Blackhole:
			add(Way{Route: r, End: Dropped})
			continue
		case Direct:
			way.Gateway, way.End = netip.Addr{}, Delivered
		default:
			through(ctx, device, &way, ask)
			handed = way.Gateway
		}
		next := owner(device, handed)
		if len(next) == 0 {
			if handed == to {
				way.End = Delivered
			}
			add(way)
		}
		for _, n := range next {
			way.Next, way.End = n, Goes
			if handed == to || slices.Contains(owner(n, to), n) {
				way.End = Arrives
			}
			add(way)
		}
	}
	return out
}

// throughTunnels sends into its tunnel what a route gives to one, and what a
// tunnel takes on its way out to where no device is known. A tunnel for every
// address is the route's to say: it takes what is routed into it alone.
func throughTunnels(ways []Way, device string, to netip.Addr, owner func(string, netip.Addr) []string, tunnels Tunnels) []Way {
	var out []Way
	for _, w := range ways {
		next, name := "", ""
		if w.Route != nil && w.Route.Port != "" && !w.End.Lost() {
			next, name = tunnels(device, w.Route.Port, to)
		}
		if next == "" && (w.End == Leaves || w.End == Delivered) {
			next, name = tunnels(device, "", to)
		}
		if next != "" && next != device {
			w.Next, w.Tunnel, w.End = next, name, Goes
			if slices.Contains(owner(next, to), next) {
				w.End = Arrives
			}
		}
		if !slices.ContainsFunc(out, func(o Way) bool { return o.Next == w.Next && o.Gateway == w.Gateway && o.End == w.End }) {
			out = append(out, w)
		}
	}
	return out
}

// through finds the address on the wire of a route whose next hop is not on a
// network of the device: BGP's is often a router several hops away, reached by
// another route.
func through(ctx context.Context, device string, way *Way, ask Ask) {
	for range maxThrough {
		found, _, err := ask(ctx, device, way.Gateway)
		// One that only the default route takes is on a network the device does
		// not list.
		if err != nil || len(found) == 0 || found[0].Dest.Bits() == 0 {
			return
		}
		if r := found[0]; way.Route.Port == "" && r.Port != "" {
			named := *way.Route
			named.Port, named.IfIndex = r.Port, r.IfIndex
			way.Route = &named
		}
		if found[0].Kind != Via || found[0].NextHop == way.Gateway {
			return
		}
		way.Gateway = found[0].NextHop
	}
}

// loops tells the ways that come back to a device they went through from those
// that meet again.
func (p *Path) loops(i int, on, done map[string]bool) {
	h := &p.Hops[i]
	on[h.Device] = true
	for w := range h.Ways {
		way := &h.Ways[w]
		if way.End != Goes && way.End != Loops {
			continue
		}
		way.End = Goes
		if on[way.Next] {
			way.End = Loops
			continue
		}
		at := slices.IndexFunc(p.Hops, func(h Hop) bool { return h.Device == way.Next })
		if at >= 0 && !done[way.Next] {
			p.loops(at, on, done)
		}
	}
	on[h.Device], done[h.Device] = false, true
}

func (p Path) clone() Path {
	p.Hops = slices.Clone(p.Hops)
	for i := range p.Hops {
		p.Hops[i].Ways = slices.Clone(p.Hops[i].Ways)
	}
	return p
}

// Ends are the ways that go no further, each with the device it ends on.
func (p Path) Ends() []Hop {
	var out []Hop
	for _, h := range p.Hops {
		for _, w := range h.Ways {
			if w.End != Goes {
				out = append(out, Hop{h.Device, []Way{w}})
			}
		}
	}
	return out
}

// Nearest are those of devices that are the fewest links away from one: an
// address given twice is, for each, the one beside it.
func Nearest(links map[string][]string, from string, devices []string) []string {
	if len(devices) < 2 {
		return devices
	}
	seen := map[string]bool{from: true}
	for at := []string{from}; len(at) > 0; {
		var found, next []string
		for _, d := range at {
			if slices.Contains(devices, d) {
				found = append(found, d)
			}
			for _, o := range links[d] {
				if !seen[o] {
					seen[o] = true
					next = append(next, o)
				}
			}
		}
		if len(found) > 0 {
			return found
		}
		at = next
	}
	return devices
}
