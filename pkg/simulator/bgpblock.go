package simulator

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The bgp block: whom a router speaks BGP with, as BGP4-MIB (RFC 4273) lists them.
// What a peer sent is in the routing table, through it, for as long as the session
// is up, and the session is a TCP connection of the router.

type customBGP struct {
	AS    int          `json:"as"`
	ID    netip.Addr   `json:"id"`
	Peers []customPeer `json:"peers"`
}

// customPeer is a neighbour: at an Address, or the Provider of the device's line.
type customPeer struct {
	Address  netip.Addr     `json:"address"`
	Provider bool           `json:"provider"`
	AS       int            `json:"as"`
	Up       whether        `json:"up"`
	Routes   []netip.Prefix `json:"routes"`
}

type bgp struct {
	as    int
	id    netip.Addr
	peers []boxPeer
	wan   *customNetwork
}

type boxPeer struct {
	customPeer
	open switched
}

func (m *liveModel) compileBGP(in *customBGP, n *customNetwork) (*bgp, error) {
	if in == nil {
		return nil, nil
	}
	if n == nil || !n.Router {
		return nil, errors.New("bgp: it is of a \"network\" that is a \"router\"'s")
	}
	as := func(n int) bool { return n >= 1 && n <= 65535 } // what BGP4-MIB has room for
	switch {
	case !as(in.AS):
		return nil, errors.New("bgp: \"as\" is the router's own system, 1 to 65535")
	case !in.ID.Is4():
		return nil, errors.New("bgp: \"id\" is an IPv4 address")
	case len(in.Peers) == 0 || len(in.Peers) > maxCustomPorts:
		return nil, fmt.Errorf("bgp: a router has 1 to %d \"peers\"", maxCustomPorts)
	}
	out := &bgp{as: in.AS, id: in.ID, wan: n}
	at := map[netip.Addr]bool{}
	for i, p := range in.Peers {
		if p.Provider {
			if p.Address.IsValid() || !n.providerOf(Identity{}).IsValid() {
				return nil, fmt.Errorf("bgp: peers[%d]: the \"provider\" is the one of an address of the \"network\", and has no other \"address\"", i)
			}
			p.Address = n.providerOf(Identity{})
		}
		switch {
		case !p.Address.Is4() || at[p.Address]:
			return nil, fmt.Errorf("bgp: peers[%d]: \"address\" is an IPv4 address, given once", i)
		case !as(p.AS):
			return nil, fmt.Errorf("bgp: peers[%d]: \"as\" is 1 to 65535", i)
		case len(p.Routes) > maxCustomPorts:
			return nil, fmt.Errorf("bgp: peers[%d]: at most %d routes", i, maxCustomPorts)
		}
		for _, r := range p.Routes {
			if !r.IsValid() || !r.Addr().Is4() || r != r.Masked() || r.Bits() == 0 {
				return nil, fmt.Errorf("bgp: peers[%d]: a route is an IPv4 network, as 192.0.2.0/24", i)
			}
		}
		at[p.Address] = true
		open, err := m.following(p.Up)
		if err != nil {
			return nil, fmt.Errorf("bgp: peers[%d]: \"up\": %w", i, err)
		}
		out.peers = append(out.peers, boxPeer{p, open})
	}
	return out, nil
}

// bgpPeer is a peer as the router of one device sees it.
type bgpPeer struct {
	remote, local netip.Addr
	as            int
	up            bool
	routes        []netip.Prefix
	since         aged
	port          uint16
}

// of are the peers of the device id is, set as at says. A router of a network has the
// one provider its site has, which is gone when a tunnel over it is down.
func (b *bgp) of(id Identity, at *liveView, local func(netip.Addr) netip.Addr) (out []bgpPeer) {
	own, alone := id.tunnels()
	for i, p := range b.peers {
		if !alone && !p.Provider {
			continue
		}
		q := bgpPeer{remote: p.Address, as: p.AS, up: p.open.at(at), routes: p.Routes, since: aged{by: []*formula{p.open.by}}, port: uint16(36011 + i)}
		if p.Provider {
			q.remote = b.wan.providerOf(id)
			q.up = q.up && !slices.ContainsFunc(own, func(t BenchTunnel) bool { return !t.Up })
		}
		q.local = local(q.remote)
		out = append(out, q)
	}
	return out
}

// join puts in the routing table what the peers sent, and the sessions among the
// connections.
func (b *bgp) join(s *stack, id Identity, at *liveView) {
	if b == nil {
		return
	}
	for _, p := range b.of(id, at, s.facing) {
		if !p.up {
			continue
		}
		for _, r := range p.routes {
			s.routes = append(s.routes, route{dest: r, nextHop: p.remote, ifIndex: s.ifIndexFor(p.remote), proto: protoBGP, as: p.as})
		}
		s.sessions = append(s.sessions, session{local: p.port, peer: netip.AddrPortFrom(p.remote, 179), to: p.local})
	}
}

// facing is the device's own address towards another: that of the subnet it is in.
func (s stack) facing(a netip.Addr) netip.Addr {
	for _, own := range s.addrs {
		if own.prefix.Masked().Contains(a) {
			return own.prefix.Addr()
		}
	}
	return s.primary()
}

// add adds BGP4-MIB's scalars and its peer table, indexed by the peer's address.
func (b *bgp) add(o *objects, id Identity, at *liveView, s stack) {
	if b == nil {
		return
	}
	seed, none := id.Seed, netip.IPv4Unspecified().String()
	o.add("1.3.6.1.2.1.15.1.0", gosnmp.OctetString, Const([]byte{0x10})) // bgpVersion: 4
	o.add("1.3.6.1.2.1.15.2.0", gosnmp.Integer, Const(b.as))
	o.add("1.3.6.1.2.1.15.4.0", gosnmp.IPAddress, Const(id.ownOf(b.id).String()))
	for i, p := range b.of(id, at, s.facing) {
		col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.15.3.1.%d.%s", c, p.remote) }
		n := uint64(i) * 8
		swing := Swing{Depth: 0.3, Period: 20 * time.Minute, Seed: seed + 60000 + n}
		start := func(k uint64) uint64 { return uint64(1e4 + 5e4*unit(seed+60100+n+k)) }
		o.add(col(3), gosnmp.Integer, Const(2)) // admin status: start
		o.add(col(7), gosnmp.IPAddress, Const(p.remote.String()))
		o.add(col(9), gosnmp.Integer, Const(p.as))
		o.add(col(16), gosnmp.Gauge32, p.since.seconds()) // in the state it is in, or out of it
		o.add(col(17), gosnmp.Integer, Const(120))        // connect retry interval
		o.add(col(20), gosnmp.Integer, Const(180))        // hold time configured
		o.add(col(21), gosnmp.Integer, Const(60))         // keepalive configured
		o.add(col(22), gosnmp.Integer, Const(15))         // minimum AS origination interval
		o.add(col(23), gosnmp.Integer, Const(30))         // minimum route advertisement interval
		if p.up {
			o.add(col(1), gosnmp.IPAddress, Const(p.remote.String()))
			o.add(col(2), gosnmp.Integer, Const(6)) // established
			o.add(col(4), gosnmp.Integer, Const(4))
			o.add(col(5), gosnmp.IPAddress, Const(p.local.String()))
			o.add(col(6), gosnmp.Integer, Const(int(p.port)))
			o.add(col(8), gosnmp.Integer, Const(179))
			o.add(col(10), gosnmp.Counter32, Counter(0.02, start(0), swing))
			o.add(col(11), gosnmp.Counter32, Counter(0.005, start(1), swing))
			// A keepalive a minute, and the updates.
			o.add(col(12), gosnmp.Counter32, Counter(1.0/60+0.02, start(2), swing))
			o.add(col(13), gosnmp.Counter32, Counter(1.0/60+0.005, start(3), swing))
			o.add(col(14), gosnmp.OctetString, Const([]byte{0, 0}))
			o.add(col(15), gosnmp.Counter32, Const(uint32(1)))
			o.add(col(18), gosnmp.Integer, Const(180))
			o.add(col(19), gosnmp.Integer, Const(60))
			o.add(col(24), gosnmp.Gauge32, Gauge(5, 240, swing))
			continue
		}
		o.add(col(1), gosnmp.IPAddress, Const(none))
		o.add(col(2), gosnmp.Integer, Const(3)) // active: trying, and not getting through
		o.add(col(4), gosnmp.Integer, Const(0))
		o.add(col(5), gosnmp.IPAddress, Const(none))
		o.add(col(6), gosnmp.Integer, Const(0))
		o.add(col(8), gosnmp.Integer, Const(0))
		for k, c := range []int{10, 11, 12, 13} { // what was counted until then
			o.add(col(c), gosnmp.Counter32, Const(uint32(start(uint64(k)))))
		}
		o.add(col(14), gosnmp.OctetString, Const([]byte{4, 0})) // hold timer expired
		o.add(col(15), gosnmp.Counter32, Const(uint32(3)))
		o.add(col(18), gosnmp.Integer, Const(0))
		o.add(col(19), gosnmp.Integer, Const(0))
		o.add(col(24), gosnmp.Gauge32, Const(uint32(0)))
	}
}

// aged is how long something has been as it is: since a control it follows moved, or
// since before the device started.
type aged struct {
	before time.Duration
	by     []*formula
}

func (a aged) at(c clock) float64 {
	from := c.started
	if c.live != nil {
		for _, f := range a.by {
			if f == nil {
				continue
			}
			for i := range f.controls {
				for _, m := range c.live.st.motions[i] {
					if m.start.After(from) {
						from = m.start
					}
				}
			}
		}
	}
	if from.After(c.started) {
		return max(c.now.Sub(from).Seconds(), 0)
	}
	return a.before.Seconds() + elapsed(c)
}

func (a aged) seconds() Reading {
	return derived{typ: gosnmp.Gauge32, f: func(c clock) any { return as(gosnmp.Gauge32, a.at(c)) }}
}
